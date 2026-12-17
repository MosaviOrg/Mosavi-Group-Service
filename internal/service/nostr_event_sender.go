package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

// NostrEventSender is the Nostr event sending service
type NostrEventSender struct {
	config      model.Env
	connTimeout time.Duration // connection timeout
	sendTimeout time.Duration // send timeout
	connPool    *NostrConnectionPool
}

// EventSendResult is the event send result
type EventSendResult struct {
	Success      bool              `json:"success"`       // whether successful
	TotalEvents  int               `json:"total_events"`  // total number of events
	SuccessCount int               `json:"success_count"` // number of successes
	FailedEvents []string          `json:"failed_events"` // list of failed event IDs
	ErrorMsg     string            `json:"error_msg"`     // error message
	RelayURL     string            `json:"relay_url"`     // Relay URL
	Duration     time.Duration     `json:"duration"`      // send duration
	Responses    []RelayOKResponse `json:"responses"`     // Relay response list
}

// RelayOKResponse is the OK response of a Relay
type RelayOKResponse struct {
	EventID  string `json:"event_id"`  // event ID
	Success  bool   `json:"success"`   // whether successful
	ErrorMsg string `json:"error_msg"` // error message (if any)
}

// NewNostrEventSender creates the event sending service
func NewNostrEventSender(config model.Env) *NostrEventSender {
	connTimeout := 30 * time.Second // default connection timeout of 30 seconds
	if config.NostrConfig.ConnTimeoutSec > 0 {
		connTimeout = time.Duration(config.NostrConfig.ConnTimeoutSec) * time.Second
	}

	sendTimeout := 10 * time.Second // default send timeout of 10 seconds
	if config.NostrConfig.SendTimeoutSec > 0 {
		sendTimeout = time.Duration(config.NostrConfig.SendTimeoutSec) * time.Second
	}

	// Create the connection pool
	// Read the parameters from the configuration, dynamic scaling supported
	maxConns := 10
	if config.NostrConfig.MaxConnsPerRelay > 0 {
		maxConns = config.NostrConfig.MaxConnsPerRelay
	}

	// Simplified configuration, using basic settings
	maxIdle := maxConns / 2        // the number of idle connections is half of the maximum number of connections
	idleTimeout := 5 * time.Minute // fixed idle timeout

	enableAutoScale := config.NostrConfig.EnableAutoScale
	scaleThreshold := 80
	if config.NostrConfig.AutoScaleThreshold > 0 {
		scaleThreshold = config.NostrConfig.AutoScaleThreshold
	}

	maxScaleConns := maxConns * 2 // auto scaling goes up to 2 times the initial value

	connPool := NewNostrConnectionPool(maxConns, maxIdle, maxScaleConns, idleTimeout, connTimeout, enableAutoScale, scaleThreshold)

	return &NostrEventSender{
		config:      config,
		connTimeout: connTimeout,
		sendTimeout: sendTimeout,
		connPool:    connPool,
	}
}

// SendEventListTransaction sends an event list transactionally
func (s *NostrEventSender) SendEventListTransaction(ctx *apicontext.ApiContext, eventList []string, relayURL string) (*EventSendResult, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())
	startTime := time.Now()

	result := &EventSendResult{
		TotalEvents: len(eventList),
		RelayURL:    relayURL,
		Responses:   make([]RelayOKResponse, 0),
	}

	logger.Debugf("%s SendEventListTransaction - start sending %d events transactionally to relay: %s",
		constants.LogPrefixService, len(eventList), relayURL)

	// 1. Get a WebSocket connection from the connection pool
	conn, err := s.connPool.GetConnection(relayURL)
	if err != nil {
		result.ErrorMsg = fmt.Sprintf("failed to get connection: %v", err)
		result.Duration = time.Since(startTime)
		logger.Debugf("%s SendEventListTransaction - %s", constants.LogPrefixService, result.ErrorMsg)
		return result, err
	}
	defer s.connPool.ReleaseConnection(conn) // release back to the connection pool after use

	// 2. Build the EVENTS message format
	eventsMessage, eventIDs, err := s.buildEventsMessage(eventList)
	if err != nil {
		result.ErrorMsg = fmt.Sprintf("failed to build message: %v", err)
		result.Duration = time.Since(startTime)
		logger.Debugf("%s SendEventListTransaction - %s", constants.LogPrefixService, result.ErrorMsg)
		return result, err
	}

	logger.Debugf("%s SendEventListTransaction - built message length: %d, event ID list: %v",
		constants.LogPrefixService, len(eventsMessage), eventIDs)

	// 3. Send the EVENTS message (using the send timeout)
	timeoutCtx, cancel := context.WithTimeout(ctx, s.sendTimeout)
	defer cancel()

	if err := conn.Write(timeoutCtx, websocket.MessageText, []byte(eventsMessage)); err != nil {
		// If it is a connection broken error, retry once
		if s.isBrokenPipeError(err) {
			logger.Warnf("%s SendEventListTransaction - connection broken, trying to retry: %v", constants.LogPrefixService, log.SafeErr(err))

			// Get a new connection and retry
			s.connPool.ReleaseConnection(conn)
			if newConn, retryErr := s.connPool.GetConnection(relayURL); retryErr == nil {
				retryConn := newConn
				defer s.connPool.ReleaseConnection(retryConn)

				retryCtx, retryCancel := context.WithTimeout(ctx, s.sendTimeout)
				defer retryCancel()

				if retryErr := retryConn.Write(retryCtx, websocket.MessageText, []byte(eventsMessage)); retryErr == nil {
					logger.Debugf("%s SendEventListTransaction - retry succeeded", constants.LogPrefixService)
				} else {
					result.ErrorMsg = fmt.Sprintf("retry failed: %v", retryErr)
					result.Duration = time.Since(startTime)
					logger.Debugf("%s SendEventListTransaction - %s", constants.LogPrefixService, result.ErrorMsg)
					return result, retryErr
				}
			} else {
				result.ErrorMsg = fmt.Sprintf("failed to get a new connection: %v", retryErr)
				result.Duration = time.Since(startTime)
				logger.Debugf("%s SendEventListTransaction - %s", constants.LogPrefixService, result.ErrorMsg)
				return result, retryErr
			}
		} else {
			result.ErrorMsg = fmt.Sprintf("send failed: %v", err)
			result.Duration = time.Since(startTime)
			logger.Debugf("%s SendEventListTransaction - %s", constants.LogPrefixService, result.ErrorMsg)
			return result, err
		}
	}

	logger.Debugf("%s SendEventListTransaction - message sent, waiting for %d OK responses",
		constants.LogPrefixService, len(eventIDs))

	// 4. Wait for all OK responses
	responses, err := s.waitForOKResponses(conn, eventIDs, s.sendTimeout)
	if err != nil {
		result.ErrorMsg = fmt.Sprintf("failed to wait for responses: %v", err)
		result.Duration = time.Since(startTime)
		logger.Debugf("%s SendEventListTransaction - %s", constants.LogPrefixService, result.ErrorMsg)
		return result, err
	}

	// 5. Analyze the result
	result.Responses = responses
	result.Duration = time.Since(startTime)

	successCount := 0
	for _, resp := range responses {
		if resp.Success {
			successCount++
		} else {
			result.FailedEvents = append(result.FailedEvents, resp.EventID)
		}
	}

	result.SuccessCount = successCount
	result.Success = successCount == len(eventIDs)

	if result.Success {
		logger.Debugf("%s SendEventListTransaction - transaction succeeded! all %d events were sent successfully, took: %v",
			constants.LogPrefixService, successCount, result.Duration)
	} else {
		result.ErrorMsg = fmt.Sprintf("transaction failed! succeeded: %d/%d", successCount, len(eventIDs))
		logger.Warnf("%s SendEventListTransaction - %s, took: %v",
			constants.LogPrefixService, result.ErrorMsg, result.Duration)
	}

	return result, nil
}

// buildEventsMessage builds an EVENTS format message: ["EVENTS",[{event 1},{event 2}]]
func (s *NostrEventSender) buildEventsMessage(eventList []string) (string, []string, error) {
	eventIDs := make([]string, 0, len(eventList))

	// Parse the JSON string of each event and extract the ID
	for i, eventStr := range eventList {
		var eventMap map[string]interface{}
		if err := json.Unmarshal([]byte(eventStr), &eventMap); err != nil {
			return "", nil, fmt.Errorf("failed to parse event [%d]: %v", i, err)
		}

		if id, ok := eventMap["id"].(string); ok {
			eventIDs = append(eventIDs, id)
		} else {
			return "", nil, fmt.Errorf("event [%d] is missing the id field", i)
		}
	}

	// Build the message: ["EVENTS",[...]]
	// Note: each element of eventList is already a JSON string, and we need to combine them into an array
	eventsArray := "[" + strings.Join(eventList, ",") + "]"
	message := `["EVENTS",` + eventsArray + `]`

	return message, eventIDs, nil
}

// isBrokenPipeError determines whether the error is related to a broken connection
// Uses error type checks instead of string matching, for robustness and language independence
func (s *NostrEventSender) isBrokenPipeError(err error) bool {
	if err == nil {
		return false
	}

	// Check whether it is a network operation error
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		// Check the underlying system error
		if opErr.Err != nil {
			// EPIPE: broken pipe
			if errors.Is(opErr.Err, syscall.EPIPE) {
				return true
			}
			// ECONNRESET: connection reset by the peer
			if errors.Is(opErr.Err, syscall.ECONNRESET) {
				return true
			}
			// ECONNREFUSED: connection refused
			if errors.Is(opErr.Err, syscall.ECONNREFUSED) {
				return true
			}
		}
	}

	// Check the specific close errors of websocket
	var closeErr websocket.CloseError
	if errors.As(err, &closeErr) {
		// Check whether it is an abnormal close state that requires reconnecting
		// StatusAbnormalClosure (1006): connection closed abnormally (no close frame)
		// StatusGoingAway (1001): server shutdown or the browser leaving the page
		// StatusProtocolError (1002): protocol error
		// StatusInternalError (1011): server internal error
		return closeErr.Code == websocket.StatusAbnormalClosure ||
			closeErr.Code == websocket.StatusGoingAway ||
			closeErr.Code == websocket.StatusProtocolError ||
			closeErr.Code == websocket.StatusInternalError
	}

	return false
}

// waitForOKResponses waits for all OK responses
func (s *NostrEventSender) waitForOKResponses(conn *NostrRelayConnection, eventIDs []string, timeout time.Duration) ([]RelayOKResponse, error) {
	responses := make([]RelayOKResponse, 0, len(eventIDs))
	receivedIDs := make(map[string]bool)
	var mu sync.Mutex

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	for len(responses) < len(eventIDs) {
		_, data, err := conn.Read(ctx)
		if err != nil {
			// Check if error is due to context cancellation or timeout
			if ctxErr := ctx.Err(); ctxErr != nil {
				if ctxErr == context.DeadlineExceeded {
					return responses, fmt.Errorf("timed out waiting for responses, received %d/%d responses", len(responses), len(eventIDs))
				}
				return responses, fmt.Errorf("context cancelled, received %d/%d responses: %v", len(responses), len(eventIDs), ctxErr)
			}
			return responses, fmt.Errorf("failed to read response: %v", err)
		}

		// Parse the response: ["OK","event_id",true,""]
		var response []interface{}
		if err := json.Unmarshal(data, &response); err != nil {
			continue // ignore messages that cannot be parsed
		}

		if len(response) >= 3 && response[0] == "OK" {
			eventID, ok1 := response[1].(string)
			success, ok2 := response[2].(bool)

			if ok1 && ok2 {
				// Check whether it is an event ID we expect
				isExpected := false
				for _, expectedID := range eventIDs {
					if expectedID == eventID {
						isExpected = true
						break
					}
				}

				if isExpected {
					mu.Lock()
					// Prevent handling the same event ID twice
					if !receivedIDs[eventID] {
						receivedIDs[eventID] = true

						okResp := RelayOKResponse{
							EventID: eventID,
							Success: success,
						}

						// Get the error message (if any)
						if len(response) >= 4 {
							if errorMsg, ok := response[3].(string); ok && errorMsg != "" {
								okResp.ErrorMsg = errorMsg
							}
						}

						responses = append(responses, okResp)
					}
					mu.Unlock()
				}
			}
		}
	}

	return responses, nil
}

// GetConnectionPoolStats gets the connection pool statistics
func (s *NostrEventSender) GetConnectionPoolStats() map[string]PoolStats {
	return s.connPool.GetStats()
}

// GetRelayStats gets the detailed relay statistics
func (s *NostrEventSender) GetRelayStats() map[string]*RelayStats {
	s.connPool.mu.RLock()
	defer s.connPool.mu.RUnlock()

	stats := make(map[string]*RelayStats)
	for relayURL, stat := range s.connPool.stats {
		// Copy the statistics to avoid concurrent access problems
		stats[relayURL] = &RelayStats{
			RelayURL:        stat.RelayURL,
			RequestCount:    stat.RequestCount,
			HitCount:        stat.HitCount,
			CreatedCount:    stat.CreatedCount,
			FailedCount:     stat.FailedCount,
			PoolFullCount:   stat.PoolFullCount,
			LastUsed:        stat.LastUsed,
			AvgResponseTime: stat.AvgResponseTime,
		}
	}

	return stats
}

// LogConnectionPoolStatus logs the connection pool status (for monitoring)
func (s *NostrEventSender) LogConnectionPoolStatus(ctx *apicontext.ApiContext) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	poolStats := s.GetConnectionPoolStats()
	relayStats := s.GetRelayStats()

	if len(poolStats) == 0 {
		logger.Debugf("%s LogConnectionPoolStatus - connection pool is empty", constants.LogPrefixService)
		return
	}

	for relayURL, pStat := range poolStats {
		rStat := relayStats[relayURL]
		if rStat != nil {
			hitRate := float64(0)
			if rStat.RequestCount > 0 {
				hitRate = float64(rStat.HitCount*100) / float64(rStat.RequestCount)
			}

			logger.Debugf("%s LogConnectionPoolStatus - Relay: %s, connections: %d/%d (in use/total), idle: %d, requests: %d, hit rate: %.1f%%, pool full count: %d",
				constants.LogPrefixService, relayURL, pStat.InUse, pStat.Total, pStat.Idle,
				rStat.RequestCount, hitRate, rStat.PoolFullCount)
		}
	}
}

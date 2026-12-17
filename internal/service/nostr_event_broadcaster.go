package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/go-redis/redis"
	"github.com/nbd-wtf/go-nostr"
)

// NostrEventEnvelope is the Redis event wrapper structure
type NostrEventEnvelope struct {
	Instance string      `json:"instance"` // instance ID, to avoid receiving messages published by itself
	Event    nostr.Event `json:"event"`    // Nostr event content
	// TsUS is the publish time (UnixMicro); stream consumers use it to
	// measure fanout latency. Field name and semantics match the relay's
	// envelope on the nostr:events stream.
	TsUS int64 `json:"ts_us,omitempty"`
}

// NostrEventBroadcaster is the Redis-based Nostr event broadcaster
type NostrEventBroadcaster struct {
	redis   *infra.Redis
	channel string // Redis channel
	// stream is the Redis Stream consumed by the stream-fanout relay and by
	// ws-gateway in local mode. Pub/Sub alone stopped reaching them once the
	// relay switched off Pub/Sub fanout, so every event is written to both.
	stream       string
	streamMaxLen int64         // approximate MAXLEN trim, matches the relay's own XADD
	instanceID   string        // current instance ID
	timeout      time.Duration // publish timeout
}

// NewNostrEventBroadcaster creates a new event broadcaster
func NewNostrEventBroadcaster(redis *infra.Redis) *NostrEventBroadcaster {
	// Generate a random instance ID
	instanceID := generateInstanceID()

	return &NostrEventBroadcaster{
		redis:        redis,
		channel:      "nostr-relay:events", // fixed channel name
		stream:       "nostr:events",       // fixed stream name, same default as the relay
		streamMaxLen: 20000,
		instanceID:   instanceID,
		timeout:      5 * time.Second, // default timeout of 5 seconds
	}
}

// BroadcastEvent broadcasts a single event to Redis (compatible with the old interface)
func (b *NostrEventBroadcaster) BroadcastEvent(ctx context.Context, event string) error {
	if b.redis == nil || event == "" {
		return nil // return silently, without affecting the main flow
	}

	logger := log.WithContext(ctx)

	// Parse the event
	var nostrEvent nostr.Event
	if err := json.Unmarshal([]byte(event), &nostrEvent); err != nil {
		logger.Debugf("%s BroadcastEvent - failed to parse event: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	// Broadcast with the new method
	return b.BroadcastNostrEvent(ctx, nostrEvent)
}

// BroadcastNostrEvent broadcasts a nostr.Event object to Redis directly
func (b *NostrEventBroadcaster) BroadcastNostrEvent(ctx context.Context, event nostr.Event) error {
	if b.redis == nil {
		return nil // return silently, without affecting the main flow
	}

	logger := log.WithContext(ctx)

	// Apply the timeout setting
	broadcastCtx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()

	// Wrap the event
	envelope := NostrEventEnvelope{
		Instance: b.instanceID,
		Event:    event,
		TsUS:     time.Now().UnixMicro(),
	}

	// Serialize
	payload, err := json.Marshal(envelope)
	if err != nil {
		logger.Debugf("%s BroadcastNostrEvent - failed to serialize event: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	client := b.redis.Client.WithContext(broadcastCtx)

	// Publish to the legacy Pub/Sub channel (pubsub/dual-mode relays).
	pubErr := client.Publish(b.channel, payload).Err()
	if pubErr != nil {
		logger.Debugf("%s BroadcastNostrEvent - Redis publish failed: %v", constants.LogPrefixService, log.SafeErr(pubErr))
	}

	// Also append to the stream so stream-mode relays and ws-gateway local
	// mode receive the event; each leg fails independently.
	xaddErr := client.XAdd(&redis.XAddArgs{
		Stream:       b.stream,
		MaxLenApprox: b.streamMaxLen,
		Values:       map[string]interface{}{"env": payload},
	}).Err()
	if xaddErr != nil {
		logger.Debugf("%s BroadcastNostrEvent - Redis stream write failed: %v", constants.LogPrefixService, log.SafeErr(xaddErr))
	}

	if pubErr != nil {
		return pubErr
	}
	if xaddErr != nil {
		return xaddErr
	}

	logger.Debugf("%s BroadcastNostrEvent - event published, ID: %s, channel: %s, stream: %s",
		constants.LogPrefixService, event.ID, b.channel, b.stream)
	return nil
}

// BroadcastEventList broadcasts a list of events to Redis in batch (compatible with the old interface)
func (b *NostrEventBroadcaster) BroadcastEventList(ctx context.Context, eventList []string) error {
	if b.redis == nil || len(eventList) == 0 {
		return nil // return silently, without affecting the main flow
	}

	logger := log.WithContext(ctx)
	logger.Debugf("%s BroadcastEventList - preparing to broadcast %d events", constants.LogPrefixService, len(eventList))

	successCount := 0
	var lastErr error

	// Publish the events one by one (keeping it simple and reliable)
	for i, event := range eventList {
		if err := b.BroadcastEvent(ctx, event); err != nil {
			lastErr = err
			logger.Debugf("%s BroadcastEventList - event %d publish failed: %v", constants.LogPrefixService, i+1, log.SafeErr(err))
		} else {
			successCount++
		}
	}

	if successCount == len(eventList) {
		logger.Debugf("%s BroadcastEventList - all %d events published", constants.LogPrefixService, len(eventList))
		return nil
	} else if successCount > 0 {
		logger.Debugf("%s BroadcastEventList - partial success: %d/%d events published",
			constants.LogPrefixService, successCount, len(eventList))
		return lastErr
	} else {
		logger.Debugf("%s BroadcastEventList - all events failed to publish", constants.LogPrefixService)
		return lastErr
	}
}

// BroadcastNostrEvents broadcasts nostr.Event objects to Redis in batch
func (b *NostrEventBroadcaster) BroadcastNostrEvents(ctx context.Context, events []nostr.Event) error {
	if b.redis == nil || len(events) == 0 {
		return nil // return silently, without affecting the main flow
	}

	logger := log.WithContext(ctx)
	logger.Debugf("%s BroadcastNostrEvents - preparing to broadcast %d events", constants.LogPrefixService, len(events))

	successCount := 0
	var lastErr error

	// Publish the events one by one (keeping it simple and reliable)
	for i, event := range events {
		if err := b.BroadcastNostrEvent(ctx, event); err != nil {
			lastErr = err
			logger.Debugf("%s BroadcastNostrEvents - event %d publish failed (ID:%s): %v",
				constants.LogPrefixService, i+1, event.ID, log.SafeErr(err))
		} else {
			successCount++
		}
	}

	if successCount == len(events) {
		logger.Debugf("%s BroadcastNostrEvents - all %d events published", constants.LogPrefixService, len(events))
		return nil
	} else if successCount > 0 {
		logger.Debugf("%s BroadcastNostrEvents - partial success: %d/%d events published",
			constants.LogPrefixService, successCount, len(events))
		return lastErr
	} else {
		logger.Debugf("%s BroadcastNostrEvents - all events failed to publish", constants.LogPrefixService)
		return lastErr
	}
}

// ScheduleBroadcastEventList schedules the broadcast of an event list asynchronously
// This method returns immediately and runs the actual broadcast in a background goroutine, without blocking the caller
func (b *NostrEventBroadcaster) ScheduleBroadcastEventList(ctx context.Context, eventList []string) {
	if len(eventList) == 0 {
		return
	}

	logger := log.WithContext(ctx)
	logger.Debugf("%s ScheduleBroadcastEventList - scheduling the broadcast of %d events",
		constants.LogPrefixService, len(eventList))

	// Broadcast asynchronously in a goroutine, without blocking the transaction
	go func() {
		defer log.RecoverAndLog("nostr event broadcast")
		// Use a new context to avoid conflicts with the transaction context, using the configured timeout
		// Set a reasonable timeout for the batch of events, at most 60 seconds
		timeout := b.timeout * time.Duration(len(eventList))
		maxTimeout := 60 * time.Second
		if timeout > maxTimeout {
			timeout = maxTimeout
		}
		broadcastCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		if err := b.BroadcastEventList(broadcastCtx, eventList); err != nil {
			logger.Errorf("%s ScheduleBroadcastEventList - async broadcast failed: %v",
				constants.LogPrefixService, log.SafeErr(err))
		} else {
			logger.Debugf("%s ScheduleBroadcastEventList - async broadcast succeeded", constants.LogPrefixService)
		}
	}()
}

// BroadcastEventListInTransactionSync broadcasts the event list synchronously inside a transaction (new)
func (b *NostrEventBroadcaster) BroadcastEventListInTransactionSync(ctx context.Context, events []nostr.Event) error {
	if len(events) == 0 {
		return nil
	}

	logger := log.WithContext(ctx)
	logger.Debugf("%s BroadcastEventListInTransactionSync - synchronously broadcasting %d events in the transaction",
		constants.LogPrefixService, len(events))

	// Broadcast synchronously and directly
	return b.BroadcastNostrEvents(ctx, events)
}

// generateInstanceID generates a random instance ID
func generateInstanceID() string {
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		// fallback to timestamp
		return hex.EncodeToString([]byte(time.Now().Format("20060102150405")))
	}
	return hex.EncodeToString(bytes)
}

// SetTimeout sets the publish timeout
func (b *NostrEventBroadcaster) SetTimeout(timeout time.Duration) {
	b.timeout = timeout
}

// GetInstanceID gets the current instance ID
func (b *NostrEventBroadcaster) GetInstanceID() string {
	return b.instanceID
}

// GetChannel gets the Redis channel
func (b *NostrEventBroadcaster) GetChannel() string {
	return b.channel
}

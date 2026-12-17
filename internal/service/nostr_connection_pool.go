package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// NostrRelayConnection wraps a WebSocket connection
type NostrRelayConnection struct {
	conn     *websocket.Conn
	relayURL string
	lastUsed time.Time
	inUse    bool
	mu       sync.Mutex
}

// NostrConnectionPool is the WebSocket connection pool
type NostrConnectionPool struct {
	connections     map[string][]*NostrRelayConnection // relay URL -> connection list
	maxConns        int                                // maximum number of connections per relay
	maxIdle         int                                // maximum number of idle connections per relay
	maxScaleConns   int                                // maximum number of connections for automatic scaling
	idleTimeout     time.Duration                      // idle connection timeout
	connTimeout     time.Duration                      // connection establishment timeout
	enableAutoScale bool                               // whether to enable auto scaling
	scaleThreshold  int                                // scaling trigger threshold (percentage)
	mu              sync.RWMutex
	cleanup         *time.Ticker
	stopCleanup     chan bool
	stats           map[string]*RelayStats // relay statistics
}

// NewNostrConnectionPool creates the connection pool
func NewNostrConnectionPool(maxConns, maxIdle, maxScaleConns int, idleTimeout, connTimeout time.Duration, enableAutoScale bool, scaleThreshold int) *NostrConnectionPool {
	pool := &NostrConnectionPool{
		connections:     make(map[string][]*NostrRelayConnection),
		maxConns:        maxConns,
		maxIdle:         maxIdle,
		maxScaleConns:   maxScaleConns,
		idleTimeout:     idleTimeout,
		connTimeout:     connTimeout,
		enableAutoScale: enableAutoScale,
		scaleThreshold:  scaleThreshold,
		cleanup:         time.NewTicker(idleTimeout / 2),
		stopCleanup:     make(chan bool),
		stats:           make(map[string]*RelayStats),
	}

	// Start the cleanup goroutine
	go pool.cleanupLoop()

	return pool
}

// GetConnection gets a connection
func (p *NostrConnectionPool) GetConnection(relayURL string) (*NostrRelayConnection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Initialize the statistics
	if p.stats[relayURL] == nil {
		p.stats[relayURL] = &RelayStats{
			RelayURL: relayURL,
		}
	}

	p.stats[relayURL].RequestCount++

	// Look for an available idle connection
	conns := p.connections[relayURL]
	validConns := make([]*NostrRelayConnection, 0, len(conns))
	var foundConn *NostrRelayConnection

	for _, conn := range conns {
		conn.mu.Lock()
		isHealthy := conn.isHealthy(p.idleTimeout)

		// If the connection is unhealthy, close it and skip
		// Note: Close() does not use conn.mu, so it is safe to call it while holding the lock
		// Statistics updates are protected by p.mu (locked at the start of the function)
		if !isHealthy {
			conn.Close()
			conn.mu.Unlock()
			p.stats[relayURL].FailedCount++
			continue
		}

		// If the connection is idle and healthy, mark it in use and prepare to return it (only the first one is needed)
		// The connection stays in the pool, and the inUse flag prevents concurrent reuse
		if foundConn == nil && !conn.inUse {
			conn.inUse = true
			conn.lastUsed = time.Now()
			foundConn = conn
			p.stats[relayURL].HitCount++
		}

		// Keep the healthy connections
		validConns = append(validConns, conn)
		conn.mu.Unlock()
	}

	// Update the connection list, removing unhealthy connections
	p.connections[relayURL] = validConns

	// If an available connection is found, return it
	if foundConn != nil {
		return foundConn, nil
	}

	// No available connection, check whether a new one can be created
	currentMaxConns := p.getCurrentMaxConns(relayURL)

	if len(validConns) < currentMaxConns {
		conn, err := p.createConnection(relayURL)
		if err != nil {
			p.stats[relayURL].FailedCount++
			return nil, err
		}

		conn.inUse = true
		conn.lastUsed = time.Now()

		// Add to the pool
		p.connections[relayURL] = append(validConns, conn)
		p.stats[relayURL].CreatedCount++
		return conn, nil
	}

	// The connection pool is full
	p.stats[relayURL].PoolFullCount++
	return nil, fmt.Errorf("connection pool is full, current connections: %d, maximum connections: %d", len(validConns), currentMaxConns)
}

// ReleaseConnection releases a connection
func (p *NostrConnectionPool) ReleaseConnection(conn *NostrRelayConnection) {
	if conn == nil {
		return
	}

	conn.mu.Lock()
	conn.inUse = false
	conn.lastUsed = time.Now()
	conn.mu.Unlock()
}

// getCurrentMaxConns gets the current maximum number of connections (dynamic scaling supported)
func (p *NostrConnectionPool) getCurrentMaxConns(relayURL string) int {
	if !p.enableAutoScale {
		return p.maxConns
	}

	stats := p.stats[relayURL]
	if stats == nil {
		return p.maxConns
	}

	// Calculate the usage rate
	conns := p.connections[relayURL]
	if len(conns) == 0 {
		return p.maxConns
	}

	inUseCount := 0
	for _, conn := range conns {
		conn.mu.Lock()
		if conn.inUse {
			inUseCount++
		}
		conn.mu.Unlock()
	}

	usagePercent := (inUseCount * 100) / len(conns)

	// If the usage rate exceeds the threshold, consider scaling
	if usagePercent >= p.scaleThreshold && len(conns) < p.maxScaleConns {
		// Scale dynamically, but not beyond the maximum scaling limit
		increment := len(conns) * 20 / 100 // scale by 20% each time
		if increment < 1 {
			increment = 1
		}
		newMaxConns := len(conns) + increment
		if newMaxConns > p.maxScaleConns {
			newMaxConns = p.maxScaleConns
		}
		return newMaxConns
	}

	return p.maxConns
}

// createConnection creates a new connection
func (p *NostrConnectionPool) createConnection(relayURL string) (*NostrRelayConnection, error) {
	ctx, cancel := context.WithTimeout(context.Background(), p.connTimeout)
	defer cancel()

	wsConn, _, err := websocket.Dial(ctx, relayURL, &websocket.DialOptions{
		HTTPHeader: map[string][]string{
			"User-Agent": {"Mosavi-Group-Service/1.0"},
		},
	})
	if err != nil {
		return nil, err
	}

	return &NostrRelayConnection{
		conn:     wsConn,
		relayURL: relayURL,
		lastUsed: time.Now(),
		inUse:    false,
	}, nil
}

// isHealthy checks whether the connection is healthy
func (c *NostrRelayConnection) isHealthy(idleTimeout time.Duration) bool {
	// Check whether the connection exists
	if c.conn == nil {
		return false
	}

	// Check whether the idle time is exceeded
	if time.Since(c.lastUsed) > idleTimeout {
		return false
	}

	// Add a ping check to verify the connection state
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := c.conn.Ping(ctx); err != nil {
		return false
	}

	return true
}

// Close closes the connection
func (c *NostrRelayConnection) Close() {
	if c.conn != nil {
		_ = c.conn.Close(websocket.StatusNormalClosure, "")
		c.conn = nil
	}
}

// Write writes data
func (c *NostrRelayConnection) Write(ctx context.Context, msgType websocket.MessageType, data []byte) error {
	if c.conn == nil {
		return ErrConnectionClosed
	}
	return c.conn.Write(ctx, msgType, data)
}

// Read reads data
func (c *NostrRelayConnection) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	if c.conn == nil {
		return 0, nil, ErrConnectionClosed
	}
	return c.conn.Read(ctx)
}

// cleanupLoop cleans up expired connections
func (p *NostrConnectionPool) cleanupLoop() {
	for {
		select {
		case <-p.cleanup.C:
			p.cleanupExpiredConnections()
		case <-p.stopCleanup:
			return
		}
	}
}

// cleanupExpiredConnections cleans up expired connections
func (p *NostrConnectionPool) cleanupExpiredConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	for relayURL, conns := range p.connections {
		activeConns := make([]*NostrRelayConnection, 0)
		idleCount := 0

		for _, conn := range conns {
			conn.mu.Lock()

			// If the connection is in use, keep it
			if conn.inUse {
				activeConns = append(activeConns, conn)
				conn.mu.Unlock()
				continue
			}

			// Check the idle time
			if now.Sub(conn.lastUsed) > p.idleTimeout || idleCount >= p.maxIdle {
				// Close connections that are expired or beyond the limit
				conn.Close()
				conn.mu.Unlock()
				continue
			}

			// Keep the idle connections
			activeConns = append(activeConns, conn)
			idleCount++
			conn.mu.Unlock()
		}

		p.connections[relayURL] = activeConns
	}
}

// Close closes the connection pool
func (p *NostrConnectionPool) Close() {
	// Stop the cleanup goroutine, using a non-blocking send to prevent a deadlock when there is no receiver
	select {
	case p.stopCleanup <- true:
	default:
	}
	p.cleanup.Stop()

	p.mu.Lock()
	defer p.mu.Unlock()

	// Close all connections
	for _, conns := range p.connections {
		for _, conn := range conns {
			conn.Close()
		}
	}

	// Clear the connection map
	p.connections = make(map[string][]*NostrRelayConnection)
}

// GetStats gets the connection pool statistics
func (p *NostrConnectionPool) GetStats() map[string]PoolStats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := make(map[string]PoolStats)
	for relayURL, conns := range p.connections {
		stat := PoolStats{
			RelayURL: relayURL,
			Total:    len(conns),
		}

		for _, conn := range conns {
			conn.mu.Lock()
			if conn.inUse {
				stat.InUse++
			} else {
				stat.Idle++
			}
			conn.mu.Unlock()
		}

		stats[relayURL] = stat
	}

	return stats
}

// PoolStats is the connection pool statistics
type PoolStats struct {
	RelayURL string `json:"relay_url"`
	Total    int    `json:"total"`
	InUse    int    `json:"in_use"`
	Idle     int    `json:"idle"`
}

// RelayStats is the relay statistics
type RelayStats struct {
	RelayURL        string        `json:"relay_url"`
	RequestCount    int64         `json:"request_count"`     // request count
	HitCount        int64         `json:"hit_count"`         // hit count (connection reused)
	CreatedCount    int64         `json:"created_count"`     // number of connections created
	FailedCount     int64         `json:"failed_count"`      // failure count
	PoolFullCount   int64         `json:"pool_full_count"`   // pool full count
	LastUsed        time.Time     `json:"last_used"`         // last used time
	AvgResponseTime time.Duration `json:"avg_response_time"` // average response time
}

// Error definitions
var (
	ErrConnectionClosed = fmt.Errorf("connection closed")
)

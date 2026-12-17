package log

import (
	"fmt"
	"sync"
	"time"
)

// Limiter lets one WARN line through per interval and writes the others at DEBUG, for lines that a dependency outage
// or a flood of input could repeat without bound. The next WARN line says how many lines were held back.
type Limiter struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
	held     int
	now      func() time.Time
}

// NewLimiter returns a Limiter that writes at most one WARN line per interval.
func NewLimiter(interval time.Duration) *Limiter {
	return &Limiter{interval: interval, now: time.Now}
}

// allow reports whether a WARN line may be written now and how many lines were held back before it.
func (l *Limiter) allow() (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Before(l.next) {
		l.held++
		return false, 0
	}
	held := l.held
	l.held = 0
	l.next = now.Add(l.interval)
	return true, held
}

// Warnf writes the line at WARN when the limiter allows it (with the number of lines held back since the previous
// WARN line), otherwise at DEBUG.
func (l *Limiter) Warnf(template string, args ...interface{}) {
	s := current().Sugar()
	ok, held := l.allow()
	if !ok {
		s.Debugf(template, args...)
		return
	}
	if held > 0 {
		s.Warnf("%s (%d similar lines since the last one at DEBUG)", fmt.Sprintf(template, args...), held)
		return
	}
	s.Warnf(template, args...)
}

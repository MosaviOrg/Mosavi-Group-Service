package log

import "go.uber.org/zap"

// KVLogger writes leveled lines made of a constant message and alternating key/value pairs (the log/slog style):
//
//	log.KV().Warn("svcstream: read failed, retrying", "service", svc, "err", err)
//
// It has the method set of the Go-Common logsink.Logger, so it is the value to pass to the Go-Common packages that take
// a leveled logger, for example svcstream.Consumer{Logger: log.KV()}. The configured level and format apply: Debug
// lines are dropped unless the service runs at debug, and ERROR lines carry a stack trace like every other ERROR line.
type KVLogger struct{}

// KV returns a KVLogger on the global logger (looked up at each call, so it follows InitLogger).
func KV() KVLogger { return KVLogger{} }

// The global logger skips one frame (this method), so the caller field points at the line that logged.

func (KVLogger) Debug(msg string, keysAndValues ...any) {
	current().Sugar().Debugw(msg, keysAndValues...)
}
func (KVLogger) Info(msg string, keysAndValues ...any) {
	current().Sugar().Infow(msg, keysAndValues...)
}
func (KVLogger) Warn(msg string, keysAndValues ...any) {
	current().Sugar().Warnw(msg, keysAndValues...)
}

// Error writes an ERROR line. A line that already carries the stack of a recovered panic (key "stack", as Go-Common
// writes it) does not get a second stack trace from the logger.
func (KVLogger) Error(msg string, keysAndValues ...any) {
	l := current()
	if hasKey(keysAndValues, "stack") {
		l = l.WithOptions(zap.AddStacktrace(noStacktrace))
	}
	l.Sugar().Errorw(msg, keysAndValues...)
}

// hasKey reports whether the alternating key/value list has the key.
func hasKey(keysAndValues []any, key string) bool {
	for i := 0; i < len(keysAndValues); i += 2 {
		if k, ok := keysAndValues[i].(string); ok && k == key {
			return true
		}
	}
	return false
}

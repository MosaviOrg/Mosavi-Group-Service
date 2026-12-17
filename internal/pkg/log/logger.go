package log

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Output formats accepted by InitLogger.
const (
	FormatJSON    = "json"
	FormatConsole = "console"
)

var (
	mu     sync.RWMutex
	logger *zap.Logger
)

func init() {
	// Default until the configuration is read: info level, JSON lines on stderr.
	_ = InitLogger("", "")
}

// InitLogger (re)builds the global logger.
//
//   - level: debug / info / warn / error ("" = info)
//   - format: json / console ("" = json); console is meant for local development only
//
// Lines go to stderr; ERROR lines carry a stack trace, other levels do not. An unknown level or format falls back to
// info / json, and the returned error names the value that was ignored (the logger is rebuilt either way).
func InitLogger(level, format string) error {
	l, err := newLogger(level, format, zapcore.Lock(os.Stderr))
	setLogger(l)
	return err
}

func newLogger(level, format string, w zapcore.WriteSyncer) (*zap.Logger, error) {
	lvl, levelErr := ParseLevel(level)
	enc, formatErr := newEncoder(format)
	l := zap.New(
		zapcore.NewCore(enc, w, zap.NewAtomicLevelAt(lvl)),
		zap.AddCaller(),
		zap.AddCallerSkip(1),
		zap.AddStacktrace(zapcore.ErrorLevel),
	)
	if levelErr != nil {
		return l, levelErr
	}
	return l, formatErr
}

// ParseLevel parses a configured log level ("" = info). An unknown value returns info and an error.
func ParseLevel(level string) (zapcore.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "":
		return zapcore.InfoLevel, nil
	case "debug":
		return zapcore.DebugLevel, nil
	case "info":
		return zapcore.InfoLevel, nil
	case "warn", "warning":
		return zapcore.WarnLevel, nil
	case "error":
		return zapcore.ErrorLevel, nil
	default:
		return zapcore.InfoLevel, fmt.Errorf("unknown log level %q, using info", level)
	}
}

func newEncoder(format string) (zapcore.Encoder, error) {
	cfg := zap.NewProductionEncoderConfig()
	cfg.TimeKey = "ts"
	cfg.LevelKey = "level"
	cfg.CallerKey = "caller"
	cfg.MessageKey = "msg"
	cfg.StacktraceKey = "stacktrace"
	cfg.EncodeTime = zapcore.ISO8601TimeEncoder
	cfg.EncodeLevel = zapcore.LowercaseLevelEncoder
	cfg.EncodeCaller = zapcore.ShortCallerEncoder
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", FormatJSON:
		return zapcore.NewJSONEncoder(cfg), nil
	case FormatConsole:
		cfg.EncodeLevel = zapcore.CapitalLevelEncoder
		return zapcore.NewConsoleEncoder(cfg), nil
	default:
		return zapcore.NewJSONEncoder(cfg), fmt.Errorf("unknown log format %q, using json", format)
	}
}

func setLogger(l *zap.Logger) *zap.Logger {
	mu.Lock()
	defer mu.Unlock()
	old := logger
	if old != nil {
		_ = old.Sync()
	}
	logger = l
	return old
}

func current() *zap.Logger {
	mu.RLock()
	defer mu.RUnlock()
	return logger
}

// UseLoggerForTest replaces the global logger (tests capture log lines with it) and returns a function that restores the
// previous one. l should be built with zap.AddCallerSkip(1) like the real logger.
func UseLoggerForTest(l *zap.Logger) (restore func()) {
	old := setLogger(l)
	return func() { setLogger(old) }
}

// Shutdown flushes any buffered log entries
func Shutdown(ctx context.Context) error {
	if l := current(); l != nil {
		_ = l.Sync()
	}
	return nil
}

// ContextLogger wraps the logger with trace context
type ContextLogger struct {
	logger *zap.Logger
}

// WithTraceId creates a logger with trace.id in context
func WithTraceId(traceId string) *ContextLogger {
	l := current().With(zap.String(constants.OtelTraceIDKey, traceId))
	return &ContextLogger{
		logger: l,
	}
}

// WithTraceIds creates a logger with trace.id and span.id in context
// traceId corresponds to the HTTP Header "Trace-Id"
// rootTraceId corresponds to the HTTP Header "Root-Trace-Id" and is stored as span.id
func WithTraceIds(traceId, rootTraceId string) *ContextLogger {
	l := current().With(
		zap.String(constants.OtelTraceIDKey, traceId),         // trace.id
		zap.String(constants.OtelRootTraceIDKey, rootTraceId), // span.id (Root-Trace-Id)
	)
	return &ContextLogger{
		logger: l,
	}
}

// WithContext creates a logger with custom context (for future use)
func WithContext(ctx context.Context) *ContextLogger {
	return &ContextLogger{
		logger: current(),
	}
}

// AddCallerSkip returns a logger whose caller field skips n more stack frames: a helper that logs on behalf of its
// caller uses it so that the line points at the caller.
func (cl *ContextLogger) AddCallerSkip(n int) *ContextLogger {
	return &ContextLogger{logger: cl.logger.WithOptions(zap.AddCallerSkip(n))}
}

// Logf logs at the given level.
func (cl *ContextLogger) Logf(level zapcore.Level, template string, args ...interface{}) {
	cl.logger.Sugar().Logf(level, template, args...)
}

// Recovered logs a recovered panic at ERROR with the panic value and the stack of the panicking goroutine. Call it from
// the deferred function that called recover(); where names the goroutine or handler (no request data).
func (cl *ContextLogger) Recovered(where string, recovered interface{}) {
	recoveredPanic(cl.logger, where, recovered)
}

// Recovered logs a recovered panic at ERROR with the panic value and the stack (see ContextLogger.Recovered).
func Recovered(where string, recovered interface{}) {
	recoveredPanic(current(), where, recovered)
}

// RecoverAndLog is deferred directly at the top of a goroutine (defer log.RecoverAndLog("worker")): a panic is
// logged at ERROR with its value and stack and the goroutine ends; the process keeps running.
func RecoverAndLog(where string) {
	if r := recover(); r != nil {
		recoveredPanic(current(), where, r)
	}
}

// noStacktrace disables zap's own stack trace: recoveredPanic adds the goroutine stack itself.
var noStacktrace = zap.LevelEnablerFunc(func(zapcore.Level) bool { return false })

func recoveredPanic(l *zap.Logger, where string, recovered interface{}) {
	// skip recoveredPanic and Recovered: the caller field points at the deferred function
	l.WithOptions(zap.AddStacktrace(noStacktrace), zap.AddCallerSkip(1)).Error("panic recovered",
		zap.String("where", where),
		zap.String("panic", fmt.Sprint(recovered)),
		zap.ByteString("stacktrace", debug.Stack()),
	)
}

// ContextLogger methods
func (cl *ContextLogger) Infof(template string, args ...interface{}) {
	cl.logger.Sugar().Infof(template, args...)
}

func (cl *ContextLogger) Info(args ...interface{}) {
	cl.logger.Sugar().Info(args...)
}

func (cl *ContextLogger) Errorf(template string, args ...interface{}) {
	cl.logger.Sugar().Errorf(template, args...)
}

func (cl *ContextLogger) Error(args ...interface{}) {
	cl.logger.Sugar().Error(args...)
}

func (cl *ContextLogger) Warnf(template string, args ...interface{}) {
	cl.logger.Sugar().Warnf(template, args...)
}

func (cl *ContextLogger) Warn(args ...interface{}) {
	cl.logger.Sugar().Warn(args...)
}

func (cl *ContextLogger) Debugf(template string, args ...interface{}) {
	cl.logger.Sugar().Debugf(template, args...)
}

func (cl *ContextLogger) Debug(args ...interface{}) {
	cl.logger.Sugar().Debug(args...)
}

func (cl *ContextLogger) Fatalf(template string, args ...interface{}) {
	cl.logger.Sugar().Fatalf(template, args...)
}

func (cl *ContextLogger) Fatal(args ...interface{}) {
	cl.logger.Sugar().Fatal(args...)
}

// Global logger methods (for backward compatibility)
func Infof(template string, args ...interface{}) {
	current().Sugar().Infof(template, args...)
}

func Info(args ...interface{}) {
	current().Sugar().Info(args...)
}

func Errorf(template string, args ...interface{}) {
	current().Sugar().Errorf(template, args...)
}

func Error(args ...interface{}) {
	current().Sugar().Error(args...)
}

func Warnf(template string, args ...interface{}) {
	current().Sugar().Warnf(template, args...)
}

func Warn(args ...interface{}) {
	current().Sugar().Warn(args...)
}

func Debugf(template string, args ...interface{}) {
	current().Sugar().Debugf(template, args...)
}

func Debug(args ...interface{}) {
	current().Sugar().Debug(args...)
}

func Fatalf(template string, args ...interface{}) {
	current().Sugar().Fatalf(template, args...)
}

func Fatal(args ...interface{}) {
	current().Sugar().Fatal(args...)
}

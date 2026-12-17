package pushserver

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

func waitEntries(t *testing.T, logs *observer.ObservedLogs, n int) []observer.LoggedEntry {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if logs.Len() >= n {
			return logs.AllUntimed()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("want %d log entries, got %d", n, logs.Len())
	return nil
}

func TestPushGroupMessageAsyncRecoversPanic(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()
	orig := pushGroupMessage
	defer func() { pushGroupMessage = orig }()
	pushGroupMessage = func(model.Env, PushGroupMessageParams) error { panic("push exploded") }

	PushGroupMessageAsync(model.Env{}, PushGroupMessageParams{})

	e := waitEntries(t, logs, 1)[0]
	fields := e.ContextMap()
	if e.Level != zapcore.ErrorLevel || e.Message != "panic recovered" || fields["where"] != "PushGroupMessageAsync" {
		t.Fatalf("unexpected entry: %v %q %v", e.Level, e.Message, fields)
	}
	if s, _ := fields["stacktrace"].(string); !strings.Contains(s, "TestPushGroupMessageAsyncRecoversPanic") {
		t.Errorf("stack missing the panicking function: %q", s)
	}
}

func TestPushGroupMessageAsyncFailureIsMaskedWarn(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()
	orig := pushGroupMessage
	defer func() { pushGroupMessage = orig }()
	pushGroupMessage = func(model.Env, PushGroupMessageParams) error {
		return errors.New(`Post "http://192.0.2.5:8080/push?k=v": dial tcp 192.0.2.5:8080: connect: connection refused`)
	}

	recipient := "3f1c9a0b7d2e4f6a8c0b1d3e5f7a9c1b3d5e7f9a1c3b5d7e9f1a3c5b7d9e1f3a"
	PushGroupMessageAsync(model.Env{}, PushGroupMessageParams{RecipientPubkey: recipient, NotificationKey: "k1"})

	e := waitEntries(t, logs, 1)[0]
	if e.Level != zapcore.WarnLevel {
		t.Errorf("level = %v, want warn", e.Level)
	}
	for _, nw := range []string{"192.0.2.5", "k=v", recipient} {
		if strings.Contains(e.Message, nw) {
			t.Errorf("message %q must not contain %q", e.Message, nw)
		}
	}
	if !strings.Contains(e.Message, "3f1c...1f3a") {
		t.Errorf("message should carry the masked recipient: %q", e.Message)
	}
}

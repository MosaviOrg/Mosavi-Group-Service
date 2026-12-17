package log

import (
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestLimiter(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()

	now := time.Unix(1000, 0)
	l := NewLimiter(time.Minute)
	l.now = func() time.Time { return now }

	l.Warnf("queue full %d", 1) // WARN
	l.Warnf("queue full %d", 2) // DEBUG
	l.Warnf("queue full %d", 3) // DEBUG
	now = now.Add(61 * time.Second)
	l.Warnf("queue full %d", 4) // WARN, 2 held back
	l.Warnf("queue full %d", 5) // DEBUG

	got := logs.AllUntimed()
	want := []struct {
		level zapcore.Level
		msg   string
	}{
		{zapcore.WarnLevel, "queue full 1"},
		{zapcore.DebugLevel, "queue full 2"},
		{zapcore.DebugLevel, "queue full 3"},
		{zapcore.WarnLevel, "queue full 4 (2 similar lines since the last one at DEBUG)"},
		{zapcore.DebugLevel, "queue full 5"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Level != w.level || got[i].Message != w.msg {
			t.Errorf("entry %d = %v %q, want %v %q", i, got[i].Level, got[i].Message, w.level, w.msg)
		}
	}
	if got[0].Caller.File == "" || !strings.HasSuffix(got[0].Caller.File, "limit_test.go") {
		t.Errorf("caller should be the code that called Warnf, got %s", got[0].Caller.File)
	}
}

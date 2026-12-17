package log

import (
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Go-Common/logsink"
)

// KV is the leveled logger handed to Go-Common packages: the configured level applies, the key/value pairs become
// fields, the caller is the line that logged, and ERROR lines get exactly one stack.
func TestKVLevelsFieldsCallerAndStack(t *testing.T) {
	buf := &syncBuffer{}
	l, err := newLogger("info", "", buf)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}
	restore := UseLoggerForTest(l)
	defer restore()

	var kv logsink.Logger = KV()
	kv.Debug("kv debug hidden", "k", 1)
	kv.Warn("kv warn", "service", "group-chat", "suppressed", 2)
	kv.Error("kv error", "id", "1-0")
	kv.Error("kv panic", "panic", "boom", "stack", "goroutine 1 [running]")

	got := lines(t, buf)
	if len(got) != 3 {
		t.Fatalf("want 3 lines (debug dropped at info), got %d: %s", len(got), buf.String())
	}
	if got[0]["level"] != "warn" || got[0]["msg"] != "kv warn" || got[0]["service"] != "group-chat" || got[0]["suppressed"] != float64(2) {
		t.Errorf("warn line = %v", got[0])
	}
	if _, ok := got[0]["stacktrace"]; ok {
		t.Errorf("WARN must not carry a stack trace: %v", got[0])
	}
	if _, ok := got[1]["stacktrace"]; !ok || got[1]["level"] != "error" || got[1]["id"] != "1-0" {
		t.Errorf("ERROR line must carry a stack trace: %v", got[1])
	}
	if _, ok := got[2]["stacktrace"]; ok || got[2]["stack"] != "goroutine 1 [running]" {
		t.Errorf("a line with its own stack must not get a second one: %v", got[2])
	}
	for _, line := range got {
		if c, _ := line["caller"].(string); !strings.HasPrefix(c, "log/kv_test.go:") {
			t.Errorf("caller should point at the test, got %q", c)
		}
	}
}

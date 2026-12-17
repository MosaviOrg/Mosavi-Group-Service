package log

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

type syncBuffer struct{ bytes.Buffer }

func (b *syncBuffer) Sync() error { return nil }

// lines decodes the JSON lines written to buf.
func lines(t *testing.T, buf *syncBuffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not a JSON line: %q (%v)", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestParseLevel(t *testing.T) {
	tests := []struct {
		in      string
		want    zapcore.Level
		wantErr bool
	}{
		{"", zapcore.InfoLevel, false},
		{"debug", zapcore.DebugLevel, false},
		{"INFO", zapcore.InfoLevel, false},
		{" warn ", zapcore.WarnLevel, false},
		{"warning", zapcore.WarnLevel, false},
		{"error", zapcore.ErrorLevel, false},
		{"verbose", zapcore.InfoLevel, true},
	}
	for _, tt := range tests {
		got, err := ParseLevel(tt.in)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("ParseLevel(%q) = %v, %v; want %v, error %t", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestNewLoggerLevelFormatAndStack(t *testing.T) {
	buf := &syncBuffer{}
	l, err := newLogger("info", "", buf)
	if err != nil {
		t.Fatalf("newLogger: %v", err)
	}
	restore := UseLoggerForTest(l)
	defer restore()

	Debugf("hidden %d", 1)
	Infof("shown %d", 2)
	WithTraceIds("t1", "r1").Warnf("warned")
	Errorf("failed")

	got := lines(t, buf)
	if len(got) != 3 {
		t.Fatalf("want 3 lines (debug filtered), got %d: %s", len(got), buf.String())
	}
	if got[0]["msg"] != "shown 2" || got[0]["level"] != "info" {
		t.Errorf("unexpected info line: %v", got[0])
	}
	if c, _ := got[0]["caller"].(string); !strings.HasPrefix(c, "log/logger_test.go:") {
		t.Errorf("caller should point at the test, got %q", c)
	}
	if got[1]["trace.id"] != "t1" || got[1]["root.trace.id"] != "r1" {
		t.Errorf("trace ids missing: %v", got[1])
	}
	if _, ok := got[1]["stacktrace"]; ok {
		t.Errorf("WARN must not carry a stack trace: %v", got[1])
	}
	if _, ok := got[2]["stacktrace"]; !ok {
		t.Errorf("ERROR must carry a stack trace: %v", got[2])
	}
}

func TestNewLoggerUnknownValues(t *testing.T) {
	buf := &syncBuffer{}
	if _, err := newLogger("verbose", "", buf); err == nil || !strings.Contains(err.Error(), "verbose") {
		t.Errorf("unknown level should be reported, got %v", err)
	}
	if _, err := newLogger("info", "xml", buf); err == nil || !strings.Contains(err.Error(), "xml") {
		t.Errorf("unknown format should be reported, got %v", err)
	}
	l, err := newLogger("debug", "console", buf)
	if err != nil {
		t.Fatalf("console: %v", err)
	}
	l.Info("plain")
	if strings.HasPrefix(strings.TrimSpace(buf.String()), "{") {
		t.Errorf("console format should not write JSON: %q", buf.String())
	}
}

func panickingWorker() {
	defer func() {
		if r := recover(); r != nil {
			WithTraceId("t2").Recovered("test worker", r)
		}
	}()
	var m map[string]int
	m["x"] = 1 // nil map write panics
}

func TestRecoveredLogsStack(t *testing.T) {
	buf := &syncBuffer{}
	l, _ := newLogger("info", "", buf)
	restore := UseLoggerForTest(l)
	defer restore()

	panickingWorker()

	got := lines(t, buf)
	if len(got) != 1 {
		t.Fatalf("want one line, got %d: %s", len(got), buf.String())
	}
	line := got[0]
	if line["level"] != "error" || line["msg"] != "panic recovered" || line["where"] != "test worker" || line["trace.id"] != "t2" {
		t.Errorf("unexpected line: %v", line)
	}
	if p, _ := line["panic"].(string); !strings.Contains(p, "nil map") {
		t.Errorf("panic value missing: %v", line["panic"])
	}
	if s, _ := line["stacktrace"].(string); !strings.Contains(s, "panickingWorker") {
		t.Errorf("stack should contain the panicking function, got %q", s)
	}
	if c, _ := line["caller"].(string); !strings.HasPrefix(c, "log/logger_test.go:") {
		t.Errorf("caller should point at the deferred function, got %q", c)
	}
}

func TestRecoverAndLog(t *testing.T) {
	buf := &syncBuffer{}
	l, _ := newLogger("info", "", buf)
	restore := UseLoggerForTest(l)
	defer restore()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer RecoverAndLog("test goroutine")
		panic("boom")
	}()
	<-done

	got := lines(t, buf)
	if len(got) != 1 || got[0]["level"] != "error" || got[0]["where"] != "test goroutine" || got[0]["panic"] != "boom" {
		t.Fatalf("unexpected lines: %v", got)
	}
	if s, _ := got[0]["stacktrace"].(string); !strings.Contains(s, "TestRecoverAndLog") {
		t.Errorf("stack should contain the goroutine, got %q", s)
	}
}

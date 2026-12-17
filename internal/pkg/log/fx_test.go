package log

import (
	"errors"
	"strings"
	"testing"

	"go.uber.org/fx/fxevent"
)

// fx events go through the service logger: wiring events at DEBUG, failures at ERROR with a sanitised error.
func TestFxLoggerLevelsAndSanitisedErrors(t *testing.T) {
	for _, tc := range []struct {
		level     string
		wantLines int
	}{{"info", 1}, {"debug", 2}} {
		buf := &syncBuffer{}
		l, err := newLogger(tc.level, "", buf)
		if err != nil {
			t.Fatalf("newLogger: %v", err)
		}
		restore := UseLoggerForTest(l)
		fl := FxLogger()
		fl.LogEvent(&fxevent.Provided{ConstructorName: "infra.NewRedis()", OutputTypeNames: []string{"*infra.Redis"}})
		fl.LogEvent(&fxevent.Invoked{FunctionName: "server.Run()", Err: errors.New("connect postgres://" + "gruser:" + "pw-x9@10.9.8.7:5432/group failed")})
		restore()

		got := lines(t, buf)
		if len(got) != tc.wantLines {
			t.Fatalf("level %s: want %d lines, got %d: %s", tc.level, tc.wantLines, len(got), buf.String())
		}
		last := got[len(got)-1]
		if last["level"] != "error" || last["msg"] != "fx: invoke failed" || last["function"] != "server.Run()" {
			t.Errorf("failure line = %v", last)
		}
		if e, _ := last["error"].(string); e == "" || strings.Contains(e, "pw-x9") || strings.Contains(e, "10.9.8.7") {
			t.Errorf("error not sanitised: %q", e)
		}
		if tc.level == "debug" && (got[0]["msg"] != "fx: provided" || got[0]["level"] != "debug") {
			t.Errorf("wiring event = %v", got[0])
		}
	}
}

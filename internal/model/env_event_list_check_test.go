package model

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
)

// The eventList check mode is enforce when not configured; ENV_CONTENTS and the environment variable can set it, the
// environment variable wins; startup fails on an invalid value.
func TestNewEnvEventListCheckMode(t *testing.T) {
	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{}}`)
	if got := NewEnv().Basic.GetEventListCheckMode(); got != constants.EventListCheckEnforce {
		t.Fatalf("default: want enforce, got %q", got)
	}

	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{"eventListCheckMode":"report"}}`)
	if got := NewEnv().Basic.GetEventListCheckMode(); got != constants.EventListCheckReport {
		t.Fatalf("ENV_CONTENTS: want report, got %q", got)
	}

	EnvConfig = Env{}
	t.Setenv("GROUP_EVENTLIST_CHECK_MODE", " Off ")
	if got := NewEnv().Basic.GetEventListCheckMode(); got != constants.EventListCheckOff {
		t.Fatalf("environment variable: want off, got %q", got)
	}

	EnvConfig = Env{}
	t.Setenv("GROUP_EVENTLIST_CHECK_MODE", "strict")
	defer func() {
		if recover() == nil {
			t.Fatal("an invalid mode must fail at startup")
		}
	}()
	NewEnv()
}

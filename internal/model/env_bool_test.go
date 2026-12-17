package model

import "testing"

// Startup fails when a boolean environment variable override is not a boolean.
func TestNewEnvInvalidBoolEnvVarFails(t *testing.T) {
	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{}}`)
	t.Setenv("GROUP_SYNC_MEMBER_CHECK_DISABLED", "on")

	defer func() {
		if recover() == nil {
			t.Fatal("an invalid GROUP_SYNC_MEMBER_CHECK_DISABLED should make startup fail")
		}
	}()

	NewEnv()
}

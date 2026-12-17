package model

import "testing"

// LOG_LEVEL overrides Basic.LogLevel when it is set and not blank.
func TestApplyLogLevelEnv(t *testing.T) {
	b := Basic{LogLevel: "warn"}
	t.Setenv("LOG_LEVEL", "  ")
	applyLogLevelEnv(&b)
	if b.LogLevel != "warn" {
		t.Fatalf("blank LOG_LEVEL must keep the configured level, got %q", b.LogLevel)
	}
	t.Setenv("LOG_LEVEL", " debug ")
	applyLogLevelEnv(&b)
	if b.LogLevel != "debug" {
		t.Fatalf("LOG_LEVEL must override the configured level, got %q", b.LogLevel)
	}
}

// NewEnv applies LOG_LEVEL before it rebuilds the logger.
func TestNewEnvLogLevelFromEnvironment(t *testing.T) {
	t.Cleanup(func() { EnvConfig = Env{} })
	t.Setenv("ENV_CONTENTS", `{"basic":{"logLevel":"warn"}}`)

	EnvConfig = Env{}
	t.Setenv("LOG_LEVEL", "debug")
	if got := NewEnv().Basic.LogLevel; got != "debug" {
		t.Fatalf("with LOG_LEVEL=debug: got %q", got)
	}

	EnvConfig = Env{}
	t.Setenv("LOG_LEVEL", "")
	if got := NewEnv().Basic.LogLevel; got != "warn" {
		t.Fatalf("without LOG_LEVEL: want the configured warn, got %q", got)
	}
}

package model

import "testing"

// the member check is on by default; the environment variable GROUP_SYNC_MEMBER_CHECK_DISABLED takes precedence over ENV_CONTENTS.
func TestNewEnvGroupSyncMemberCheckSwitch(t *testing.T) {
	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{}}`)
	if cfg := NewEnv(); cfg.Basic.GroupSyncMemberCheckDisabled {
		t.Fatal("the member check should be on when not configured (Disabled=false)")
	}

	EnvConfig = Env{}
	t.Setenv("GROUP_SYNC_MEMBER_CHECK_DISABLED", "true")
	if cfg := NewEnv(); !cfg.Basic.GroupSyncMemberCheckDisabled {
		t.Fatal("the environment variable did not take effect")
	}
}

// the upgrade caller check is on by default; the environment variable GROUP_UPGRADE_AUTH_CHECK_DISABLED takes precedence over ENV_CONTENTS.
func TestNewEnvGroupUpgradeAuthCheckSwitch(t *testing.T) {
	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{}}`)
	if cfg := NewEnv(); cfg.Basic.GroupUpgradeAuthCheckDisabled {
		t.Fatal("the upgrade caller check should be on when not configured (Disabled=false)")
	}

	EnvConfig = Env{}
	t.Setenv("GROUP_UPGRADE_AUTH_CHECK_DISABLED", "true")
	if cfg := NewEnv(); !cfg.Basic.GroupUpgradeAuthCheckDisabled {
		t.Fatal("the environment variable did not take effect")
	}
}

// the join ticket and the join rate limit are on by default; the environment variables take precedence over ENV_CONTENTS.
func TestNewEnvJoinGuardSwitches(t *testing.T) {
	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{}}`)
	cfg := NewEnv()
	if cfg.Basic.JoinGenkeyTicketDisabled || cfg.Basic.JoinRateLimitDisabled {
		t.Fatal("the join ticket and the join rate limit should be on when not configured")
	}
	if got := cfg.Basic.GetJoinRatePerPubkeyHourly(); got != 10 {
		t.Fatalf("default pubkey limit = %d, want 10", got)
	}
	if cfg.Basic.JoinRateLimitPerIPHourly != 0 {
		t.Fatal("the IP limit should be off by default")
	}

	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{"JoinRateLimitPerPubkeyHourly":-1,"JoinRateLimitPerIPHourly":50}}`)
	cfg = NewEnv()
	if got := cfg.Basic.GetJoinRatePerPubkeyHourly(); got != -1 {
		t.Fatalf("a negative value should mean unlimited, got %d", got)
	}
	if cfg.Basic.JoinRateLimitPerIPHourly != 50 {
		t.Fatalf("the IP limit setting did not take effect: %d", cfg.Basic.JoinRateLimitPerIPHourly)
	}

	EnvConfig = Env{}
	t.Setenv("GROUP_JOIN_GENKEY_TICKET_DISABLED", "true")
	t.Setenv("GROUP_JOIN_RATE_LIMIT_DISABLED", "true")
	cfg = NewEnv()
	if !cfg.Basic.JoinGenkeyTicketDisabled || !cfg.Basic.JoinRateLimitDisabled {
		t.Fatal("the environment variables did not take effect")
	}
}

// invite rate limit: on by default with the default limits; the environment variables take precedence; the no-review
// join switch can be turned on by an environment variable.
func TestNewEnvInviteGuardSwitches(t *testing.T) {
	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{}}`)
	cfg := NewEnv()
	if cfg.Basic.InviteRateLimitDisabled || cfg.Basic.NoReviewJoinDisabled {
		t.Fatal("when not configured the invite rate limit should be on and the no-review join switch off")
	}
	if a, b, c := cfg.Basic.GetInviteRateGroupsPerInviterHourly(), cfg.Basic.GetInviteRateInviteesPerInviterHourly(), cfg.Basic.GetInviteRateGroupsPerInviteeHourly(); a != 10 || b != 50 || c != 10 {
		t.Fatalf("default limits = %d/%d/%d, want 10/50/10", a, b, c)
	}

	EnvConfig = Env{}
	t.Setenv("ENV_CONTENTS", `{"basic":{"InviteRateGroupsPerInviterHourly":-1,"InviteRateInviteesPerInviterHourly":3,"InviteRateGroupsPerInviteeHourly":2}}`)
	cfg = NewEnv()
	if a, b, c := cfg.Basic.GetInviteRateGroupsPerInviterHourly(), cfg.Basic.GetInviteRateInviteesPerInviterHourly(), cfg.Basic.GetInviteRateGroupsPerInviteeHourly(); a != -1 || b != 3 || c != 2 {
		t.Fatalf("the settings did not take effect: %d/%d/%d", a, b, c)
	}

	EnvConfig = Env{}
	t.Setenv("GROUP_INVITE_RATE_LIMIT_DISABLED", "true")
	t.Setenv("GROUP_NO_REVIEW_JOIN_DISABLED", "true")
	cfg = NewEnv()
	if !cfg.Basic.InviteRateLimitDisabled || !cfg.Basic.NoReviewJoinDisabled {
		t.Fatal("the environment variables did not take effect")
	}
}

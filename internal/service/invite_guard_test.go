package service

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
)

func TestInviteRateInviterGroups(t *testing.T) {
	ctx := apicontext.New()
	g, mr := newTestJoinGuard(t, model.Basic{InviteRateGroupsPerInviterHourly: 2, InviteRateInviteesPerInviterHourly: -1, InviteRateGroupsPerInviteeHourly: -1})

	if err := g.CheckInviteRate(ctx, "g1", "inv", []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckInviteRate(ctx, "g2", "inv", []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckInviteRate(ctx, "g3", "inv", []string{"b"}, false); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("the 3rd distinct group should return 6634, got %v", err)
	}
	// the same group again does not count (retry after a version conflict)
	if err := g.CheckInviteRate(ctx, "g1", "inv", []string{"c"}, false); err != nil {
		t.Fatalf("a retry in the same group should be allowed: %v", err)
	}
	// the group owner / admins are not limited
	if err := g.CheckInviteRate(ctx, "g9", "inv", []string{"d"}, true); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckSharerRate(ctx, "g9", "inv", true); err != nil {
		t.Fatal(err)
	}
	// other inviters are not affected
	if err := g.CheckInviteRate(ctx, "g3", "other", []string{"b"}, false); err != nil {
		t.Fatal(err)
	}
	// the next hour starts over
	base := time.Now()
	g.now = func() time.Time { return base.Add(time.Hour) }
	mr.FastForward(time.Hour)
	if err := g.CheckInviteRate(ctx, "g3", "inv", []string{"b"}, false); err != nil {
		t.Fatalf("the next hour should be allowed again: %v", err)
	}
}

// Joins through a member's shared invitation use a count separate from that member's own member/invite calls (same
// limit), so that people joining through the invitation cannot block the member's invitations.
func TestInviteRateSharerCountSeparate(t *testing.T) {
	ctx := apicontext.New()
	g, _ := newTestJoinGuard(t, model.Basic{InviteRateGroupsPerInviterHourly: 2, InviteRateInviteesPerInviterHourly: -1, InviteRateGroupsPerInviteeHourly: -1})

	for _, gid := range []string{"g1", "g2"} {
		if err := g.CheckSharerRate(ctx, gid, "mem", false); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.CheckSharerRate(ctx, "g3", "mem", false); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("the sharer's 3rd distinct group should return 6634, got %v", err)
	}
	// the same group again does not count; a sharer who is the group owner / an admin is not limited
	if err := g.CheckSharerRate(ctx, "g1", "mem", false); err != nil {
		t.Fatalf("the same group again should be allowed: %v", err)
	}
	if err := g.CheckSharerRate(ctx, "g9", "mem", true); err != nil {
		t.Fatal(err)
	}
	// the sharer quota is used up, the member's own invitations still have their full quota
	for _, gid := range []string{"g3", "g4"} {
		if err := g.CheckInviteRate(ctx, gid, "mem", []string{"a"}, false); err != nil {
			t.Fatalf("the member's own invitation in %s should be allowed: %v", gid, err)
		}
	}
	if err := g.CheckInviteRate(ctx, "g5", "mem", []string{"a"}, false); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("the member's 3rd distinct group as inviter should return 6634, got %v", err)
	}
	sharer, _ := g.rds.Client.SCard(constants.RedisInviteRateSharerGroupsPrefix + "mem:" + g.bucket()).Result()
	inviter, _ := g.rds.Client.SCard(constants.RedisInviteRateInviterGroupsPrefix + "mem:" + g.bucket()).Result()
	if sharer != 2 || inviter != 2 {
		t.Fatalf("sharer / inviter counts = %d / %d, want 2 / 2", sharer, inviter)
	}
}

func TestInviteRateInviteesAndAtomicity(t *testing.T) {
	ctx := apicontext.New()
	g, _ := newTestJoinGuard(t, model.Basic{InviteRateGroupsPerInviterHourly: -1, InviteRateInviteesPerInviterHourly: 3, InviteRateGroupsPerInviteeHourly: 1})

	if err := g.CheckInviteRate(ctx, "g1", "inv", []string{"a", "b"}, false); err != nil {
		t.Fatal(err)
	}
	// one batch above the remaining quota: the whole batch is rejected and takes no quota
	if err := g.CheckInviteRate(ctx, "g1", "inv", []string{"c", "d"}, false); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("above the people limit should return 6634, got %v", err)
	}
	if err := g.CheckInviteRate(ctx, "g1", "inv", []string{"c"}, false); err != nil {
		t.Fatalf("a rejected batch should not take quota: %v", err)
	}
	// people already counted do not count again on a retry
	if err := g.CheckInviteRate(ctx, "g1", "inv", []string{"a", "b", "c"}, false); err != nil {
		t.Fatalf("a retry should be allowed: %v", err)
	}

	// distinct groups an invitee is added to per hour (1); a rejected request is not counted for the inviter either
	// (all counters of a request are checked before any is counted)
	if err := g.CheckInviteRate(ctx, "g2", "inv2", []string{"a"}, false); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("a's 2nd group should return 6634, got %v", err)
	}
	for _, prefix := range []string{constants.RedisInviteRateInviterInviteesPrefix, constants.RedisInviteRateInviterGroupsPrefix} {
		if n, _ := g.rds.Client.SCard(prefix + "inv2:" + g.bucket()).Result(); n != 0 {
			t.Fatalf("a rejected request should not be counted for the inviter (%s), got %d", prefix, n)
		}
	}
}

func TestInviteRateDisabledAndRedisDown(t *testing.T) {
	ctx := apicontext.New()
	g, _ := newTestJoinGuard(t, model.Basic{InviteRateLimitDisabled: true, InviteRateGroupsPerInviterHourly: 1})
	for i := 0; i < 5; i++ {
		if err := g.CheckInviteRate(ctx, fmt.Sprintf("g%d", i), "inv", []string{"a"}, false); err != nil {
			t.Fatalf("should not limit when disabled: %v", err)
		}
	}

	g2, mr := newTestJoinGuard(t, model.Basic{InviteRateGroupsPerInviterHourly: 1})
	mr.Close()
	if err := g2.CheckInviteRate(ctx, "g1", "inv", []string{"a"}, false); err != nil {
		t.Fatalf("should allow when Redis is unavailable: %v", err)
	}
	if err := g2.CheckSharerRate(ctx, "g1", "inv", false); err != nil {
		t.Fatalf("should allow when Redis is unavailable: %v", err)
	}

	var nilGuard *JoinGuard
	if err := nilGuard.CheckInviteRate(ctx, "g1", "inv", []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
}

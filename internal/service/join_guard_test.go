package service

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
)

func newTestJoinGuard(t *testing.T, basic model.Basic) (*JoinGuard, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	port, _ := strconv.Atoi(mr.Port())
	cfg := model.Env{Basic: basic, RedisConfig: model.RedisConfig{Host: mr.Host(), Port: port}}
	return NewJoinGuard(cfg, infra.NewRedis(cfg)), mr
}

// The counters of one request are checked and counted atomically: when the IP counter rejects, the pubkey counter of the
// same request is not counted either (nothing has to be taken back).
func TestJoinGuardRateRejectedRequestCountsNowhere(t *testing.T) {
	ctx := apicontext.New()
	g, _ := newTestJoinGuard(t, model.Basic{JoinRateLimitPerIPHourly: 1})
	if err := g.CheckRate(ctx, "a", "p1", "203.0.113.9"); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckRate(ctx, "b", "p2", "203.0.113.9"); !errors.Is(err, xerror.JoinRateLimitExceeded) {
		t.Fatalf("the 2nd distinct group from the same IP should be rejected, got %v", err)
	}
	if n, _ := g.rds.Client.SCard(constants.RedisJoinRatePubkeyPrefix + "p2:" + g.bucket()).Result(); n != 0 {
		t.Fatalf("the rejected request should not be counted for its pubkey, got %d", n)
	}
	if n, _ := g.rds.Client.SCard(constants.RedisJoinRateIPPrefix + "203.0.113.9:" + g.bucket()).Result(); n != 1 {
		t.Fatalf("the IP counter should keep only the allowed group, got %d", n)
	}
}

// Concurrent requests of one pubkey for new groups at the limit: exactly the allowed number passes, and every request
// that passed stays counted (no request can remove what another one counted).
func TestJoinGuardRateConcurrent(t *testing.T) {
	ctx := apicontext.New()
	g, _ := newTestJoinGuard(t, model.Basic{JoinRateLimitPerPubkeyHourly: 3})
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := map[string]bool{}
	for i := 0; i < 20; i++ {
		for _, gid := range []string{"g" + strconv.Itoa(i), "g" + strconv.Itoa(i)} {
			wg.Add(1)
			go func(gid string) {
				defer wg.Done()
				if err := g.CheckRate(ctx, gid, "pk", ""); err == nil {
					mu.Lock()
					allowed[gid] = true
					mu.Unlock()
				}
			}(gid)
		}
	}
	wg.Wait()
	members, err := g.rds.Client.SMembers(constants.RedisJoinRatePubkeyPrefix + "pk:" + g.bucket()).Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(allowed) != 3 || len(members) != 3 {
		t.Fatalf("allowed groups = %d, counted = %d, want 3 / 3", len(allowed), len(members))
	}
	for _, m := range members {
		if !allowed[m] {
			t.Fatalf("counted group %s was not allowed", m)
		}
	}
}

func TestJoinGuardTicket(t *testing.T) {
	ctx := apicontext.New()
	g, mr := newTestJoinGuard(t, model.Basic{})

	// not issued: rejected (6610)
	if err := g.CheckTicket(ctx, "g1", "pk1"); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatalf("no ticket should return 6610, got %v", err)
	}
	if err := g.IssueTicket(ctx, "g1", "pk1"); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckTicket(ctx, "g1", "pk1"); err != nil {
		t.Fatalf("should be allowed after issuing: %v", err)
	}
	// the ticket is bound to the group and the pubkey
	if err := g.CheckTicket(ctx, "g2", "pk1"); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatal("another group should not be allowed")
	}
	if err := g.CheckTicket(ctx, "g1", "pk2"); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatal("another pubkey should not be allowed")
	}
	// single use
	g.ConsumeTicket(ctx, "g1", "pk1")
	if err := g.CheckTicket(ctx, "g1", "pk1"); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatal("should be invalid after consumption")
	}
	// expiry
	_ = g.IssueTicket(ctx, "g1", "pk1")
	mr.FastForward(31 * time.Minute)
	if err := g.CheckTicket(ctx, "g1", "pk1"); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatal("should expire after 30 minutes")
	}
	// Redis unavailable: not allowed
	mr.Close()
	if err := g.CheckTicket(ctx, "g1", "pk1"); !errors.Is(err, xerror.CacheError) {
		t.Fatalf("should return CacheError when Redis is unavailable, got %v", err)
	}
	if err := g.IssueTicket(ctx, "g1", "pk1"); !errors.Is(err, xerror.CacheError) {
		t.Fatalf("issuing should return CacheError when Redis is unavailable, got %v", err)
	}
}

func TestJoinGuardTicketDisabledAndNil(t *testing.T) {
	ctx := apicontext.New()
	g, mr := newTestJoinGuard(t, model.Basic{JoinGenkeyTicketDisabled: true})
	if err := g.CheckTicket(ctx, "g1", "pk1"); err != nil {
		t.Fatalf("should be allowed when disabled: %v", err)
	}
	mr.Close()
	if err := g.IssueTicket(ctx, "g1", "pk1"); err != nil {
		t.Fatalf("a failed issue should only be logged when disabled: %v", err)
	}

	var nilGuard *JoinGuard
	if err := nilGuard.CheckTicket(ctx, "g1", "pk1"); !errors.Is(err, xerror.CacheError) {
		t.Fatalf("should not be allowed when not injected, got %v", err)
	}
	if err := nilGuard.CheckRate(ctx, "g1", "pk1", "192.0.2.10"); err != nil {
		t.Fatalf("the rate limit is skipped when not injected: %v", err)
	}
}

func TestJoinGuardRatePerPubkey(t *testing.T) {
	ctx := apicontext.New()
	g, mr := newTestJoinGuard(t, model.Basic{JoinRateLimitPerPubkeyHourly: 3})
	now := time.Unix(1_800_000_000, 0)
	g.now = func() time.Time { return now }

	for i, gid := range []string{"a", "b", "c"} {
		if err := g.CheckRate(ctx, gid, "pk", ""); err != nil {
			t.Fatalf("group %d should be allowed: %v", i+1, err)
		}
	}
	// retrying the same group does not count again
	if err := g.CheckRate(ctx, "a", "pk", ""); err != nil {
		t.Fatalf("retrying the same group should be allowed: %v", err)
	}
	if err := g.CheckRate(ctx, "d", "pk", ""); !errors.Is(err, xerror.JoinRateLimitExceeded) {
		t.Fatalf("the 4th distinct group should be rejected with 6633, got %v", err)
	}
	// a rejected group takes no slot
	if err := g.CheckRate(ctx, "d", "pk", ""); !errors.Is(err, xerror.JoinRateLimitExceeded) {
		t.Fatal("should still be rejected")
	}
	// other pubkeys are not affected
	if err := g.CheckRate(ctx, "d", "pk2", ""); err != nil {
		t.Fatalf("another pubkey should be allowed: %v", err)
	}
	// the next hour starts over
	now = now.Add(time.Hour)
	if err := g.CheckRate(ctx, "d", "pk", ""); err != nil {
		t.Fatalf("the next window should be allowed: %v", err)
	}
	// Redis unavailable: allowed (the main protection is the join ticket)
	mr.Close()
	if err := g.CheckRate(ctx, "e", "pk", ""); err != nil {
		t.Fatalf("the rate limit should allow when Redis is unavailable: %v", err)
	}
}

func TestJoinGuardRateDefaultsAndIP(t *testing.T) {
	ctx := apicontext.New()

	// defaults: 10 per pubkey per hour, IP unlimited
	g, _ := newTestJoinGuard(t, model.Basic{})
	for i := 0; i < 10; i++ {
		if err := g.CheckRate(ctx, "g"+strconv.Itoa(i), "pk", "198.51.100.7"); err != nil {
			t.Fatalf("default: attempt %d should be allowed: %v", i+1, err)
		}
	}
	if err := g.CheckRate(ctx, "g10", "pk", "198.51.100.7"); !errors.Is(err, xerror.JoinRateLimitExceeded) {
		t.Fatalf("default: the 11th should be rejected, got %v", err)
	}
	for i := 0; i < 30; i++ {
		if err := g.CheckRate(ctx, "h"+strconv.Itoa(i), "pk-"+strconv.Itoa(i), "198.51.100.7"); err != nil {
			t.Fatalf("IP is unlimited by default: %v", err)
		}
	}

	// IP limit enabled
	g2, _ := newTestJoinGuard(t, model.Basic{JoinRateLimitPerIPHourly: 2})
	_ = g2.CheckRate(ctx, "a", "p1", "203.0.113.5")
	_ = g2.CheckRate(ctx, "b", "p2", "203.0.113.5")
	if err := g2.CheckRate(ctx, "c", "p3", "203.0.113.5"); !errors.Is(err, xerror.JoinRateLimitExceeded) {
		t.Fatalf("the 3rd distinct group from the same IP should be rejected, got %v", err)
	}
	// several people at the same place scanning the same group: not counted again
	if err := g2.CheckRate(ctx, "a", "p9", "203.0.113.5"); err != nil {
		t.Fatalf("the same group is not counted again: %v", err)
	}

	// disabled / unlimited
	g3, _ := newTestJoinGuard(t, model.Basic{JoinRateLimitDisabled: true, JoinRateLimitPerPubkeyHourly: 1})
	g4, _ := newTestJoinGuard(t, model.Basic{JoinRateLimitPerPubkeyHourly: -1})
	for i := 0; i < 5; i++ {
		if err := g3.CheckRate(ctx, "x"+strconv.Itoa(i), "pk", ""); err != nil {
			t.Fatalf("should be allowed when disabled: %v", err)
		}
		if err := g4.CheckRate(ctx, "x"+strconv.Itoa(i), "pk", ""); err != nil {
			t.Fatalf("a negative limit should be unlimited: %v", err)
		}
	}
}

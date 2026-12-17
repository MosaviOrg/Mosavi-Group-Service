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

func TestCreateRatePerCreator(t *testing.T) {
	ctx := apicontext.New()
	g, mr := newTestJoinGuard(t, model.Basic{CreateRateGroupsPerCreatorHourly: 2})

	for _, gid := range []string{"g1", "g2"} {
		if err := g.CheckCreateRate(ctx, gid, "c"); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.CheckCreateRate(ctx, "g3", "c"); !errors.Is(err, xerror.GroupCreateRateLimitExceeded) {
		t.Fatalf("the creator's 3rd group should return 6635, got %v", err)
	}
	// a rejected request counts nowhere; a retry of the same group does not count again; other creators are not affected
	if n, _ := g.rds.Client.SCard(constants.RedisCreateRateCreatorGroupsPrefix + "c:" + g.bucket()).Result(); n != 2 {
		t.Fatalf("the creator count should stay 2, got %d", n)
	}
	if err := g.CheckCreateRate(ctx, "g1", "c"); err != nil {
		t.Fatalf("a retry of the same group should be allowed: %v", err)
	}
	if err := g.CheckCreateRate(ctx, "g3", "other"); err != nil {
		t.Fatal(err)
	}
	// the next hour starts over
	base := time.Now()
	g.now = func() time.Time { return base.Add(time.Hour) }
	mr.FastForward(time.Hour)
	if err := g.CheckCreateRate(ctx, "g4", "c"); err != nil {
		t.Fatalf("the next hour should be allowed again: %v", err)
	}
}

func TestCreateRateDefaultsSwitchesAndRedisDown(t *testing.T) {
	ctx := apicontext.New()
	g, _ := newTestJoinGuard(t, model.Basic{})
	for i := 0; i < constants.DefaultCreateRateGroupsPerCreatorHourly; i++ {
		if err := g.CheckCreateRate(ctx, fmt.Sprintf("g%d", i), "c"); err != nil {
			t.Fatalf("group %d: %v", i, err)
		}
	}
	if err := g.CheckCreateRate(ctx, "gx", "c"); !errors.Is(err, xerror.GroupCreateRateLimitExceeded) {
		t.Fatalf("above the default (%d) should return 6635, got %v", constants.DefaultCreateRateGroupsPerCreatorHourly, err)
	}

	for _, basic := range []model.Basic{{CreateRateLimitDisabled: true, CreateRateGroupsPerCreatorHourly: 1}, {CreateRateGroupsPerCreatorHourly: -1}} {
		g2, _ := newTestJoinGuard(t, basic)
		for i := 0; i < 30; i++ {
			if err := g2.CheckCreateRate(ctx, fmt.Sprintf("g%d", i), "c"); err != nil {
				t.Fatalf("%+v should not limit: %v", basic, err)
			}
		}
	}

	g3, mr := newTestJoinGuard(t, model.Basic{CreateRateGroupsPerCreatorHourly: 1})
	mr.Close()
	if err := g3.CheckCreateRate(ctx, "g1", "c"); err != nil {
		t.Fatalf("should allow when Redis is unavailable: %v", err)
	}
	var nilGuard *JoinGuard
	if err := nilGuard.CheckCreateRate(ctx, "g1", "c"); err != nil {
		t.Fatal(err)
	}
}

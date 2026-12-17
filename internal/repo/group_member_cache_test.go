package repo

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
)

func TestGroupMembersCacheKey(t *testing.T) {
	cases := []struct {
		name    string
		groupID string
		want    string
	}{
		{"normal", "group-abc", "group:members:group-abc"},
		{"empty", "", "group:members:"},
		{"with_special", "g/!:?", "group:members:g/!:?"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GroupMembersCacheKey(c.groupID)
			if got != c.want {
				t.Errorf("GroupMembersCacheKey(%q) = %q, want %q", c.groupID, got, c.want)
			}
		})
	}
}

// setupRedis starts a miniredis instance and returns the infra.Redis container + handle.
// Closed by t.Cleanup.
func setupRedis(t *testing.T) (*infra.Redis, *miniredis.Miniredis) {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	return &infra.Redis{Client: c}, mr
}

func TestInvalidateMembersCache_DeletesKey(t *testing.T) {
	r, mr := setupRedis(t)
	if err := mr.Set(GroupMembersCacheKey("g-inv"), `["a","b"]`); err != nil {
		t.Fatalf("miniredis Set: %v", err)
	}

	repo := &GroupMemberRepo{redis: r}
	repo.InvalidateMembersCache("g-inv")

	if mr.Exists(GroupMembersCacheKey("g-inv")) {
		t.Error("InvalidateMembersCache should delete the cache key")
	}
}

func TestInvalidateMembersCache_NilRedis_NoOp(t *testing.T) {
	repo := &GroupMemberRepo{redis: nil}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("InvalidateMembersCache with nil redis should not panic, got %v", r)
		}
	}()
	repo.InvalidateMembersCache("anything")
}

func TestInvalidateMembersCache_EmptyGroupID_NoOp(t *testing.T) {
	r, mr := setupRedis(t)
	if err := mr.Set("other:key", "x"); err != nil {
		t.Fatalf("miniredis Set: %v", err)
	}

	repo := &GroupMemberRepo{redis: r}
	repo.InvalidateMembersCache("")

	if !mr.Exists("other:key") {
		t.Error("empty groupID Invalidate should be a no-op (not flush all)")
	}
}

func TestInvalidateMembersCache_RedisError_NoPanic(t *testing.T) {
	r, mr := setupRedis(t)
	mr.Close() // close Redis to simulate a failure

	repo := &GroupMemberRepo{redis: r}
	defer func() {
		if rec := recover(); rec != nil {
			t.Errorf("redis error should not panic, got %v", rec)
		}
	}()
	repo.InvalidateMembersCache("g-redis-down")
}

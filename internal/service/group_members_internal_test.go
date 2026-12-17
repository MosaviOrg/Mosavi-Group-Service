package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
)

// fakeRepo implements the groupMemberRepoReader interface and answers GetActiveMemberPubkeys with preset return values.
type fakeRepo struct {
	members []string
	err     error
	callN   int
}

func (f *fakeRepo) GetActiveMemberPubkeys(ctx *apicontext.ApiContext, groupID string) ([]string, error) {
	f.callN++
	if f.err != nil {
		return nil, f.err
	}
	return f.members, nil
}

func newTestCtx() *apicontext.ApiContext {
	return &apicontext.ApiContext{
		Context:     context.Background(),
		TraceId:     "test-trace",
		RootTraceId: "test-root-trace",
	}
}

// setupMiniredis starts a real in-memory Redis; closed by t.Cleanup.
func setupMiniredis(t *testing.T) (*infra.Redis, *miniredis.Miniredis) {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	return &infra.Redis{Client: c}, mr
}

func newService(repo groupMemberRepoReader, r *infra.Redis) *GroupMembersInternalService {
	return &GroupMembersInternalService{memberRepo: repo, redis: r}
}

// ---------- Test cases ----------

func TestGetActiveMembers_CacheHit_SkipsDB(t *testing.T) {
	r, mr := setupMiniredis(t)
	if err := mr.Set(repo.GroupMembersCacheKey("g1"), `["pk1","pk2","pk3"]`); err != nil {
		t.Fatalf("miniredis Set: %v", err)
	}

	repoMock := &fakeRepo{}
	s := newService(repoMock, r)

	got, err := s.GetActiveMembers(newTestCtx(), "g1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "pk1" {
		t.Errorf("cache hit returned wrong members: %v", got)
	}
	if repoMock.callN != 0 {
		t.Errorf("cache hit should skip DB, got %d repo calls", repoMock.callN)
	}
}

func TestGetActiveMembers_CacheMiss_DBHit_BackfillRedis(t *testing.T) {
	r, mr := setupMiniredis(t)
	repoMock := &fakeRepo{members: []string{"pkA", "pkB"}}
	s := newService(repoMock, r)

	got, err := s.GetActiveMembers(newTestCtx(), "g2")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("expected 2 members, got %d", len(got))
	}
	if repoMock.callN != 1 {
		t.Errorf("expected 1 DB call on miss, got %d", repoMock.callN)
	}
	cached, err := mr.Get(repo.GroupMembersCacheKey("g2"))
	if err != nil {
		t.Fatalf("cache not backfilled: %v", err)
	}
	var back []string
	if jerr := json.Unmarshal([]byte(cached), &back); jerr != nil {
		t.Fatalf("backfilled cache not valid JSON: %v", jerr)
	}
	if len(back) != 2 {
		t.Errorf("backfilled cache length mismatch: %v", back)
	}
	if ttl := mr.TTL(repo.GroupMembersCacheKey("g2")); ttl == 0 {
		t.Error("expected non-zero TTL, got 0")
	}
}

func TestGetActiveMembers_RedisGetError_FallsBackToDB(t *testing.T) {
	r, mr := setupMiniredis(t)
	mr.Close() // close Redis to simulate a failure: all later commands return ERR

	repoMock := &fakeRepo{members: []string{"pkX"}}
	s := newService(repoMock, r)

	got, err := s.GetActiveMembers(newTestCtx(), "g-redis-down")
	if err != nil {
		t.Fatalf("redis error should fall back to DB, got err: %v", err)
	}
	if len(got) != 1 || got[0] != "pkX" {
		t.Errorf("fallback DB result wrong: %v", got)
	}
	if repoMock.callN != 1 {
		t.Errorf("expected 1 DB call on Redis error, got %d", repoMock.callN)
	}
}

func TestGetActiveMembers_CacheCorrupt_FallsBackToDB(t *testing.T) {
	r, mr := setupMiniredis(t)
	if err := mr.Set(repo.GroupMembersCacheKey("g-corrupt"), "not a json array"); err != nil {
		t.Fatalf("miniredis Set: %v", err)
	}

	repoMock := &fakeRepo{members: []string{"pkOK"}}
	s := newService(repoMock, r)

	got, err := s.GetActiveMembers(newTestCtx(), "g-corrupt")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "pkOK" {
		t.Errorf("expected DB fallback result, got %v", got)
	}
	if repoMock.callN != 1 {
		t.Errorf("expected 1 DB call on unmarshal fail, got %d", repoMock.callN)
	}
	// The backfill overwrites the bad cache
	cached, _ := mr.Get(repo.GroupMembersCacheKey("g-corrupt"))
	if cached == "not a json array" {
		t.Error("corrupt cache should be overwritten after DB fallback")
	}
}

func TestGetActiveMembers_DBReturnsEmpty_CachesEmptyArray_PreventPenetration(t *testing.T) {
	r, mr := setupMiniredis(t)
	repoMock := &fakeRepo{members: []string{}} // the DB returns empty (such as a disbanded group)
	s := newService(repoMock, r)

	got, err := s.GetActiveMembers(newTestCtx(), "g-empty")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Error("must return non-nil even when empty")
	}
	if len(got) != 0 {
		t.Errorf("expected empty, got %v", got)
	}
	cached, err := mr.Get(repo.GroupMembersCacheKey("g-empty"))
	if err != nil {
		t.Fatal("empty members should still be cached")
	}
	if cached != "[]" {
		t.Errorf("expected []  cached, got %q", cached)
	}

	// The second query should go through the cache (without calling the DB)
	repoMock.callN = 0
	_, _ = s.GetActiveMembers(newTestCtx(), "g-empty")
	if repoMock.callN != 0 {
		t.Errorf("second call should hit cache, got %d DB calls", repoMock.callN)
	}
}

func TestGetActiveMembers_NullInCache_NormalizesToEmpty(t *testing.T) {
	// Safeguard: when "null" is written directly from outside, an empty array must be returned instead of nil.
	r, mr := setupMiniredis(t)
	if err := mr.Set(repo.GroupMembersCacheKey("g-null"), "null"); err != nil {
		t.Fatalf("miniredis Set: %v", err)
	}

	s := newService(&fakeRepo{}, r)
	got, err := s.GetActiveMembers(newTestCtx(), "g-null")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Error("must return non-nil even when cache stores null")
	}
	if len(got) != 0 {
		t.Errorf("expected empty, got %v", got)
	}
}

func TestGetActiveMembers_EmptyGroupID_ReturnsEmptyNoQuery(t *testing.T) {
	r, _ := setupMiniredis(t)
	repoMock := &fakeRepo{}
	s := newService(repoMock, r)

	got, err := s.GetActiveMembers(newTestCtx(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("empty groupID should short-circuit to empty, got %v", got)
	}
	if repoMock.callN != 0 {
		t.Errorf("empty groupID should not query DB, got %d calls", repoMock.callN)
	}
}

func TestGetActiveMembers_DBError_Propagated(t *testing.T) {
	r, _ := setupMiniredis(t)
	dbErr := errors.New("simulated DB error")
	repoMock := &fakeRepo{err: dbErr}
	s := newService(repoMock, r)

	_, err := s.GetActiveMembers(newTestCtx(), "g-db-fail")
	if !errors.Is(err, dbErr) {
		t.Errorf("expected DB error to propagate, got %v", err)
	}
}

// The test of InvalidateMembersCache is inside the repo package (white-box, can access the redis field)
// see internal/repo/group_member_cache_test.go

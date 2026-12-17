// group_members_internal.go is the service layer of the internal API "get the active group member list".
//
// Design: cache-aside
//   - Read: Redis Get -> on miss go to the DB -> backfill Redis (TTL 60s)
//   - Invalidation: **after the write path transaction succeeds, explicitly call `groupMemberRepo.InvalidateMembersCache(groupID)`**
//   - self-managed transactions (Update / MarkAsLeft / Delete): called inside the repo
//   - external transactions (CreateWithTx / BatchCreateWithTx / UpdateLeftStatusBatch):
//     the calling service layer calls it right after WithTransaction returns nil
//   - DeleteByPubkeysWithTx currently has no service caller (kept for later); when it is enabled in the future
//     InvalidateMembersCache must be added at the call site
//
// Trade-offs:
//   - invalidation has a window of ~microseconds after the transaction commit and before the Redis Del, in which a concurrent read may write back the old value;
//     the 60s TTL is the upper bound of this window.
//   - alias-only writes (UpdateNicknameWithTx) do not affect the set of active pubkeys and do not invalidate.
package service

import (
	"encoding/json"
	"time"

	"github.com/go-redis/redis"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
)

// GroupMembersCacheTTL is the Redis cache TTL.
// Reasons for choosing 60s:
//   - member changes are not a hot path; a short TTL bounds the dirty-read window in the "missed invalidation" scenario
//   - the push scenario can tolerate a member change awareness delay of up to 60s
//   - it can be relaxed to 5min after the AfterCommit mode goes live
const GroupMembersCacheTTL = 60 * time.Second

// groupMemberRepoReader declares only the methods the service depends on, to make unit test mocking easy.
//
// Actually implemented by *repo.GroupMemberRepo (compile-time duck-typing, no explicit declaration needed upstream).
type groupMemberRepoReader interface {
	GetActiveMemberPubkeys(ctx *apicontext.ApiContext, groupID string) ([]string, error)
}

// GroupMembersInternalService is the internal API: get the active group member list.
type GroupMembersInternalService struct {
	memberRepo groupMemberRepoReader
	redis      *infra.Redis
}

func NewGroupMembersInternalService(memberRepo *repo.GroupMemberRepo, redis *infra.Redis) *GroupMembersInternalService {
	return &GroupMembersInternalService{
		memberRepo: memberRepo,
		redis:      redis,
	}
}

// GetActiveMembers returns the pubkey list of all active members under groupID (cache-aside).
//
// Behaviour:
//   - cache hit: return directly (including a hit on an empty array, to avoid cache penetration)
//   - cache miss / deserialization failure / Redis failure: fall back to the DB
//   - empty array from the DB: also written to the cache to prevent penetration
//
// Empty slice vs nil: always returns non-nil (even if empty), convenient for the caller to judge.
func (s *GroupMembersInternalService) GetActiveMembers(ctx *apicontext.ApiContext, groupID string) ([]string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// Defensive validation: the service layer is a reusable unit and does not rely on controller validation.
	// An empty groupID would pollute Redis (the empty key "group:members:") + cause a full-table left_at IS NULL scan of the DB.
	if groupID == "" {
		return []string{}, nil
	}

	cacheKey := repo.GroupMembersCacheKey(groupID)

	// 1. Query Redis
	cached, err := s.redis.Client.Get(cacheKey).Bytes()
	switch err {
	case nil:
		var members []string
		if uerr := json.Unmarshal(cached, &members); uerr == nil {
			logger.Debugf("%s GroupMembersInternal - cache hit GroupID=%s Count=%d",
				constants.LogPrefixService, groupID, len(members))
			// The backfill path guarantees that [] (not null) is written, so Unmarshal of "[]" never returns nil.
			// This is a safeguard against "null" written directly from outside (such as an operator editing Redis by hand).
			if members == nil {
				members = []string{}
			}
			return members, nil
		} else {
			// Deserialization failed: degrade to the DB (already logged)
			logger.Warnf("%s GroupMembersInternal - cache unmarshal failed GroupID=%s err=%v",
				constants.LogPrefixService, groupID, uerr)
		}
	case redis.Nil:
		// A real miss, go to the DB
	default:
		// Redis failure, degrade to the DB
		logger.Debugf("%s GroupMembersInternal - cache read failed GroupID=%s err=%s",
			constants.LogPrefixService, groupID, log.SafeErr(err))
		memberCacheLimiter.Warnf("%s GroupMembersInternal - cache read failed, reading from the database: %s",
			constants.LogPrefixService, log.SafeErr(err))
	}

	// 2. Query the DB
	members, err := s.memberRepo.GetActiveMemberPubkeys(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if members == nil {
		members = []string{}
	}

	// 3. Backfill Redis (written even for an empty array, to prevent penetration)
	if data, jerr := json.Marshal(members); jerr == nil {
		if serr := s.redis.Client.Set(cacheKey, data, GroupMembersCacheTTL).Err(); serr != nil {
			// A cache write failure does not affect the business
			logger.Debugf("%s GroupMembersInternal - cache write failed GroupID=%s err=%s",
				constants.LogPrefixService, groupID, log.SafeErr(serr))
			memberCacheLimiter.Warnf("%s GroupMembersInternal - cache write failed: %s",
				constants.LogPrefixService, log.SafeErr(serr))
		}
	} else {
		// Marshal failure of []string is extremely rare (OOM, etc.), a log consistency safeguard
		logger.Warnf("%s GroupMembersInternal - cache marshal failed GroupID=%s err=%v",
			constants.LogPrefixService, groupID, jerr)
	}

	return members, nil
}

// memberCacheLimiter: while Redis is down every active-member lookup would log the same WARN; at most one per minute
// (the per-group lines are DEBUG)
var memberCacheLimiter = log.NewLimiter(time.Minute)

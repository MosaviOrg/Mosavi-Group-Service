package service

// Join protection
//
// Problem: POST /v1/groups/{id}/member/join/genkey required no invitation, only that the group is a no-review group and
// that the reported version is current; the invitation signature is checked only by member/join. Knowing nothing but a
// group ID, a caller could report genkeyVer=0, read the current version from the 6407 error ("genkeyVer: expected N"),
// report again and join the group, and repeat this for many no-review groups.
//
// Countermeasures:
//  1. Join ticket: when member/join verifies the invitation signature of a no-review group and returns state="pending",
//     a ticket for (groupID, applicant pubkey) is stored in Redis (30 minutes). member/join/genkey accepts only new
//     members holding a ticket, and checks it before the group state and the version numbers (without a ticket the
//     caller learns neither the version nor whether the group exists). The Mosavi clients call member/join/genkey
//     right after member/join returns pending, so no client change is needed.
//  2. Rate limit: the number of distinct groups one pubkey (optionally: one source IP) may join per hour.
//     Retrying the same group does not count again, and several people scanning the code of the same group at the same
//     place are not affected.
//
// The rate checks run after all other checks of a request (invitation, membership, permissions, group state), so a
// request rejected by those checks consumes no quota, also not the quota of someone else (the sharer of an invitation,
// an invitee). An entry that a check has counted is never taken back, not even when the request fails later (for example
// its transaction does not commit): taking it back would also remove the entry for a concurrent request of the same
// subject and group that saw it as already counted, and repeated per group that would disable the limit.

import (
	"fmt"
	"time"

	"github.com/go-redis/redis"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// JoinGuard is the join ticket and the join rate limit
type JoinGuard struct {
	rds   *infra.Redis
	basic model.Basic
	now   func() time.Time
}

// NewJoinGuard builds a JoinGuard
func NewJoinGuard(config model.Env, rds *infra.Redis) *JoinGuard {
	return &JoinGuard{rds: rds, basic: config.Basic, now: time.Now}
}

func joinTicketKey(groupID, pubkey string) string {
	return constants.RedisJoinTicketPrefix + groupID + ":" + pubkey
}

// ticketEnforced reports whether a join ticket is required
func (g *JoinGuard) ticketEnforced() bool {
	return g == nil || !g.basic.JoinGenkeyTicketDisabled
}

// IssueTicket issues a join ticket when member/join returns pending.
// With the check enabled a failed write returns an error (the next genkey step would fail anyway, so the user should
// retry this step); with the check disabled it is only logged.
func (g *JoinGuard) IssueTicket(apiCtx *apicontext.ApiContext, groupID, pubkey string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if g == nil || g.rds == nil {
		if g.ticketEnforced() {
			logger.Debugf("%s JoinGuard.IssueTicket - join guard not configured", constants.LogPrefixService)
			return xerror.WithCause(xerror.CacheError, fmt.Errorf("JoinGuard.IssueTicket - join guard not configured"))
		}
		return nil
	}
	ttl := time.Duration(constants.JoinTicketTTLSeconds) * time.Second
	if err := g.rds.Client.Set(joinTicketKey(groupID, pubkey), "1", ttl).Err(); err != nil {
		if g.ticketEnforced() {
			// the request fails with CacheError; the controller logs it once with this cause
			return xerror.WithCause(xerror.CacheError, fmt.Errorf("JoinGuard.IssueTicket - failed to store join ticket: %w", err))
		}
		logger.Warnf("%s JoinGuard.IssueTicket - failed to store join ticket (ticket not enforced, continuing): %s", constants.LogPrefixService, log.SafeErr(err))
	}
	return nil
}

// CheckTicket reports whether a new member of member/join/genkey holds a valid join ticket.
// With the check disabled it always returns nil; with the check enabled a missing ticket returns JoinRequestExpired (6610)
// and a Redis error returns CacheError (not allowed).
func (g *JoinGuard) CheckTicket(apiCtx *apicontext.ApiContext, groupID, pubkey string) error {
	if !g.ticketEnforced() {
		return nil
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if g == nil || g.rds == nil {
		logger.Debugf("%s JoinGuard.CheckTicket - join guard not configured", constants.LogPrefixService)
		return xerror.WithCause(xerror.CacheError, fmt.Errorf("JoinGuard.CheckTicket - join guard not configured"))
	}
	n, err := g.rds.Client.Exists(joinTicketKey(groupID, pubkey)).Result()
	if err != nil {
		logger.Debugf("%s JoinGuard.CheckTicket - failed to read join ticket: %v", constants.LogPrefixService, log.SafeErr(err))
		return xerror.WithCause(xerror.CacheError, fmt.Errorf("JoinGuard.CheckTicket - failed to read join ticket: %w", err))
	}
	if n == 0 {
		return xerror.JoinRequestExpired
	}
	return nil
}

// ConsumeTicket deletes the ticket after a successful join (single use). A failure is only logged (the ticket expires with its TTL).
func (g *JoinGuard) ConsumeTicket(apiCtx *apicontext.ApiContext, groupID, pubkey string) {
	if g == nil || g.rds == nil {
		return
	}
	if err := g.rds.Client.Del(joinTicketKey(groupID, pubkey)).Err(); err != nil {
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
		logger.Warnf("%s JoinGuard.ConsumeTicket - failed to delete join ticket: %v", constants.LogPrefixService, log.SafeErr(err))
	}
}

// CheckRate is called when a non-member is about to join groupID, after all other checks of the request: when one pubkey
// / source IP has joined more distinct groups within the hour than allowed, it returns JoinRateLimitExceeded (6633).
// Retrying the same group does not count again. On a Redis error the request is allowed and logged (the main protection
// is the join ticket). A counted entry stays counted even when the request fails afterwards.
func (g *JoinGuard) CheckRate(apiCtx *apicontext.ApiContext, groupID, pubkey, clientIP string) error {
	if g == nil || g.rds == nil || g.basic.JoinRateLimitDisabled {
		return nil
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	bucket := g.bucket()

	// the subject logged for both counters is the pubkey: the client IP is never logged
	var checks []distinctCheck
	if pubkey != "" {
		checks = append(checks, distinctCheck{constants.RedisJoinRatePubkeyPrefix + pubkey + ":" + bucket, []string{groupID}, g.basic.GetJoinRatePerPubkeyHourly(), "pubkey", pubkey})
	}
	if clientIP != "" {
		checks = append(checks, distinctCheck{constants.RedisJoinRateIPPrefix + clientIP + ":" + bucket, []string{groupID}, g.basic.JoinRateLimitPerIPHourly, "ip", pubkey})
	}
	rejected, err := g.allowDistinct(checks)
	if err != nil {
		rateCounterLimiter.Warnf("%s JoinGuard.CheckRate - rate counter unavailable, allowing: %s", constants.LogPrefixService, log.SafeErr(err))
		return nil
	}
	if rejected != nil {
		logger.Debugf("%s JoinGuard.CheckRate - join rate limit exceeded, Kind: %s, Pubkey: %s, Limit: %d",
			constants.LogPrefixService, rejected.kind, logmask.Pubkey(rejected.subject), rejected.limit)
		return xerror.JoinRateLimitExceeded
	}
	return nil
}

// distinctCheck is one counter of a rate check: the set key, the members the request adds, the limit of distinct
// members, and for the log the kind of counter and the pubkey it belongs to
type distinctCheck struct {
	key     string
	members []string
	limit   int
	kind    string
	subject string
}

// distinctLimitScript checks and updates several distinct-member counters in one atomic step.
// KEYS are the sets; ARGV[1] is the TTL in seconds, followed for every key by its limit, the number n of members and the
// n members. When the members not yet in a set would take that set above its limit, nothing is added to any set and the
// 1-based index of that key is returned. Otherwise every member is added (a member already in a set does not count
// again), the TTL is refreshed and 0 is returned. Nothing is ever removed, so concurrent requests cannot undo each
// other's counts, and a rejected request counts nowhere.
var distinctLimitScript = redis.NewScript(`
local ttl = tonumber(ARGV[1])
local pos = 2
local plan = {}
for i = 1, #KEYS do
  local limit = tonumber(ARGV[pos])
  local n = tonumber(ARGV[pos + 1])
  local members = {}
  local seen = {}
  local new = 0
  for j = 1, n do
    local m = ARGV[pos + 1 + j]
    if not seen[m] then
      seen[m] = true
      table.insert(members, m)
      if redis.call('SISMEMBER', KEYS[i], m) == 0 then
        new = new + 1
      end
    end
  end
  pos = pos + 2 + n
  if new > 0 and redis.call('SCARD', KEYS[i]) + new > limit then
    return i
  end
  plan[i] = members
end
for i = 1, #KEYS do
  redis.call('SADD', KEYS[i], unpack(plan[i]))
  redis.call('EXPIRE', KEYS[i], ttl)
end
return 0
`)

// allowDistinct runs the checks atomically (see distinctLimitScript); checks with a limit <= 0 or no members are skipped.
// It returns the check that was over its limit (nothing was counted then), or nil when everything was counted.
func (g *JoinGuard) allowDistinct(checks []distinctCheck) (*distinctCheck, error) {
	keys := make([]string, 0, len(checks))
	used := make([]int, 0, len(checks))
	args := []interface{}{2 * constants.JoinRateWindowSeconds}
	for i, c := range checks {
		if c.limit <= 0 || len(c.members) == 0 {
			continue
		}
		keys = append(keys, c.key)
		used = append(used, i)
		args = append(args, c.limit, len(c.members))
		for _, m := range c.members {
			args = append(args, m)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	n, err := distinctLimitScript.Run(g.rds.Client, keys, args...).Int64()
	if err != nil {
		return nil, err
	}
	if n <= 0 || int(n) > len(used) {
		return nil, nil
	}
	return &checks[used[n-1]], nil
}

// rateCounterLimiter: while Redis is down every rate-limited request would log the same WARN; at most one per minute
// (shared by the join, invite and create limits; the others at DEBUG)
var rateCounterLimiter = log.NewLimiter(time.Minute)

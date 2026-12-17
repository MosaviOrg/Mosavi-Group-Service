package service

// Invite rate limit
//
// The join ticket (join_guard.go) closes "join through member/join/genkey knowing only the group ID". Two paths remain:
//  1. member/invite (member invitation of a no-review group): any member can add any pubkey to the group directly,
//     without the join ticket and the join rate limit. A member could add other pubkeys of their own, or add themselves
//     back after being removed.
//  2. The no-review branch of member/join: whoever holds a valid invitation signed by a member (7 days) receives the
//     current group key encrypted with CLIENT_KEY without joining. A member can sign invitations for other pubkeys of
//     their own and collect the group keys of many groups this way.
//
// Countermeasure (no API format change, no client change needed): count per inviter. Per hour, a regular member
//   - is involved as inviter (operator of member/invite) in at most 10 distinct groups;
//   - is involved as sharer (signer of the invitation used in the no-review branch of member/join) in at most 10
//     distinct groups, counted separately from the inviter count, so that people joining through a member's shared
//     invitation cannot use up the quota of that member's own member/invite calls;
//   - adds at most 50 people through member/invite (deduplicated by "group:invitee");
// and one pubkey is added through member/invite to at most 10 distinct groups. Above that InviteRateLimitExceeded (6634)
// is returned. The group owner / admins are not limited (they can add members with member/add and approve requests anyway),
// and their invitations do not count for the invitee either.
// Repeated elements do not count again, so a retry after a version conflict is not affected.
// As with the join rate limit, the checks run after all other checks of the request, all counters of one request are
// checked and counted in one atomic step (a rejected request counts nowhere), and a counted entry stays counted even when
// the request fails afterwards.
// On a Redis error the request is allowed (as with the join rate limit; the limit is an additional safeguard).
//
// Path 2 cannot be removed by rate limiting alone: the no-review join protocol itself requires the server to hand out the
// group key encrypted with CLIENT_KEY before the applicant joins. Removing it requires disabling joining without review
// (Basic.NoReviewJoinDisabled / environment variable GROUP_NO_REVIEW_JOIN_DISABLED).

import (
	"strconv"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// CheckInviteRate is called for member/invite before inviter adds invitees (current members already excluded) to groupID,
// after all other checks of the request. It does not limit when privileged (group owner / admin) is true.
func (g *JoinGuard) CheckInviteRate(apiCtx *apicontext.ApiContext, groupID, inviter string, invitees []string, privileged bool) error {
	if privileged || len(invitees) == 0 || g == nil || g.rds == nil || g.basic.InviteRateLimitDisabled {
		return nil
	}
	bucket := g.bucket()
	seen := make(map[string]bool, len(invitees))
	unique := make([]string, 0, len(invitees))
	pairs := make([]string, 0, len(invitees))
	for _, pk := range invitees {
		if seen[pk] {
			continue
		}
		seen[pk] = true
		unique = append(unique, pk)
		pairs = append(pairs, groupID+":"+pk)
	}
	checks := []distinctCheck{
		{constants.RedisInviteRateInviterGroupsPrefix + inviter + ":" + bucket, []string{groupID}, g.basic.GetInviteRateGroupsPerInviterHourly(), "inviter-groups", inviter},
		{constants.RedisInviteRateInviterInviteesPrefix + inviter + ":" + bucket, pairs, g.basic.GetInviteRateInviteesPerInviterHourly(), "inviter-invitees", inviter},
	}
	for _, pk := range unique {
		checks = append(checks, distinctCheck{constants.RedisInviteRateInviteeGroupsPrefix + pk + ":" + bucket, []string{groupID}, g.basic.GetInviteRateGroupsPerInviteeHourly(), "invitee-groups", pk})
	}
	return g.runDistinctChecks(apiCtx, checks)
}

// CheckSharerRate is called in the no-review branch of member/join, after all other checks of the request and before
// the group key encrypted with CLIENT_KEY is handed out, counting per sharer (invitation signer). The sharer count is
// separate from the inviter count of member/invite and uses the same limit (Basic.InviteRateGroupsPerInviterHourly).
// It does not limit when privileged (the sharer is the group owner / an admin) is true.
func (g *JoinGuard) CheckSharerRate(apiCtx *apicontext.ApiContext, groupID, sharer string, privileged bool) error {
	if privileged || sharer == "" || g == nil || g.rds == nil || g.basic.InviteRateLimitDisabled {
		return nil
	}
	return g.runDistinctChecks(apiCtx, []distinctCheck{
		{constants.RedisInviteRateSharerGroupsPrefix + sharer + ":" + g.bucket(), []string{groupID}, g.basic.GetInviteRateGroupsPerInviterHourly(), "sharer-groups", sharer},
	})
}

func (g *JoinGuard) bucket() string {
	return strconv.FormatInt(g.now().Unix()/constants.JoinRateWindowSeconds, 10)
}

// runDistinctChecks checks and counts all counters in one atomic step (see allowDistinct); when one is over its limit,
// nothing is counted and 6634 is returned. On a Redis error the request is allowed.
func (g *JoinGuard) runDistinctChecks(apiCtx *apicontext.ApiContext, checks []distinctCheck) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	rejected, err := g.allowDistinct(checks)
	if err != nil {
		rateCounterLimiter.Warnf("%s JoinGuard.invite - rate counter unavailable, allowing: %s", constants.LogPrefixService, log.SafeErr(err))
		return nil
	}
	if rejected != nil {
		logger.Debugf("%s JoinGuard.invite - invite rate limit exceeded, Kind: %s, Subject: %s, Limit: %d",
			constants.LogPrefixService, rejected.kind, logmask.Pubkey(rejected.subject), rejected.limit)
		return xerror.InviteRateLimitExceeded
	}
	return nil
}

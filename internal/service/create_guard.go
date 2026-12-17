package service

// Group creation limits
//
// POST /v1/groups/create adds every listed pubkey to the new group at once, without their consent, and pushes to each.
// Repeated creates could push a chosen pubkey towards UserMaxGroupCount (5000), after which it can no longer join or be
// added to any group. The limits are per creator, so that creating groups never uses up anything that belongs to the
// people listed (their member/invite quota stays untouched, and the group owner / admins can still add them):
//   - per creator: at most Basic.CreateRateGroupsPerCreatorHourly groups per hour (6635), counted like the other rate
//     limits (one atomic Redis script, after every other check of the request, never taken back);
//   - per creator: at most Basic.MaxOwnedGroupsPerPubkey active groups owned (6616), checked in the create transaction
//     before anything is written, under a per-owner lock (concurrent creates cannot exceed it);
//   - per request: at most Basic.CreateMaxInitialMembers members listed (6625).
// Known limit: keys are free, so one person with many creator keys can still add one pubkey to many groups; the
// per-creator limits slow that down but do not stop it. Only a consent step (pending invitations) would close it,
// which the protocol does not have.

import (
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// checkOwnedGroupCapWithTx refuses a create (6616) when the creator already owns Basic.MaxOwnedGroupsPerPubkey active
// groups. It takes the creator's owner lock first (held until tx ends), so concurrent creates and owner transfer
// acceptances for the same pubkey are counted one after the other. Call it before anything else in the transaction.
func (s *GroupService) checkOwnedGroupCapWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, creator string) error {
	limit := s.config.Basic.GetMaxOwnedGroupsPerPubkey()
	if limit <= 0 {
		return nil
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if err := s.groupRepo.LockOwnerWithTx(apiCtx, tx, creator); err != nil {
		return err
	}
	ownedCount, err := s.groupRepo.CountGroupsByOwnerWithTx(apiCtx, tx, creator)
	if err != nil {
		logger.Debugf("%s CreateGroup - failed to count owned groups: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}
	if ownedCount >= int64(limit) {
		logger.Debugf("%s CreateGroup - creator has reached the owned group limit, Count: %d, Limit: %d",
			constants.LogPrefixService, ownedCount, limit)
		return xerror.UserOwnedGroupLimitExceeded
	}
	return nil
}

// CheckCreateRate is called for create after all other checks of the request: the creator may create at most
// Basic.CreateRateGroupsPerCreatorHourly distinct groups per hour, above it 6635 is returned and nothing is counted.
// A retry of the same group does not count again. On a Redis error the request is allowed.
func (g *JoinGuard) CheckCreateRate(apiCtx *apicontext.ApiContext, groupID, creator string) error {
	if g == nil || g.rds == nil || g.basic.CreateRateLimitDisabled || creator == "" {
		return nil
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	rejected, err := g.allowDistinct([]distinctCheck{
		{constants.RedisCreateRateCreatorGroupsPrefix + creator + ":" + g.bucket(), []string{groupID}, g.basic.GetCreateRateGroupsPerCreatorHourly(), "creator-groups", creator},
	})
	if err != nil {
		rateCounterLimiter.Warnf("%s JoinGuard.CheckCreateRate - rate counter unavailable, allowing: %s", constants.LogPrefixService, log.SafeErr(err))
		return nil
	}
	if rejected != nil {
		logger.Debugf("%s JoinGuard.CheckCreateRate - group create rate limit exceeded, Creator: %s, Limit: %d",
			constants.LogPrefixService, logmask.Pubkey(rejected.subject), rejected.limit)
		return xerror.GroupCreateRateLimitExceeded
	}
	return nil
}

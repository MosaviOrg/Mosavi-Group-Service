package repo

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/view"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

type GroupMemberRepo struct {
	db            *infra.Client
	changeLogRepo *GroupChangeLogRepo
	groupKeyRepo  *GroupKeyRepo
	groupRepo     *GroupRepo
	redis         *infra.Redis
}

func NewGroupMemberRepo(db *infra.Client, changeLogRepo *GroupChangeLogRepo, groupKeyRepo *GroupKeyRepo, groupRepo *GroupRepo, redis *infra.Redis) *GroupMemberRepo {
	return &GroupMemberRepo{
		db:            db,
		changeLogRepo: changeLogRepo,
		groupKeyRepo:  groupKeyRepo,
		groupRepo:     groupRepo,
		redis:         redis,
	}
}

// GroupMembersCacheKeyPrefix is the Redis key prefix, aligned with GetActiveMembers of the service layer.
// Full form of a single key: group:members:<group_id>
const GroupMembersCacheKeyPrefix = "group:members:"

// GroupMembersCacheKey builds the Redis key of a groupID (public, for reuse by the service / tests).
func GroupMembersCacheKey(groupID string) string {
	return GroupMembersCacheKeyPrefix + groupID
}

// InvalidateMembersCache deletes (Del) the member list cache of the given groupID (public, for callers of external transactions).
//
// Calling convention: call it **after** the write transaction has committed.
// A failure is only logged and does not affect the business (the 60s TTL of the service layer heals it).
//
// Usage:
//   - internal self-managed transaction methods (Update/MarkAsLeft/Delete): called automatically inside the repo
//   - external transaction methods (CreateWithTx/BatchCreateWithTx/UpdateLeftStatusBatch):
//     the calling service must call it explicitly after tx.Commit()
//
// Note: DeleteByPubkeysWithTx currently has no service caller (kept for later); if it is enabled in the future
// it needs to be added to the list.
func (r *GroupMemberRepo) InvalidateMembersCache(groupID string) {
	if r.redis == nil || groupID == "" {
		return
	}
	key := GroupMembersCacheKey(groupID)
	if err := r.redis.Client.Del(key).Err(); err != nil {
		log.Warnf("%s GroupMemberRepo: invalidate cache failed key=%s err=%v", constants.LogPrefixRepo, key, log.SafeErr(err))
	}
}

// GetActiveMemberPubkeys gets the pubkey list of all active members of a group (no transaction needed).
//
// Active is defined as left_at IS NULL. Used by the internal GET /internal/v1/groups/:group_id/members
// API; the callers are service-to-service consumers such as a push server.
//
// Returns a plain string slice (without the full GroupMember model), convenient for serialization + caching.
// After a group is disbanded it has no active members and an empty slice is returned (not an error).
func (r *GroupMemberRepo) GetActiveMemberPubkeys(ctx *apicontext.ApiContext, groupID string) ([]string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetActiveMemberPubkeys - query active member pubkeys, GroupID: %s", constants.LogPrefixRepo, groupID)

	var pubkeys []string
	if err := r.db.DB.Model(&modelGorm.GroupMember{}).
		Where("group_id = ? AND left_at IS NULL", groupID).
		Distinct().
		Pluck("member_pubkey", &pubkeys).Error; err != nil {
		logger.Debugf("%s GetActiveMemberPubkeys - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetActiveMemberPubkeys - query succeeded, Count: %d", constants.LogPrefixRepo, len(pubkeys))
	return pubkeys, nil
}

// GetByGroupID gets all members by group ID
func (r *GroupMemberRepo) GetByGroupID(ctx *apicontext.ApiContext, groupID string) ([]*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMemberRepo.GetByGroupID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var members []*modelGorm.GroupMember
	if err := r.db.DB.Where("group_id = ? AND left_ver IS NULL", groupID).Find(&members).Error; err != nil {
		logger.Debugf("%s GroupMemberRepo.GetByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupMemberRepo.GetByGroupID - query succeeded, Count: %d", constants.LogPrefixRepo, len(members))
	return members, nil
}

// GetByGroupIDAndMemberPubkey gets a member by group ID and member public key
func (r *GroupMemberRepo) GetByGroupIDAndMemberPubkey(ctx *apicontext.ApiContext, groupID, memberPubkey string) (*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMemberRepo.GetByGroupIDAndMemberPubkey - query, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var member modelGorm.GroupMember
	if err := r.db.DB.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).First(&member).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupMemberRepo.GetByGroupIDAndMemberPubkey - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupMemberRepo.GetByGroupIDAndMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &member, nil
}

// Update updates a group member (with transaction).
// It only changes field values (nickname, etc.); the active status goes through MarkAsLeft. This method invalidates the cache after the transaction to be compatible with
// callers that may use it to update left_at (to be conservative).
func (r *GroupMemberRepo) Update(ctx *apicontext.ApiContext, member *modelGorm.GroupMember) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMemberRepo.Update - start, ID: %d", constants.LogPrefixRepo, member.ID)

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(member).Error; err != nil {
			logger.Debugf("%s GroupMemberRepo.Update - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	r.InvalidateMembersCache(member.GroupID)
	logger.Debugf("%s GroupMemberRepo.Update - succeeded", constants.LogPrefixRepo)
	return nil
}

// MarkAsLeft marks a member as left (with transaction)
func (r *GroupMemberRepo) MarkAsLeft(ctx *apicontext.ApiContext, groupID, memberPubkey string, leftVer int64, leftAt int64) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMemberRepo.MarkAsLeft - start, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&modelGorm.GroupMember{}).
			Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
			Updates(map[string]interface{}{
				"left_ver": leftVer,
				"left_at":  leftAt,
			}).Error; err != nil {
			logger.Debugf("%s GroupMemberRepo.MarkAsLeft - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	r.InvalidateMembersCache(groupID)
	logger.Debugf("%s GroupMemberRepo.MarkAsLeft - succeeded", constants.LogPrefixRepo)
	return nil
}

// Delete deletes a group member (with transaction)
func (r *GroupMemberRepo) Delete(ctx *apicontext.ApiContext, groupID, memberPubkey string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMemberRepo.Delete - start, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).Delete(&modelGorm.GroupMember{}).Error; err != nil {
			logger.Debugf("%s GroupMemberRepo.Delete - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	r.InvalidateMembersCache(groupID)
	logger.Debugf("%s GroupMemberRepo.Delete - succeeded", constants.LogPrefixRepo)
	return nil
}

// CreateWithTx creates a group member using an external transaction
func (r *GroupMemberRepo) CreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, member *modelGorm.GroupMember) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateWithTx - create group member, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, member.GroupID, logmask.Pubkey(member.MemberPubkey))

	if err := tx.Create(member).Error; err != nil {
		logger.Debugf("%s CreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// BatchCreateWithTx creates group members in batch using an external transaction
func (r *GroupMemberRepo) BatchCreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, members []*modelGorm.GroupMember) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchCreateWithTx - batch create group members, Count: %d", constants.LogPrefixRepo, len(members))

	if len(members) == 0 {
		logger.Debugf("%s BatchCreateWithTx - no members to create", constants.LogPrefixRepo)
		return nil
	}

	if err := tx.Create(members).Error; err != nil {
		logger.Debugf("%s BatchCreateWithTx - batch create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s BatchCreateWithTx - batch create succeeded", constants.LogPrefixRepo)
	return nil
}

// DeleteByPubkeysWithTx deletes the specified members in batch using an external transaction.
//
// **Currently has no service caller** (kept for later). When this method is enabled in the future, the caller must, after
// tx.Commit() succeeds, explicitly call InvalidateMembersCache(groupID), otherwise the cache and the DB
// will be inconsistent within the 60s TTL window.
func (r *GroupMemberRepo) DeleteByPubkeysWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkeys []string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s DeleteByPubkeysWithTx - batch delete group members, GroupID: %s, Count: %d", constants.LogPrefixRepo, groupID, len(memberPubkeys))

	if len(memberPubkeys) == 0 {
		logger.Debugf("%s DeleteByPubkeysWithTx - no members to delete", constants.LogPrefixRepo)
		return nil
	}

	if err := tx.Where("group_id = ? AND member_pubkey IN ?", groupID, memberPubkeys).Delete(&modelGorm.GroupMember{}).Error; err != nil {
		logger.Debugf("%s DeleteByPubkeysWithTx - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s DeleteByPubkeysWithTx - delete succeeded", constants.LogPrefixRepo)
	return nil
}

// GetActiveMembersMap queries the current active members and returns a map (for fast lookup)
// Active members are defined as left_at IS NULL
func (r *GroupMemberRepo) GetActiveMembersMap(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) (map[string]bool, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetActiveMembersMap - query active members, GroupID: %s", constants.LogPrefixRepo, groupID)

	var members []*modelGorm.GroupMember
	if err := tx.Where("group_id = ? AND left_at IS NULL", groupID).Find(&members).Error; err != nil {
		logger.Debugf("%s GetActiveMembersMap - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Convert to a map for fast lookup
	memberMap := make(map[string]bool, len(members))
	for _, member := range members {
		memberMap[member.MemberPubkey] = true
	}

	logger.Debugf("%s GetActiveMembersMap - query succeeded, active members: %d", constants.LogPrefixRepo, len(memberMap))
	return memberMap, nil
}

// GetActiveMemberByPubkey queries the specified active member
// Active members are defined as left_at IS NULL
func (r *GroupMemberRepo) GetActiveMemberByPubkey(ctx *apicontext.ApiContext, groupID string, memberPubkey string) (*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetActiveMemberByPubkey - query active members, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var member modelGorm.GroupMember
	err := r.db.DB.Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, memberPubkey).First(&member).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GetActiveMemberByPubkey - active member not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GetActiveMemberByPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetActiveMemberByPubkey - query succeeded", constants.LogPrefixRepo)
	return &member, nil
}

// GetActiveMemberByPubkeyWithTx queries the specified active member using an external transaction
// Active members are defined as left_at IS NULL
func (r *GroupMemberRepo) GetActiveMemberByPubkeyWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkey string) (*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetActiveMemberByPubkeyWithTx - query active members, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var member modelGorm.GroupMember
	err := tx.Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, memberPubkey).First(&member).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GetActiveMemberByPubkeyWithTx - active member not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GetActiveMemberByPubkeyWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetActiveMemberByPubkeyWithTx - query succeeded", constants.LogPrefixRepo)
	return &member, nil
}

// GetActiveMembersWithTx queries the current active member list using an external transaction (with ID and complete information)
// Active members are defined as left_at IS NULL
func (r *GroupMemberRepo) GetActiveMembersWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) ([]*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetActiveMembersWithTx - query active members, GroupID: %s", constants.LogPrefixRepo, groupID)

	var members []*modelGorm.GroupMember
	if err := tx.Where("group_id = ? AND left_at IS NULL", groupID).Order("id ASC").Find(&members).Error; err != nil {
		logger.Debugf("%s GetActiveMembersWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetActiveMembersWithTx - query succeeded, active members: %d", constants.LogPrefixRepo, len(members))
	return members, nil
}

// GetMaxJoinVerByMemberPubkey gets the maximum join_ver of a member (used to calculate the next version number)
func (r *GroupMemberRepo) GetMaxJoinVerByMemberPubkey(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetMaxJoinVerByMemberPubkey - query max join_ver, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var maxVer *int64
	if err := tx.Model(&modelGorm.GroupMember{}).
		Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
		Select("MAX(join_ver) as max_ver").
		Pluck("max_ver", &maxVer).Error; err != nil {
		logger.Debugf("%s GetMaxJoinVerByMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	if maxVer == nil {
		logger.Debugf("%s GetMaxJoinVerByMemberPubkey - history not found, returning 0", constants.LogPrefixRepo)
		return 0, nil
	}

	logger.Debugf("%s GetMaxJoinVerByMemberPubkey - query succeeded, MaxJoinVer: %d", constants.LogPrefixRepo, *maxVer)
	return *maxVer, nil
}

// GetMaxLeftVerByMemberPubkey gets the maximum left_ver of a member (used to calculate the next version number)
func (r *GroupMemberRepo) GetMaxLeftVerByMemberPubkey(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetMaxLeftVerByMemberPubkey - query max left_ver, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var maxVer *int64
	if err := tx.Model(&modelGorm.GroupMember{}).
		Where("group_id = ? AND member_pubkey = ? AND left_ver IS NOT NULL", groupID, memberPubkey).
		Select("MAX(left_ver) as max_ver").
		Pluck("max_ver", &maxVer).Error; err != nil {
		logger.Debugf("%s GetMaxLeftVerByMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	if maxVer == nil {
		logger.Debugf("%s GetMaxLeftVerByMemberPubkey - history not found, returning 0", constants.LogPrefixRepo)
		return 0, nil
	}

	logger.Debugf("%s GetMaxLeftVerByMemberPubkey - query succeeded, MaxLeftVer: %d", constants.LogPrefixRepo, *maxVer)
	return *maxVer, nil
}

// BatchGetMaxLeftVerByMemberPubkeys gets the maximum left_ver of several members in batch (performance optimized version)
// Returns map[memberPubkey]maxLeftVer; a member without history is not in the map
func (r *GroupMemberRepo) BatchGetMaxLeftVerByMemberPubkeys(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkeys []string) (map[string]int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchGetMaxLeftVerByMemberPubkeys - batch query max left_ver, GroupID: %s, Count: %d", constants.LogPrefixRepo, groupID, len(memberPubkeys))

	if len(memberPubkeys) == 0 {
		logger.Debugf("%s BatchGetMaxLeftVerByMemberPubkeys - no members to query", constants.LogPrefixRepo)
		return make(map[string]int64), nil
	}

	// Use GROUP BY to query the maximum left_ver of all members at once
	type MaxVerResult struct {
		MemberPubkey string `gorm:"column:member_pubkey"`
		MaxLeftVer   int64  `gorm:"column:max_left_ver"`
	}

	var results []MaxVerResult
	if err := tx.Model(&modelGorm.GroupMember{}).
		Select("member_pubkey, MAX(left_ver) as max_left_ver").
		Where("group_id = ? AND member_pubkey IN ? AND left_ver IS NOT NULL", groupID, memberPubkeys).
		Group("member_pubkey").
		Find(&results).Error; err != nil {
		logger.Debugf("%s BatchGetMaxLeftVerByMemberPubkeys - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Convert to a map
	maxVerMap := make(map[string]int64, len(results))
	for _, result := range results {
		maxVerMap[result.MemberPubkey] = result.MaxLeftVer
	}

	logger.Debugf("%s BatchGetMaxLeftVerByMemberPubkeys - query succeeded, found history of %d members", constants.LogPrefixRepo, len(maxVerMap))
	return maxVerMap, nil
}

// UpdateLeftStatusBatch updates the leave status of members in batch (left_ver uses the value of groups.member_ver)
// Returns the list of updated member records (with complete field information such as ID, MemberPubkey, etc.)
// leftInfo parameter: snapshot of the group metadata at the time of leaving (passed when a group is disbanded, nil in other scenarios)
func (r *GroupMemberRepo) UpdateLeftStatusBatch(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkeys []string, leftVer int64, leftAt int64, leftInfo datatypes.JSON) ([]*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateLeftStatusBatch - batch update leave status, GroupID: %s, Count: %d, LeftVer: %d",
		constants.LogPrefixRepo, groupID, len(memberPubkeys), leftVer)

	if len(memberPubkeys) == 0 {
		logger.Debugf("%s UpdateLeftStatusBatch - no members to update", constants.LogPrefixRepo)
		return []*modelGorm.GroupMember{}, nil
	}

	// Build the update fields
	updates := map[string]interface{}{
		"left_ver": leftVer, // use the value of groups.member_ver
		"left_at":  leftAt,
	}
	if leftInfo != nil {
		updates["left_info"] = leftInfo
	}

	// Update the leave status of all members in batch (using the same left_ver)
	result := tx.Model(&modelGorm.GroupMember{}).
		Where("group_id = ? AND member_pubkey IN ? AND left_at IS NULL", groupID, memberPubkeys).
		Updates(updates)

	if result.Error != nil {
		logger.Debugf("%s UpdateLeftStatusBatch - update failed: %v", constants.LogPrefixRepo, result.Error)
		return nil, result.Error
	}

	logger.Debugf("%s UpdateLeftStatusBatch - update succeeded, rows affected: %d", constants.LogPrefixRepo, result.RowsAffected)

	// Query the updated member records (return complete information)
	var updatedMembers []*modelGorm.GroupMember
	if err := tx.Where("group_id = ? AND member_pubkey IN ? AND left_ver = ? AND left_at = ?",
		groupID, memberPubkeys, leftVer, leftAt).
		Order("id ASC").
		Find(&updatedMembers).Error; err != nil {
		logger.Debugf("%s UpdateLeftStatusBatch - failed to query the updated members: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s UpdateLeftStatusBatch - found %d updated records", constants.LogPrefixRepo, len(updatedMembers))
	return updatedMembers, nil
}

// GetActiveGroupsByMember gets all groups the user is currently active in
func (r *GroupMemberRepo) GetActiveGroupsByMember(ctx *apicontext.ApiContext, memberPubkey string) ([]*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetActiveGroupsByMember - query active groups of the user, MemberPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey))

	var members []*modelGorm.GroupMember
	if err := r.db.DB.Where("member_pubkey = ? AND left_ver IS NULL", memberPubkey).Find(&members).Error; err != nil {
		logger.Debugf("%s GetActiveGroupsByMember - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetActiveGroupsByMember - query succeeded, Count: %d", constants.LogPrefixRepo, len(members))
	return members, nil
}

// GetUserLeftGroups gets the groups the user has left and not rejoined (returns view records only)
func (r *GroupMemberRepo) GetUserLeftGroups(ctx *apicontext.ApiContext, memberPubkey string) ([]*view.VUserLeftGroups, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetUserLeftGroups - query groups the user has left, MemberPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey))

	var leftGroups []*view.VUserLeftGroups
	if err := r.db.DB.Table(constants.ViewNameUserLeftGroups).
		Where("member_pubkey = ?", memberPubkey).
		Find(&leftGroups).Error; err != nil {
		logger.Debugf("%s GetUserLeftGroups - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetUserLeftGroups - query succeeded, Count: %d", constants.LogPrefixRepo, len(leftGroups))
	return leftGroups, nil
}

// UpdateNicknameWithTx updates a member's nickname using an external transaction.
// Note: it only changes the alias field and does not affect the set of active member pubkeys, so it does **not** need to call
// InvalidateMembersCache (the member list cache is indexed by pubkey and does not contain the alias).
func (r *GroupMemberRepo) UpdateNicknameWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkey string, nickname string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateNicknameWithTx - update nickname, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	result := tx.Model(&modelGorm.GroupMember{}).
		Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, memberPubkey).
		Update("alias", nickname)

	if result.Error != nil {
		logger.Debugf("%s UpdateNicknameWithTx - update failed: %v", constants.LogPrefixRepo, result.Error)
		return result.Error
	}

	if result.RowsAffected == 0 {
		logger.Debugf("%s UpdateNicknameWithTx - active member not found", constants.LogPrefixRepo)
		return gorm.ErrRecordNotFound
	}

	logger.Debugf("%s UpdateNicknameWithTx - update succeeded", constants.LogPrefixRepo)
	return nil
}

// GetMemberChangesByVersion gets the member changes by group ID and version number
// Returns: added members, removed members
func (r *GroupMemberRepo) GetMemberChangesByVersion(ctx *apicontext.ApiContext, groupID string, memberVer int64) (added []*modelGorm.GroupMember, removed []*modelGorm.GroupMember, err error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetMemberChangesByVersion - query member changes, GroupID: %s, MemberVer: %d", constants.LogPrefixRepo, groupID, memberVer)

	// Query added members: join_ver > memberVer and left_ver IS NULL
	var addedMembers []*modelGorm.GroupMember
	if err := r.db.DB.Where("group_id = ? AND join_ver > ? AND left_ver IS NULL", groupID, memberVer).Find(&addedMembers).Error; err != nil {
		logger.Debugf("%s GetMemberChangesByVersion - failed to query added members: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, nil, err
	}

	// Query removed members: get the members that have left from the v_user_left_groups view, then join the complete information
	var removedMembers []*modelGorm.GroupMember
	if err := r.db.DB.
		Table(constants.TableNameGroupMembers+" gm").
		Joins("INNER JOIN "+constants.ViewNameUserLeftGroups+" vlg ON gm.group_id = vlg.group_id AND gm.member_pubkey = vlg.member_pubkey AND gm.left_ver = vlg.left_ver").
		Where("vlg.group_id = ? AND vlg.left_ver > ?", groupID, memberVer).
		Find(&removedMembers).Error; err != nil {
		logger.Debugf("%s GetMemberChangesByVersion - failed to query removed members: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, nil, err
	}

	logger.Debugf("%s GetMemberChangesByVersion - query succeeded, added: %d, removed: %d", constants.LogPrefixRepo, len(addedMembers), len(removedMembers))
	return addedMembers, removedMembers, nil
}

// IsUserLeftGroup checks whether the user has left the group
// Queries with the v_user_left_groups view
// Returns: true means the user has left, false means the user is still in the group or has never joined
func (r *GroupMemberRepo) IsUserLeftGroup(ctx *apicontext.ApiContext, groupID, userPubkey string) (bool, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s IsUserLeftGroup - check the user's leave status, GroupID: %s, UserPubkey: %s",
		constants.LogPrefixRepo, groupID, logmask.Pubkey(userPubkey))

	var leftGroup view.VUserLeftGroups
	err := r.db.DB.Table(constants.ViewNameUserLeftGroups).
		Where("group_id = ? AND member_pubkey = ?", groupID, userPubkey).
		First(&leftGroup).Error

	if err == nil {
		// Record found, the user has left
		logger.Debugf("%s IsUserLeftGroup - user has left the group, LeftVer: %d",
			constants.LogPrefixRepo, leftGroup.LeftVer)
		return true, nil
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		// Record not found, the user is still in the group or has never joined
		logger.Debugf("%s IsUserLeftGroup - user is still in the group or has never joined", constants.LogPrefixRepo)
		return false, nil
	}

	// Query failed
	logger.Debugf("%s IsUserLeftGroup - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
	return false, err
}

// GetUserLeftGroupInfo gets the detailed information of a group the user has left
// Queries with the v_user_left_groups view
// Returns: *view.VUserLeftGroups contains the complete information such as left_info; nil means the user is still in the group or has never joined
func (r *GroupMemberRepo) GetUserLeftGroupInfo(ctx *apicontext.ApiContext, groupID, userPubkey string) (*view.VUserLeftGroups, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetUserLeftGroupInfo - get the user's left group information, GroupID: %s, UserPubkey: %s",
		constants.LogPrefixRepo, groupID, logmask.Pubkey(userPubkey))

	var leftGroup view.VUserLeftGroups
	err := r.db.DB.Table(constants.ViewNameUserLeftGroups).
		Where("group_id = ? AND member_pubkey = ?", groupID, userPubkey).
		First(&leftGroup).Error

	if err == nil {
		// Record found, the user has left
		logger.Debugf("%s GetUserLeftGroupInfo - user has left the group, LeftVer: %d",
			constants.LogPrefixRepo, leftGroup.LeftVer)
		return &leftGroup, nil
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		// Record not found, the user is still in the group or has never joined
		logger.Debugf("%s GetUserLeftGroupInfo - user is still in the group or has never joined", constants.LogPrefixRepo)
		return nil, nil
	}

	// Query failed
	logger.Debugf("%s GetUserLeftGroupInfo - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
	return nil, err
}

// MemberChangeAction is the member change action type
type MemberChangeAction string

const (
	MemberActionAdd         MemberChangeAction = "ADD"          // member joins (not in the group -> in the group)
	MemberActionDelete      MemberChangeAction = "DELETE"       // member leaves (in the group -> not in the group)
	MemberActionAliasRename MemberChangeAction = "ALIAS_RENAME" // member alias changed
)

// MemberChangeInfo is the member change information
type MemberChangeInfo struct {
	GroupID      string             // group ID
	MemberPubkey string             // member public key
	Action       MemberChangeAction // change type: ADD or DELETE
	LatestVer    int64              // latest version number (ToVer)
	Alias        *string            // alias
	SortID       int64              // sort ID (inserted_at timestamp)
	Status       string             // status: unhandled or an empty string
}

// GetMemberChangesByVersionRange gets the member changes by version range
// Uses the same logic as the SQL you provided: computes whether the user is in the group at fromVer and toVer
// fromVer: the client's current version (exclusive)
// toVer: the latest server version (inclusive)
func (r *GroupMemberRepo) GetMemberChangesByVersionRange(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer, toVer int64,
	userPubkey string,
) ([]*MemberChangeInfo, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetMemberChangesByVersionRange - query member changes, GroupID: %s, FromVer: %d, ToVer: %d, UserPubkey: %s",
		constants.LogPrefixRepo, groupID, fromVer, toVer, logmask.Pubkey(userPubkey))

	// ========== Check first: whether the current user has left the group ==========
	// Query with the v_user_left_groups view (better performance)
	// Note: when a group is disbanded the left_ver of all members is also set, so this check covers the group disband scenario as well
	left, leftChanges, err := r.checkUserLeftGroup(ctx, groupID, fromVer, userPubkey)
	if err != nil {
		return nil, err
	}
	if left {
		logger.Debugf("%s GetMemberChangesByVersionRange - user has left the group, returning early, UserPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(userPubkey))
		return leftChanges, nil
	}

	// ========== The user is still in the group, query the member changes ==========
	// Query with native SQL (optimized version)
	// Key optimization: return only the final state of each user instead of all operation records
	// Final state rule: if the last operation is a leave, return DELETE; if it is a join, return ADD
	query := `
		WITH src AS (
			-- Trim: only take records that changed within (fromVer, toVer] (fromVer is an exclusive lower bound,
			-- consistent with the semantics of buildMemberVersionRanges)
			SELECT
				group_id,
				member_pubkey,
				join_ver,
				left_ver,
				alias,
				inserted_at
			FROM ` + constants.TableNameGroupMembers + `
			WHERE group_id = $1
			  AND (
				  (join_ver > $3 AND join_ver <= $2)  -- joined within the range
				  OR
				  (left_ver IS NOT NULL AND left_ver > $3 AND left_ver <= $2)  -- left within the range
			  )
		),
		member_final_state AS (
			-- For each user, find the last operation
			SELECT 
				group_id,
				member_pubkey,
				-- version of the last join
				MAX(CASE WHEN join_ver > $3 AND join_ver <= $2 THEN join_ver ELSE 0 END) AS last_join_ver,
				-- version of the last left
				MAX(CASE WHEN left_ver IS NOT NULL AND left_ver > $3 AND left_ver <= $2 THEN left_ver ELSE 0 END) AS last_left_ver
			FROM src
			GROUP BY group_id, member_pubkey
		),
		member_with_details AS (
			-- Get the details of the corresponding versions
			SELECT 
				mfs.group_id,
				mfs.member_pubkey,
				mfs.last_join_ver,
				mfs.last_left_ver,
				-- Get the alias and inserted_at of the last join
				(SELECT alias FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id 
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.join_ver = mfs.last_join_ver
				 LIMIT 1) AS join_alias,
				(SELECT inserted_at FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id 
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.join_ver = mfs.last_join_ver
				 LIMIT 1) AS join_inserted_at,
				-- Get the alias and inserted_at of the last left
				(SELECT alias FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id 
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.left_ver = mfs.last_left_ver
				 LIMIT 1) AS left_alias,
				(SELECT inserted_at FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id 
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.left_ver = mfs.last_left_ver
				 LIMIT 1) AS left_inserted_at
			FROM member_final_state mfs
		)
		SELECT 
			-- Determine the final state: if last_left_ver >= last_join_ver, the last operation is a leave
			CASE 
				WHEN last_left_ver >= last_join_ver THEN 'DELETE'
				WHEN last_join_ver >= last_left_ver THEN 'ADD'
			END AS action,
			group_id,
			member_pubkey,
			-- Use the version number of the last operation
			CASE 
				WHEN last_left_ver >= last_join_ver THEN last_left_ver
				WHEN last_join_ver >= last_left_ver THEN last_join_ver
			END AS latest_version,
			-- Pick the alias according to the final state
			CASE 
				WHEN last_left_ver >= last_join_ver THEN left_alias
				WHEN last_join_ver >= last_left_ver THEN join_alias
			END AS latest_alias,
			-- Pick the inserted_at according to the final state
			CASE 
				WHEN last_left_ver >= last_join_ver THEN left_inserted_at
				WHEN last_join_ver >= last_left_ver THEN join_inserted_at
			END AS sort_id
		FROM member_with_details
		WHERE last_join_ver >= 0 OR last_left_ver >= 0  -- at least one operation
		ORDER BY action, sort_id, member_pubkey
	`

	type QueryResult struct {
		Action        string  `gorm:"column:action"`
		GroupID       string  `gorm:"column:group_id"`
		MemberPubkey  string  `gorm:"column:member_pubkey"`
		LatestVersion int64   `gorm:"column:latest_version"`
		LatestAlias   *string `gorm:"column:latest_alias"`
		SortID        int64   `gorm:"column:sort_id"`
	}

	var results []QueryResult
	if err := r.db.DB.Raw(query,
		groupID, // $1
		toVer,   // $2
		fromVer, // $3
	).Scan(&results).Error; err != nil {
		logger.Debugf("%s GetMemberChangesByVersionRange - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Convert to MemberChangeInfo
	changes := make([]*MemberChangeInfo, len(results))
	for i, result := range results {
		changes[i] = &MemberChangeInfo{
			GroupID:      result.GroupID,
			MemberPubkey: result.MemberPubkey,
			Action:       MemberChangeAction(result.Action),
			LatestVer:    result.LatestVersion,
			Alias:        result.LatestAlias,
			SortID:       result.SortID,
			Status:       "", // empty by default
		}
	}

	// Detect the unhandled status (simplified version)
	// Query the unhandled field of the group from the groups table
	isUnhandled, err := r.groupRepo.GetUnhandledStatus(ctx, groupID)
	if err != nil {
		logger.Warnf("%s GetMemberChangesByVersionRange - failed to query group unhandled status: %v", constants.LogPrefixRepo, log.SafeErr(err))
		// On failure continue, without affecting the main flow
	}

	if isUnhandled {
		// If the group is marked unhandled, mark all members with an ADD operation
		for _, change := range changes {
			change.Status = constants.MemberActionUnhandled
		}
		logger.Debugf("%s GetMemberChangesByVersionRange - group is marked unhandled, all members have been marked", constants.LogPrefixRepo)
	}

	// ========== Handle member alias changes ==========
	// 1. Query alias change records from the group_change_log_* tables
	aliasChanges, err := r.getAliasRenameChanges(ctx, groupID, fromVer, toVer)
	if err != nil {
		logger.Warnf("%s GetMemberChangesByVersionRange - failed to query alias changes: %v", constants.LogPrefixRepo, log.SafeErr(err))
		// On failure continue, without affecting the main flow
	} else if len(aliasChanges) > 0 {
		// 2. Build the set of member pubkeys of the existing changes (for de-duplication)
		existingMemberMap := make(map[string]bool)
		for _, change := range changes {
			existingMemberMap[change.MemberPubkey] = true
		}

		// 3. Filter and append the alias change records
		for _, aliasChange := range aliasChanges {
			// If the member is already in changes (has a join or leave operation), skip
			if existingMemberMap[aliasChange.MemberPubkey] {
				continue
			}
			// Append to the changes list
			changes = append(changes, aliasChange)
		}

		logger.Debugf("%s GetMemberChangesByVersionRange - append alias change records: %d", constants.LogPrefixRepo, len(aliasChanges))
	}

	logger.Debugf("%s GetMemberChangesByVersionRange - query succeeded, changes: %d", constants.LogPrefixRepo, len(changes))
	return changes, nil
}

// batchCountChunkSize is the maximum number of groups carried by each SQL statement of the batch count.
// Used to control the length of a single VALUES list and the number of parameters (PostgreSQL allows at most 65535 parameters per statement).
const batchCountChunkSize = 500

// BatchCountMemberChangesByVersionRanges counts in batch, for several groups, the number of member changes that are really visible to the user within their own version ranges.
//
// One root cause: hits used to be estimated with versionDiff (ToVer-FromVer),
// but member_ver is a group-global increasing version number, one version may correspond to several DB rows or to 0 user-visible records,
// so the estimate was far off the real hit count, and groups that should not be paged were wrongly judged to be large groups (fake large batches + empty pages in the middle).
//
// H5 (memory risk): the count must not reuse GetMemberChangesByVersionRange to get the real length, since that means
// materializing the full result (including per-member correlated subqueries) in memory on every count, and no paging fix helps for really large groups.
// Here only COUNT is done, and no row content is fetched.
//
// Batching: after switching to a real COUNT, the batch planning phase originally ran 2 to 4 queries serially per group (leave check, main segment
// COUNT, alias change log, join/left exclusion of alias candidates); with `UserMaxGroupCount = 5000` the first request
// would run thousands of queries before returning the first page. Here the three kinds of queries that do not depend on sharded tables are each merged into one SQL statement:
//   - leave check: one IN query on v_user_left_groups covers all groups
//   - main segment COUNT: VALUES (group_id, from_ver, to_ver) JOIN group_members, merged with GROUP BY
//   - join/left exclusion of alias candidates: VALUES (group_id, member_pubkey, from_ver, to_ver) JOIN merged
//
// Only the alias change log (group_change_log_*) goes through the GORM sharding plugin with the shard key on group_id, so it must
// stay a per-group query. The overall number of queries drops from 2~4N to N+3 (N = upper bound of groups that have alias candidates).
//
// The return value contains only groups with count > 0; on error the whole call fails (better to let the client retry than to silently under-count groups --
// under-counting is equivalent to not delivering the group, which shows up as groups missing after login).
func (r *GroupMemberRepo) BatchCountMemberChangesByVersionRanges(
	ctx *apicontext.ApiContext,
	versionRanges map[string]infra.VersionRange,
	userPubkey string,
) (map[string]int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	counts := make(map[string]int64, len(versionRanges))
	if len(versionRanges) == 0 {
		return counts, nil
	}

	// 1. Collect the groups with a valid version range (ToVer <= FromVer means no increment)
	pending := make([]string, 0, len(versionRanges))
	for groupID, versionRange := range versionRanges {
		if versionRange.ToVer > versionRange.FromVer {
			pending = append(pending, groupID)
		}
	}
	if len(pending) == 0 {
		return counts, nil
	}
	// Fixed order, so that queries and logs are reproducible
	sort.Strings(pending)

	// 2. Batch leave check (including the group disband scenario). Groups the user has left take no further part in the statistics:
	//    when fromVer == 0 no leave record is delivered (count 0), otherwise only 1 DELETE is delivered.
	leftGroups, err := r.batchCheckUserLeftGroups(ctx, pending, userPubkey)
	if err != nil {
		return nil, err
	}
	remaining := make([]string, 0, len(pending))
	for _, groupID := range pending {
		if leftGroups[groupID] {
			if versionRanges[groupID].FromVer != 0 {
				counts[groupID] = 1
			}
			continue
		}
		remaining = append(remaining, groupID)
	}
	if len(remaining) == 0 {
		return counts, nil
	}

	// 3. Batch count of the main segment (final state of members)
	mainCounts, err := r.batchCountMainFinalStates(ctx, remaining, versionRanges)
	if err != nil {
		return nil, err
	}

	// 4. Alias segment: the change log tables are sharded and can only be queried per group; the candidate set size depends only on "the number of people who changed their alias"
	aliasCandidates := make(map[string][]*MemberChangeInfo, len(remaining))
	for _, groupID := range remaining {
		versionRange := versionRanges[groupID]
		candidates, err := r.getAliasRenameChanges(ctx, groupID, int64(versionRange.FromVer), int64(versionRange.ToVer))
		if err != nil {
			return nil, err
		}
		if len(candidates) > 0 {
			aliasCandidates[groupID] = candidates
		}
	}

	// 5. Batch exclusion of the alias candidates that "already have a join/left and are therefore counted in the main segment"
	excluded, err := r.batchGetMembersWithMainActivity(ctx, aliasCandidates, versionRanges)
	if err != nil {
		return nil, err
	}

	for _, groupID := range remaining {
		total := mainCounts[groupID]
		for _, candidate := range aliasCandidates[groupID] {
			if !excluded[groupID][candidate.MemberPubkey] {
				total++
			}
		}
		if total > 0 {
			counts[groupID] = total
		}
	}

	logger.Debugf("%s BatchCountMemberChangesByVersionRanges - count finished, input groups: %d, groups with increments: %d",
		constants.LogPrefixRepo, len(versionRanges), len(counts))
	return counts, nil
}

// batchCheckUserLeftGroups fetches in one go the set of groups the user has left (including disbanded groups).
// Uses the same v_user_left_groups view as checkUserLeftGroup, so the criteria are consistent.
func (r *GroupMemberRepo) batchCheckUserLeftGroups(
	ctx *apicontext.ApiContext,
	groupIDs []string,
	userPubkey string,
) (map[string]bool, error) {
	result := make(map[string]bool)
	if userPubkey == "" || len(groupIDs) == 0 {
		return result, nil
	}
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	for _, chunk := range chunkStrings(groupIDs, batchCountChunkSize) {
		var leftIDs []string
		if err := r.db.DB.Table(constants.ViewNameUserLeftGroups).
			Where("member_pubkey = ? AND group_id IN ?", userPubkey, chunk).
			Distinct("group_id").
			Pluck("group_id", &leftIDs).Error; err != nil {
			logger.Debugf("%s batchCheckUserLeftGroups - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return nil, err
		}
		for _, groupID := range leftIDs {
			result[groupID] = true
		}
	}
	return result, nil
}

// batchCountMainFinalStates is the batch version of countMainFinalStates:
// JOINs VALUES (group_id, from_ver, to_ver) with group_members and applies GROUP BY, counting several groups with one SQL statement.
// Groups without hits do not appear in the result; the caller treats them as 0.
func (r *GroupMemberRepo) batchCountMainFinalStates(
	ctx *apicontext.ApiContext,
	groupIDs []string,
	versionRanges map[string]infra.VersionRange,
) (map[string]int64, error) {
	result := make(map[string]int64, len(groupIDs))
	if len(groupIDs) == 0 {
		return result, nil
	}
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	for _, chunk := range chunkStrings(groupIDs, batchCountChunkSize) {
		values := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)*3)
		for i, groupID := range chunk {
			versionRange := versionRanges[groupID]
			base := i * 3
			if i == 0 {
				// Annotate the type explicitly in the first row, so that PostgreSQL can infer the data types of the parameters in VALUES
				values = append(values, fmt.Sprintf("($%d::text, $%d::bigint, $%d::bigint)", base+1, base+2, base+3))
			} else {
				values = append(values, fmt.Sprintf("($%d, $%d, $%d)", base+1, base+2, base+3))
			}
			args = append(args, groupID, int64(versionRange.FromVer), int64(versionRange.ToVer))
		}

		query := `
			SELECT v.group_id AS group_id, COUNT(DISTINCT gm.member_pubkey) AS cnt
			FROM (VALUES ` + strings.Join(values, ", ") + `) AS v(group_id, from_ver, to_ver)
			JOIN ` + constants.TableNameGroupMembers + ` gm ON gm.group_id = v.group_id
			  AND (
				  (gm.join_ver > v.from_ver AND gm.join_ver <= v.to_ver)
				  OR
				  (gm.left_ver IS NOT NULL AND gm.left_ver > v.from_ver AND gm.left_ver <= v.to_ver)
			  )
			GROUP BY v.group_id
		`

		var rows []struct {
			GroupID string `gorm:"column:group_id"`
			Cnt     int64  `gorm:"column:cnt"`
		}
		if err := r.db.DB.Raw(query, args...).Scan(&rows).Error; err != nil {
			logger.Debugf("%s batchCountMainFinalStates - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return nil, err
		}
		for _, row := range rows {
			result[row.GroupID] = row.Cnt
		}
	}
	return result, nil
}

// batchGetMembersWithMainActivity is the batch version of getMembersWithMainActivity:
// one SQL statement determines, among the alias candidates of several groups, which ones really have join/left changes within their own version ranges (and are therefore counted in the main segment).
func (r *GroupMemberRepo) batchGetMembersWithMainActivity(
	ctx *apicontext.ApiContext,
	candidatesByGroup map[string][]*MemberChangeInfo,
	versionRanges map[string]infra.VersionRange,
) (map[string]map[string]bool, error) {
	result := make(map[string]map[string]bool, len(candidatesByGroup))
	if len(candidatesByGroup) == 0 {
		return result, nil
	}
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	// Flatten into (group_id, member_pubkey) pairs, in a fixed order for reproducibility
	type pair struct {
		groupID string
		pubkey  string
	}
	groupIDs := make([]string, 0, len(candidatesByGroup))
	for groupID := range candidatesByGroup {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Strings(groupIDs)

	pairs := make([]pair, 0)
	for _, groupID := range groupIDs {
		for _, candidate := range candidatesByGroup[groupID] {
			pairs = append(pairs, pair{groupID: groupID, pubkey: candidate.MemberPubkey})
		}
	}
	if len(pairs) == 0 {
		return result, nil
	}

	for start := 0; start < len(pairs); start += batchCountChunkSize {
		end := min(start+batchCountChunkSize, len(pairs))
		chunk := pairs[start:end]

		values := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)*4)
		for i, pr := range chunk {
			versionRange := versionRanges[pr.groupID]
			base := i * 4
			if i == 0 {
				values = append(values, fmt.Sprintf("($%d::text, $%d::text, $%d::bigint, $%d::bigint)", base+1, base+2, base+3, base+4))
			} else {
				values = append(values, fmt.Sprintf("($%d, $%d, $%d, $%d)", base+1, base+2, base+3, base+4))
			}
			args = append(args, pr.groupID, pr.pubkey, int64(versionRange.FromVer), int64(versionRange.ToVer))
		}

		query := `
			SELECT DISTINCT gm.group_id AS group_id, gm.member_pubkey AS member_pubkey
			FROM (VALUES ` + strings.Join(values, ", ") + `) AS v(group_id, member_pubkey, from_ver, to_ver)
			JOIN ` + constants.TableNameGroupMembers + ` gm
			  ON gm.group_id = v.group_id AND gm.member_pubkey = v.member_pubkey
			  AND (
				  (gm.join_ver > v.from_ver AND gm.join_ver <= v.to_ver)
				  OR
				  (gm.left_ver IS NOT NULL AND gm.left_ver > v.from_ver AND gm.left_ver <= v.to_ver)
			  )
		`

		var rows []struct {
			GroupID      string `gorm:"column:group_id"`
			MemberPubkey string `gorm:"column:member_pubkey"`
		}
		if err := r.db.DB.Raw(query, args...).Scan(&rows).Error; err != nil {
			logger.Debugf("%s batchGetMembersWithMainActivity - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return nil, err
		}
		for _, row := range rows {
			if result[row.GroupID] == nil {
				result[row.GroupID] = make(map[string]bool)
			}
			result[row.GroupID][row.MemberPubkey] = true
		}
	}
	return result, nil
}

// chunkStrings splits a string slice into chunks of size; when size <= 0 a single chunk is returned as is.
func chunkStrings(items []string, size int) [][]string {
	if size <= 0 || len(items) <= size {
		return [][]string{items}
	}
	chunks := make([][]string, 0, (len(items)+size-1)/size)
	for start := 0; start < len(items); start += size {
		chunks = append(chunks, items[start:min(start+size, len(items))])
	}
	return chunks
}

// checkUserLeftGroup determines whether the current user has left the group, and when so builds the leave record to return.
//
// When a group is disbanded the left_ver of all members is also set, so this check covers the group disband scenario as well.
// When fromVer == 0 (first sync) no leave record needs to be delivered, and an empty list is returned directly.
//
// Shared by the three paths GetMemberChangesByVersionRange (full), CountMemberChangesByVersionRange (count) and
// GetMemberChangesByVersionRangePaged (paged), so that all three judge a user who "has left the group"
// and deliver exactly the same fields -- previously the count / paged paths were a lightweight copy that omitted LatestVer/Alias/SortID,
// which in the race "the user leaves / the group is disbanded after batch planning and before paging" delivered DELETE records with incomplete fields.
//
// On a query failure (other than ErrRecordNotFound) a warning is logged and processing continues as "has not left", consistent with the original implementation.
func (r *GroupMemberRepo) checkUserLeftGroup(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer int64,
	userPubkey string,
) (bool, []*MemberChangeInfo, error) {
	if userPubkey == "" {
		return false, nil, nil
	}
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var leftGroup view.VUserLeftGroups
	err := r.db.DB.Table(constants.ViewNameUserLeftGroups).
		Where("group_id = ? AND member_pubkey = ?", groupID, userPubkey).
		First(&leftGroup).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Warnf("%s checkUserLeftGroup - failed to query the user's leave status: %v", constants.LogPrefixRepo, log.SafeErr(err))
		}
		return false, nil, nil
	}

	// No leave record needs to be delivered on the first sync
	if fromVer == 0 {
		return true, []*MemberChangeInfo{}, nil
	}

	// Query the user's alias (get the alias at the time of leaving from the group_members table)
	var userMember modelGorm.GroupMember
	var alias *string
	if err := r.db.DB.Where("group_id = ? AND member_pubkey = ? AND left_ver = ?",
		groupID, userPubkey, leftGroup.LeftVer).
		First(&userMember).Error; err == nil {
		alias = userMember.Alias
	}

	return true, []*MemberChangeInfo{{
		GroupID:      groupID,
		MemberPubkey: userPubkey,
		Action:       MemberActionDelete, // use DELETE to indicate has left
		LatestVer:    leftGroup.LeftVer,
		Alias:        alias,
		SortID:       leftGroup.LeftAt,
	}}, nil
}

// countMainFinalStates counts the members that have join/left changes within the version range (i.e. the real number of rows of the member final state result).
// It contains no per-member correlated subqueries and only does COUNT DISTINCT, at a much lower cost than fetching all row contents.
func (r *GroupMemberRepo) countMainFinalStates(ctx *apicontext.ApiContext, groupID string, fromVer, toVer int64) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	query := `
		SELECT COUNT(DISTINCT member_pubkey)
		FROM ` + constants.TableNameGroupMembers + `
		WHERE group_id = $1
		  AND (
			  (join_ver > $3 AND join_ver <= $2)
			  OR
			  (left_ver IS NOT NULL AND left_ver > $3 AND left_ver <= $2)
		  )
	`
	var count int64
	if err := r.db.DB.Raw(query, groupID, toVer, fromVer).Scan(&count).Error; err != nil {
		logger.Debugf("%s countMainFinalStates - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}
	return count, nil
}

// getMembersWithMainActivity returns, among the candidate pubkeys, the set of members that really have join/left changes within the version range.
// It queries only the non-sharded group_members table, and its size depends only on the number of candidates, not on the total number of group members.
func (r *GroupMemberRepo) getMembersWithMainActivity(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer, toVer int64,
	candidatePubkeys []string,
) (map[string]bool, error) {
	if len(candidatePubkeys) == 0 {
		return map[string]bool{}, nil
	}
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var pubkeys []string
	err := r.db.DB.Table(constants.TableNameGroupMembers).
		Where("group_id = ? AND member_pubkey IN ? AND ((join_ver > ? AND join_ver <= ?) OR (left_ver IS NOT NULL AND left_ver > ? AND left_ver <= ?))",
			groupID, candidatePubkeys, fromVer, toVer, fromVer, toVer).
		Distinct("member_pubkey").
		Pluck("member_pubkey", &pubkeys).Error
	if err != nil {
		logger.Debugf("%s getMembersWithMainActivity - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	result := make(map[string]bool, len(pubkeys))
	for _, pk := range pubkeys {
		result[pk] = true
	}
	return result, nil
}

// memberPubkeysOf extracts the pubkey list from a MemberChangeInfo slice.
func memberPubkeysOf(changes []*MemberChangeInfo) []string {
	pubkeys := make([]string, len(changes))
	for i, c := range changes {
		pubkeys[i] = c.MemberPubkey
	}
	return pubkeys
}

// pagedRangeSplit describes the fetch ranges of a paged request on the "member final state" main segment and the "alias changed only" alias segment.
type pagedRangeSplit struct {
	MainOffset  int // start offset of the main segment
	MainTake    int // number of rows to take from the main segment
	AliasOffset int // start offset of the alias segment (relative to position 0 of the alias segment itself)
	AliasTake   int // number of rows to take from the alias segment
}

// splitPagedRange splits one (offset, limit) paged request into the main segment and the alias segment.
//
// Logically the result set is the concatenation of "the main segment (mainCount rows in total) followed by the alias segment"; this function only converts ranges and does not access the database,
// so it can be table-tested on its own (offset within the main segment / across the segment boundary / entirely within the alias segment / beyond the main segment total, etc.).
//
// The alias segment total is not a parameter: the actual number of rows of the alias segment is trimmed and converged by getAliasRenameChangesPaged itself according to AliasOffset/AliasTake,
// and the excess naturally returns empty, so it need not be known in advance here.
func splitPagedRange(offset, limit int, mainCount int64) pagedRangeSplit {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		return pagedRangeSplit{}
	}

	main := int(mainCount)
	if main < 0 {
		main = 0
	}

	mainOffset := min(offset, main)
	mainTake := min(limit, main-mainOffset)

	return pagedRangeSplit{
		MainOffset:  mainOffset,
		MainTake:    mainTake,
		AliasOffset: max(0, offset-main),
		AliasTake:   limit - mainTake,
	}
}

// markUnhandled sets the unhandled status on the given member change records when the group is marked unhandled.
// Same scope as GetMemberChangesByVersionRange: it only applies to main segment records, not to alias change records.
func (r *GroupMemberRepo) markUnhandled(ctx *apicontext.ApiContext, groupID string, changes []*MemberChangeInfo) error {
	if len(changes) == 0 {
		return nil
	}

	isUnhandled, err := r.groupRepo.GetUnhandledStatus(ctx, groupID)
	if err != nil {
		return err
	}
	if !isUnhandled {
		return nil
	}

	for _, change := range changes {
		change.Status = constants.MemberActionUnhandled
	}
	return nil
}

// GetMemberChangesByVersionRangePaged is the truly paged version of GetMemberChangesByVersionRange:
// it fetches only the rows needed by the current page through LIMIT/OFFSET at the SQL layer, and does not materialize the whole result of the version range in memory
// (H5: for large groups / high-churn scenarios, full materialization risks memory spikes or even OOM). Used only for large batch paging scenarios;
// small batches (several groups merged, a single group naturally < maxPageSize) keep using GetMemberChangesByVersionRange to fetch everything.
//
// Implementation: first count separately the "member final state" (the result after folding join/left, the main part) and
// the real row counts of the "alias changed only" part (the supplementary part outside the main range), and according to which segment offset/limit fall in
// it decides to query the main part, the supplementary part, or the concatenation of both, so that paging is done at the database level instead of querying everything and slicing in memory.
func (r *GroupMemberRepo) GetMemberChangesByVersionRangePaged(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer, toVer int64,
	userPubkey string,
	offset, limit int,
) ([]*MemberChangeInfo, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetMemberChangesByVersionRangePaged - paged query of member changes, GroupID: %s, FromVer: %d, ToVer: %d, Offset: %d, Limit: %d",
		constants.LogPrefixRepo, groupID, fromVer, toVer, offset, limit)

	if left, leftChanges, err := r.checkUserLeftGroup(ctx, groupID, fromVer, userPubkey); err != nil {
		return nil, err
	} else if left {
		// User-has-left-the-group scenario: the result has at most 1 row, so it can be judged directly by offset, no paged query needed.
		if offset > 0 || len(leftChanges) == 0 {
			return []*MemberChangeInfo{}, nil
		}
		return leftChanges, nil
	}

	mainCount, err := r.countMainFinalStates(ctx, groupID, fromVer, toVer)
	if err != nil {
		return nil, err
	}

	split := splitPagedRange(offset, limit, mainCount)

	var results []*MemberChangeInfo

	if split.MainTake > 0 {
		mainRows, err := r.getMainFinalStatesPaged(ctx, groupID, fromVer, toVer, split.MainOffset, split.MainTake)
		if err != nil {
			return nil, err
		}

		// The unhandled flag applies only to the main segment: GetMemberChangesByVersionRange sets the flag
		// before appending the alias records, and the Status of alias records is always empty (see the Status assignment in getAliasRenameChanges).
		// Keep the same scope here, to avoid inconsistent Status between the large batch and small batch paths.
		if err := r.markUnhandled(ctx, groupID, mainRows); err != nil {
			logger.Warnf("%s GetMemberChangesByVersionRangePaged - failed to mark unhandled status: %v", constants.LogPrefixRepo, log.SafeErr(err))
		}

		results = append(results, mainRows...)
	}

	if split.AliasTake > 0 {
		aliasRows, err := r.getAliasRenameChangesPaged(ctx, groupID, fromVer, toVer, split.AliasOffset, split.AliasTake)
		if err != nil {
			return nil, err
		}
		results = append(results, aliasRows...)
	}

	logger.Debugf("%s GetMemberChangesByVersionRangePaged - query succeeded, this page: %d", constants.LogPrefixRepo, len(results))
	return results, nil
}

// getMainFinalStatesPaged is the paged version of the "member final state" main query (LIMIT/OFFSET pushed down to SQL),
// its query logic is consistent with the main part of GetMemberChangesByVersionRange, and it does not include alias change merging
// or the unhandled flag (handled in one place by the caller GetMemberChangesByVersionRangePaged).
func (r *GroupMemberRepo) getMainFinalStatesPaged(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer, toVer int64,
	offset, limit int,
) ([]*MemberChangeInfo, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	query := `
		WITH src AS (
			SELECT
				group_id,
				member_pubkey,
				join_ver,
				left_ver,
				alias,
				inserted_at
			FROM ` + constants.TableNameGroupMembers + `
			WHERE group_id = $1
			  AND (
				  (join_ver > $3 AND join_ver <= $2)
				  OR
				  (left_ver IS NOT NULL AND left_ver > $3 AND left_ver <= $2)
			  )
		),
		member_final_state AS (
			SELECT
				group_id,
				member_pubkey,
				MAX(CASE WHEN join_ver > $3 AND join_ver <= $2 THEN join_ver ELSE 0 END) AS last_join_ver,
				MAX(CASE WHEN left_ver IS NOT NULL AND left_ver > $3 AND left_ver <= $2 THEN left_ver ELSE 0 END) AS last_left_ver
			FROM src
			GROUP BY group_id, member_pubkey
		),
		member_with_details AS (
			SELECT
				mfs.group_id,
				mfs.member_pubkey,
				mfs.last_join_ver,
				mfs.last_left_ver,
				(SELECT alias FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.join_ver = mfs.last_join_ver
				 LIMIT 1) AS join_alias,
				(SELECT inserted_at FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.join_ver = mfs.last_join_ver
				 LIMIT 1) AS join_inserted_at,
				(SELECT alias FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.left_ver = mfs.last_left_ver
				 LIMIT 1) AS left_alias,
				(SELECT inserted_at FROM ` + constants.TableNameGroupMembers + ` m2
				 WHERE m2.group_id = mfs.group_id
				   AND m2.member_pubkey = mfs.member_pubkey
				   AND m2.left_ver = mfs.last_left_ver
				 LIMIT 1) AS left_inserted_at
			FROM member_final_state mfs
		)
		SELECT
			CASE
				WHEN last_left_ver >= last_join_ver THEN 'DELETE'
				WHEN last_join_ver >= last_left_ver THEN 'ADD'
			END AS action,
			group_id,
			member_pubkey,
			CASE
				WHEN last_left_ver >= last_join_ver THEN last_left_ver
				WHEN last_join_ver >= last_left_ver THEN last_join_ver
			END AS latest_version,
			CASE
				WHEN last_left_ver >= last_join_ver THEN left_alias
				WHEN last_join_ver >= last_left_ver THEN join_alias
			END AS latest_alias,
			CASE
				WHEN last_left_ver >= last_join_ver THEN left_inserted_at
				WHEN last_join_ver >= last_left_ver THEN join_inserted_at
			END AS sort_id
		FROM member_with_details
		WHERE last_join_ver >= 0 OR last_left_ver >= 0
		ORDER BY action, sort_id, member_pubkey
		LIMIT $4 OFFSET $5
	`

	type QueryResult struct {
		Action        string  `gorm:"column:action"`
		GroupID       string  `gorm:"column:group_id"`
		MemberPubkey  string  `gorm:"column:member_pubkey"`
		LatestVersion int64   `gorm:"column:latest_version"`
		LatestAlias   *string `gorm:"column:latest_alias"`
		SortID        int64   `gorm:"column:sort_id"`
	}

	var rows []QueryResult
	if err := r.db.DB.Raw(query, groupID, toVer, fromVer, limit, offset).Scan(&rows).Error; err != nil {
		logger.Debugf("%s getMainFinalStatesPaged - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	changes := make([]*MemberChangeInfo, len(rows))
	for i, row := range rows {
		changes[i] = &MemberChangeInfo{
			GroupID:      row.GroupID,
			MemberPubkey: row.MemberPubkey,
			Action:       MemberChangeAction(row.Action),
			LatestVer:    row.LatestVersion,
			Alias:        row.LatestAlias,
			SortID:       row.SortID,
		}
	}
	return changes, nil
}

// getAliasRenameChangesPaged is the exclusion + paging version of getAliasRenameChanges.
//
// Excludes members that already have a join/left within the version range (the alias of these members is already returned together with their ADD/DELETE rows,
// and need not appear again here), with semantics consistent with the existingMemberMap de-duplication the caller used to do with a Go map;
// LIMIT/OFFSET slices the candidate set in memory after the exclusion -- the candidate set size depends only on "the number of people who changed their alias within the version range",
// not on the total number of group members, and is not the unbounded dimension H5 is meant to solve, so this step is not forced down to the SQL layer
// (the sharded group_change_log_* tables and the non-sharded group_members cannot be combined into one native SQL statement,
// see the explanation of BatchCountMemberChangesByVersionRanges).
func (r *GroupMemberRepo) getAliasRenameChangesPaged(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer, toVer int64,
	offset, limit int,
) ([]*MemberChangeInfo, error) {
	candidates, err := r.getAliasRenameChanges(ctx, groupID, fromVer, toVer)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return []*MemberChangeInfo{}, nil
	}

	excluded, err := r.getMembersWithMainActivity(ctx, groupID, fromVer, toVer, memberPubkeysOf(candidates))
	if err != nil {
		return nil, err
	}

	filtered := make([]*MemberChangeInfo, 0, len(candidates))
	for _, c := range candidates {
		if !excluded[c.MemberPubkey] {
			filtered = append(filtered, c)
		}
	}

	// Explicit ordering, to keep the total order of paging stable.
	// The return order of getAliasRenameChanges depends on its second-stage group_members join (that query has no ORDER BY),
	// and without ORDER BY PostgreSQL does not guarantee a stable return order across queries (execution plan switches, row migration caused by concurrent writes,
	// autovacuum can all change the order). The order does not matter when everything is returned, but paging requests each page independently and re-runs
	// that query, so order drift directly causes duplicates / omissions across pages -- this ordering prevents that.
	// In (SortID, MemberPubkey), MemberPubkey is unique within the candidate set (getAliasRenameChanges already de-duplicated by
	// member_pubkey), which makes a total order.
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].SortID != filtered[j].SortID {
			return filtered[i].SortID < filtered[j].SortID
		}
		return filtered[i].MemberPubkey < filtered[j].MemberPubkey
	})

	start := min(offset, len(filtered))
	end := min(start+limit, len(filtered))
	return filtered[start:end], nil
}

// BatchGetMemberChangesByVersionRanges queries the member changes of several groups in batch (based on version ranges)
// versionRanges: map[groupID]VersionRange
func (r *GroupMemberRepo) BatchGetMemberChangesByVersionRanges(
	ctx *apicontext.ApiContext,
	versionRanges map[string]infra.VersionRange,
	userPubkey string,
) (map[string][]*MemberChangeInfo, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchGetMemberChangesByVersionRanges - batch query member changes, groups: %d",
		constants.LogPrefixRepo, len(versionRanges))

	if len(versionRanges) == 0 {
		return make(map[string][]*MemberChangeInfo), nil
	}

	result := make(map[string][]*MemberChangeInfo)

	// Sort the groupIDs to make sure the query order is the same each time
	groupIDs := make([]string, 0, len(versionRanges))
	for groupID := range versionRanges {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Strings(groupIDs)

	// Prefetch the disband status in batch (performance optimization: query the disband status of all groups at once)
	disbandedGroupsMap := make(map[string]*modelGorm.Group)
	if userPubkey != "" && len(groupIDs) > 0 {
		var disbandedGroups []modelGorm.Group
		if err := r.db.DB.Where("group_id IN ? AND disbanded = ?", groupIDs, true).
			Find(&disbandedGroups).Error; err != nil {
			logger.Warnf("%s BatchGetMemberChangesByVersionRanges - failed to batch query disband status: %v",
				constants.LogPrefixRepo, log.SafeErr(err))
		} else {
			for i := range disbandedGroups {
				disbandedGroupsMap[disbandedGroups[i].GroupID] = &disbandedGroups[i]
			}
			if len(disbandedGroupsMap) > 0 {
				logger.Debugf("%s BatchGetMemberChangesByVersionRanges - found %d disbanded groups",
					constants.LogPrefixRepo, len(disbandedGroupsMap))
			}
		}
	}

	// Run the queries in the sorted order
	for _, groupID := range groupIDs {
		versionRange := versionRanges[groupID]

		// If the group is disbanded, return the user's leave record directly (avoids complex queries)
		if disbandedGroup, isDisbanded := disbandedGroupsMap[groupID]; isDisbanded && userPubkey != "" {
			logger.Debugf("%s BatchGetMemberChangesByVersionRanges - group is disbanded, returning the leave record directly, GroupID: %s",
				constants.LogPrefixRepo, groupID)

			// Query the user's alias (get the alias of the last record from the group_members table)
			var userMember modelGorm.GroupMember
			var alias *string
			if err := r.db.DB.Where("group_id = ? AND member_pubkey = ?", groupID, userPubkey).
				Order("join_ver DESC").
				First(&userMember).Error; err == nil {
				alias = userMember.Alias
			}

			// Build the leave record (using the version number at the time the group was disbanded)
			leftChange := &MemberChangeInfo{
				GroupID:      groupID,
				MemberPubkey: userPubkey,
				Action:       MemberActionDelete,
				LatestVer:    disbandedGroup.MemberVer,
				Alias:        alias,
				SortID:       disbandedGroup.UpdatedAt,
			}

			// If fromVer = 0 (first sync), return an empty list; otherwise return the leave record
			if versionRange.FromVer == 0 {
				result[groupID] = []*MemberChangeInfo{}
			} else {
				result[groupID] = []*MemberChangeInfo{leftChange}
			}
			continue // skip the following complex queries
		}

		// Normal query (the group is not disbanded)
		changes, err := r.GetMemberChangesByVersionRange(ctx, groupID, int64(versionRange.FromVer), int64(versionRange.ToVer), userPubkey)
		if err != nil {
			logger.Debugf("%s BatchGetMemberChangesByVersionRanges - failed to query group %s: %v",
				constants.LogPrefixRepo, groupID, log.SafeErr(err))
			return nil, err
		}
		result[groupID] = changes
	}

	logger.Debugf("%s BatchGetMemberChangesByVersionRanges - batch query succeeded", constants.LogPrefixRepo)
	return result, nil
}

// GetUserLeftGroupsWithInfo gets the information of the groups the user has left (including left_info)
// Uses the v_user_left_groups view to query the groups the user has left and not rejoined
func (r *GroupMemberRepo) GetUserLeftGroupsWithInfo(ctx *apicontext.ApiContext, memberPubkey string, groupIDs []string) (map[string]*modelGorm.GroupMember, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetUserLeftGroupsWithInfo - query groups the user has left, MemberPubkey: %s, Groups: %d",
		constants.LogPrefixRepo, logmask.Pubkey(memberPubkey), len(groupIDs))

	if len(groupIDs) == 0 {
		return make(map[string]*modelGorm.GroupMember), nil
	}

	var leftMembers []*modelGorm.GroupMember
	// Query the left groups with the view, then join the complete member information
	err := r.db.DB.
		Table(constants.TableNameGroupMembers+" gm").
		Joins("INNER JOIN "+constants.ViewNameUserLeftGroups+" vlg ON gm.group_id = vlg.group_id AND gm.member_pubkey = vlg.member_pubkey AND gm.left_ver = vlg.left_ver").
		Where("vlg.member_pubkey = ? AND vlg.group_id IN ?", memberPubkey, groupIDs).
		Find(&leftMembers).Error
	if err != nil {
		logger.Debugf("%s GetUserLeftGroupsWithInfo - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Convert to a map
	result := make(map[string]*modelGorm.GroupMember, len(leftMembers))
	for _, member := range leftMembers {
		result[member.GroupID] = member
	}

	logger.Debugf("%s GetUserLeftGroupsWithInfo - query succeeded, groups left: %d", constants.LogPrefixRepo, len(result))
	return result, nil
}

// UserGroupMembership is the membership relation between a user and a group.
// Active: currently in the group (a record with left_at IS NULL exists);
// HasLeft: a leave record exists (left_ver is not null, including leaving voluntarily, being removed, and group disband).
// Groups where both are false do not appear in the result of BatchGetUserMemberships (never joined).
type UserGroupMembership struct {
	Active  bool
	HasLeft bool
}

// BatchGetUserMemberships queries in batch the membership relations of a user in the given groups (the sync endpoints filter groups by the caller).
// One GROUP BY query covers a batch of groups (chunked by batchCountChunkSize), not per-group queries.
// The result contains only the groups where the user has had member records; a groupID not in the result means the user never joined (or the group does not exist).
func (r *GroupMemberRepo) BatchGetUserMemberships(ctx *apicontext.ApiContext, memberPubkey string, groupIDs []string) (map[string]UserGroupMembership, error) {
	result := make(map[string]UserGroupMembership)
	if memberPubkey == "" || len(groupIDs) == 0 {
		return result, nil
	}
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	type row struct {
		GroupID string `gorm:"column:group_id"`
		Active  bool   `gorm:"column:active"`
		HasLeft bool   `gorm:"column:has_left"`
	}
	for _, chunk := range chunkStrings(groupIDs, batchCountChunkSize) {
		var rows []row
		if err := r.db.DB.Table(constants.TableNameGroupMembers).
			Select("group_id, BOOL_OR(left_at IS NULL) AS active, BOOL_OR(left_ver IS NOT NULL) AS has_left").
			Where("member_pubkey = ? AND group_id IN ?", memberPubkey, chunk).
			Group("group_id").
			Scan(&rows).Error; err != nil {
			logger.Debugf("%s BatchGetUserMemberships - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return nil, err
		}
		for _, rw := range rows {
			result[rw.GroupID] = UserGroupMembership{Active: rw.Active, HasLeft: rw.HasLeft}
		}
	}

	logger.Debugf("%s BatchGetUserMemberships - query succeeded, requested groups: %d, with member records: %d",
		constants.LogPrefixRepo, len(groupIDs), len(result))
	return result, nil
}

// CountActiveMembersWithTx counts the current active members using an external transaction (left_at IS NULL)
func (r *GroupMemberRepo) CountActiveMembersWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountActiveMembersWithTx - count active members, GroupID: %s", constants.LogPrefixRepo, groupID)

	var count int64
	if err := tx.Model(&modelGorm.GroupMember{}).
		Where("group_id = ? AND left_at IS NULL", groupID).
		Count(&count).Error; err != nil {
		logger.Debugf("%s CountActiveMembersWithTx - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountActiveMembersWithTx - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// CountGroupsByMemberWithTx counts the groups a user is currently in using an external transaction (left_ver IS NULL)
func (r *GroupMemberRepo) CountGroupsByMemberWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, memberPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountGroupsByMemberWithTx - count the user's groups, MemberPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey))

	var count int64
	if err := tx.Model(&modelGorm.GroupMember{}).
		Where("member_pubkey = ? AND left_ver IS NULL", memberPubkey).
		Select("COUNT(DISTINCT group_id)").
		Scan(&count).Error; err != nil {
		logger.Debugf("%s CountGroupsByMemberWithTx - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountGroupsByMemberWithTx - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// CountGroupsByMember counts the groups a user is currently in (active groups)
func (r *GroupMemberRepo) CountGroupsByMember(ctx *apicontext.ApiContext, memberPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountGroupsByMember - count the user's groups, MemberPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey))

	var count int64
	// Count the records whose left_ver is NULL (records still in the group), de-duplicated by group_id
	if err := r.db.DB.Model(&modelGorm.GroupMember{}).
		Where("member_pubkey = ? AND left_ver IS NULL", memberPubkey).
		Select("COUNT(DISTINCT group_id)").
		Scan(&count).Error; err != nil {
		logger.Debugf("%s CountGroupsByMember - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountGroupsByMember - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// BatchCountGroupsByMembersWithTx counts in batch the groups several users are currently in (using an external transaction)
// Returns map[pubkey]count; if a user has not joined any group, that pubkey is not in the map (treated as 0)
func (r *GroupMemberRepo) BatchCountGroupsByMembersWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, memberPubkeys []string) (map[string]int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchCountGroupsByMembersWithTx - batch count the user's groups, MemberCount: %d", constants.LogPrefixRepo, len(memberPubkeys))

	if len(memberPubkeys) == 0 {
		return make(map[string]int64), nil
	}

	type MemberGroupCount struct {
		MemberPubkey string `gorm:"column:member_pubkey"`
		Count        int64  `gorm:"column:count"`
	}

	var results []MemberGroupCount
	if err := tx.Model(&modelGorm.GroupMember{}).
		Select("member_pubkey, COUNT(DISTINCT group_id) as count").
		Where("member_pubkey IN ? AND left_ver IS NULL", memberPubkeys).
		Group("member_pubkey").
		Scan(&results).Error; err != nil {
		logger.Debugf("%s BatchCountGroupsByMembersWithTx - batch count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	countMap := make(map[string]int64, len(results))
	for _, r := range results {
		countMap[r.MemberPubkey] = r.Count
	}

	logger.Debugf("%s BatchCountGroupsByMembersWithTx - batch count succeeded, ResultCount: %d", constants.LogPrefixRepo, len(countMap))
	return countMap, nil
}

// getAliasRenameChanges queries the member alias change records
// fromVer: the client's current version (exclusive)
// toVer: the latest server version (inclusive)
// Returns: the list of members whose alias changed (action = ALIAS_RENAME)
func (r *GroupMemberRepo) getAliasRenameChanges(
	ctx *apicontext.ApiContext,
	groupID string,
	fromVer, toVer int64,
) ([]*MemberChangeInfo, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s getAliasRenameChanges - query alias changes, GroupID: %s, FromVer: %d, ToVer: %d",
		constants.LogPrefixRepo, groupID, fromVer, toVer)

	tableName := r.changeLogRepo.GetChangeLogTableName(groupID)

	// Uses question mark placeholders (GORM converts them to the placeholder format of the respective database), but the SQL below uses PostgreSQL-specific syntax (@> and ::jsonb), so the current implementation only works with PostgreSQL
	query := `
		WITH all_member_changes AS (
			SELECT 
				group_id,
				actor_pubkey,
				ver,
				payload,
				inserted_at
			FROM ` + tableName + `
			WHERE group_id = ?
			  AND change_type = ?
			  AND ver > ? AND ver <= ?
		),
		alias_changes AS (
			SELECT 
				group_id,
				actor_pubkey,
				ver,
				inserted_at
			FROM all_member_changes
			WHERE payload @> '{"action": "updateAlias"}'::jsonb
		),
		latest_alias_changes AS (
			SELECT 
				group_id,
				actor_pubkey,
				MAX(ver) AS max_ver
			FROM alias_changes
			GROUP BY group_id, actor_pubkey
		)
		SELECT 
			ac.group_id,
			ac.actor_pubkey,
			ac.ver,
			ac.inserted_at
		FROM alias_changes ac
		INNER JOIN latest_alias_changes lac 
			ON ac.group_id = lac.group_id
			AND ac.actor_pubkey = lac.actor_pubkey
			AND ac.ver = lac.max_ver
		ORDER BY ac.inserted_at, ac.actor_pubkey
	`

	type AliasChangeLogResult struct {
		GroupID     string `gorm:"column:group_id"`
		ActorPubkey string `gorm:"column:actor_pubkey"`
		Ver         int64  `gorm:"column:ver"`
		InsertedAt  int64  `gorm:"column:inserted_at"`
	}

	var aliasChangeLogs []AliasChangeLogResult
	if err := r.db.DB.Raw(query,
		groupID,
		constants.ChangeTypeMember,
		fromVer,
		toVer,
	).Scan(&aliasChangeLogs).Error; err != nil {
		logger.Debugf("%s getAliasRenameChanges - failed to query change_log: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	if len(aliasChangeLogs) == 0 {
		logger.Debugf("%s getAliasRenameChanges - no alias change records found", constants.LogPrefixRepo)
		return []*MemberChangeInfo{}, nil
	}

	logger.Debugf("%s getAliasRenameChanges - found %d alias change logs (after de-duplication)", constants.LogPrefixRepo, len(aliasChangeLogs))

	// Step 2: join with the group_members table through (group_id, actor_pubkey)
	// Take the record in group_members with the highest version that has not left the group yet
	memberPubkeys := make([]string, len(aliasChangeLogs))
	for i, changeLogRecord := range aliasChangeLogs {
		memberPubkeys[i] = changeLogRecord.ActorPubkey
	}

	// Query the latest records of these members in the group_members table (not left)
	var memberRecords []struct {
		MemberPubkey string  `gorm:"column:member_pubkey"`
		MaxJoinVer   int64   `gorm:"column:max_join_ver"`
		Alias        *string `gorm:"column:alias"`
		InsertedAt   int64   `gorm:"column:inserted_at"`
	}

	subQuery := r.db.DB.Table(constants.TableNameGroupMembers).
		Select("member_pubkey, MAX(join_ver) as max_join_ver").
		Where("group_id = ? AND member_pubkey IN ? AND left_ver IS NULL", groupID, memberPubkeys).
		Group("member_pubkey")

	if err := r.db.DB.Table(constants.TableNameGroupMembers+" AS gm").
		Select("gm.member_pubkey, sub.max_join_ver, gm.alias, gm.inserted_at").
		Joins("INNER JOIN (?) AS sub ON gm.member_pubkey = sub.member_pubkey AND gm.join_ver = sub.max_join_ver", subQuery).
		Where("gm.group_id = ?", groupID).
		Scan(&memberRecords).Error; err != nil {
		logger.Debugf("%s getAliasRenameChanges - failed to query group_members: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Build the MemberChangeInfo list of alias changes
	aliasRenameChanges := make([]*MemberChangeInfo, 0, len(memberRecords))

	// Build the changeLog map (used to get ver and the inserted_at of the change log)
	changeLogMap := make(map[string]*AliasChangeLogResult)
	for i := range aliasChangeLogs {
		changeLogMap[aliasChangeLogs[i].ActorPubkey] = &aliasChangeLogs[i]
	}

	for _, record := range memberRecords {
		changeLogRecord := changeLogMap[record.MemberPubkey]
		if changeLogRecord == nil {
			continue
		}

		aliasRenameChanges = append(aliasRenameChanges, &MemberChangeInfo{
			GroupID:      groupID,
			MemberPubkey: record.MemberPubkey,
			Action:       MemberActionAliasRename,
			LatestVer:    changeLogRecord.Ver,        // use the ver in change_log
			Alias:        record.Alias,               // use the latest alias in group_members
			SortID:       changeLogRecord.InsertedAt, // use the inserted_at in change_log
			Status:       "",                         // alias changes do not need the unhandled status
		})
	}

	logger.Debugf("%s getAliasRenameChanges - query succeeded, alias changes: %d", constants.LogPrefixRepo, len(aliasRenameChanges))
	return aliasRenameChanges, nil
}

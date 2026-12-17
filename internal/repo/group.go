package repo

import (
	"errors"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

type GroupRepo struct {
	db     *infra.Client
	config model.Env
}

func NewGroupRepo(
	db *infra.Client,
	config model.Env,
) *GroupRepo {
	return &GroupRepo{
		db:     db,
		config: config,
	}
}

// GetDB gets the database connection (for transactions)
func (r *GroupRepo) GetDB() *infra.Client {
	return r.db
}

// CountGroupsByOwner counts the groups owned by a user
func (r *GroupRepo) CountGroupsByOwner(ctx *apicontext.ApiContext, ownerPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRepo.CountGroupsByOwner - count, OwnerPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(ownerPubkey))

	var count int64
	if err := r.db.DB.Model(&modelGorm.Group{}).
		Where("owner_pubkey = ? AND disbanded = ?", ownerPubkey, false).
		Count(&count).Error; err != nil {
		logger.Debugf("%s GroupRepo.CountGroupsByOwner - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s GroupRepo.CountGroupsByOwner - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// CountGroupsByFounder counts the groups created by a user
func (r *GroupRepo) CountGroupsByFounder(ctx *apicontext.ApiContext, founderPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRepo.CountGroupsByFounder - count, FounderPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(founderPubkey))

	var count int64
	if err := r.db.DB.Model(&modelGorm.Group{}).
		Where("founder_pubkey = ? AND disbanded = ?", founderPubkey, false).
		Count(&count).Error; err != nil {
		logger.Debugf("%s GroupRepo.CountGroupsByFounder - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s GroupRepo.CountGroupsByFounder - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// LockOwnerWithTx takes a lock on the groups owned by ownerPubkey until tx ends (a PostgreSQL advisory lock): group
// creation and owner transfer acceptance for the same pubkey run one after the other, so the owned-group cap counted
// after this call cannot be exceeded by a concurrent request. Take it before any other lock of the transaction.
func (r *GroupRepo) LockOwnerWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, ownerPubkey string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", ownerLockPrefix+ownerPubkey).Error; err != nil {
		logger.Debugf("%s GroupRepo.LockOwnerWithTx - lock failed, OwnerPubkey: %s, err: %v", constants.LogPrefixRepo, logmask.Pubkey(ownerPubkey), log.SafeErr(err))
		return err
	}

	return nil
}

// ownerLockPrefix namespaces the advisory lock keys of LockOwnerWithTx
const ownerLockPrefix = "groups.owner:"

// CountGroupsByOwnerWithTx counts the groups owned by a user (with transaction)
func (r *GroupRepo) CountGroupsByOwnerWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, ownerPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRepo.CountGroupsByOwnerWithTx - count, OwnerPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(ownerPubkey))

	var count int64
	if err := tx.Model(&modelGorm.Group{}).
		Where("owner_pubkey = ? AND disbanded = ?", ownerPubkey, false).
		Count(&count).Error; err != nil {
		logger.Debugf("%s GroupRepo.CountGroupsByOwnerWithTx - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s GroupRepo.CountGroupsByOwnerWithTx - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// CountGroupsByFounderWithTx counts the groups created by a user (with transaction)
func (r *GroupRepo) CountGroupsByFounderWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, founderPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRepo.CountGroupsByFounderWithTx - count, FounderPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(founderPubkey))

	var count int64
	if err := tx.Model(&modelGorm.Group{}).
		Where("founder_pubkey = ? AND disbanded = ?", founderPubkey, false).
		Count(&count).Error; err != nil {
		logger.Debugf("%s GroupRepo.CountGroupsByFounderWithTx - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s GroupRepo.CountGroupsByFounderWithTx - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// ExistsByGroupID checks whether a group exists
func (r *GroupRepo) ExistsByGroupID(ctx *apicontext.ApiContext, groupID string) (bool, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s ExistsByGroupID - check whether the group exists, GroupID: %s", constants.LogPrefixRepo, groupID)

	var count int64
	if err := r.db.DB.Model(&modelGorm.Group{}).Where("group_id = ?", groupID).Count(&count).Error; err != nil {
		logger.Debugf("%s ExistsByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return false, err
	}

	exists := count > 0
	logger.Debugf("%s ExistsByGroupID - query result: %v", constants.LogPrefixRepo, exists)
	return exists, nil
}

// GetByGroupID gets the group information by group ID
func (r *GroupRepo) GetByGroupID(ctx *apicontext.ApiContext, groupID string) (*modelGorm.Group, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetByGroupID - query group, GroupID: %s", constants.LogPrefixRepo, groupID)

	var group modelGorm.Group
	if err := r.db.DB.Where("group_id = ?", groupID).First(&group).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GetByGroupID - group does not exist: %s", constants.LogPrefixRepo, groupID)
			return nil, err
		}
		logger.Debugf("%s GetByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetByGroupID - query succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return &group, nil
}

// GetByGroupIDWithTx gets the group information by group ID within a transaction
func (r *GroupRepo) GetByGroupIDWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) (*modelGorm.Group, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetByGroupIDWithTx - query group, GroupID: %s", constants.LogPrefixRepo, groupID)

	var group modelGorm.Group
	if err := tx.Where("group_id = ?", groupID).First(&group).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GetByGroupIDWithTx - group does not exist: %s", constants.LogPrefixRepo, groupID)
			return nil, err
		}
		logger.Debugf("%s GetByGroupIDWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetByGroupIDWithTx - query succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return &group, nil
}

// GetByGroupIDWithLock locks and queries the group within a transaction using SELECT FOR UPDATE
// Note: a disbanded group (disbanded = true) is treated as non-existent
func (r *GroupRepo) GetByGroupIDWithLock(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) (*modelGorm.Group, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetByGroupIDWithLock - query group with lock, GroupID: %s", constants.LogPrefixRepo, groupID)

	var group modelGorm.Group
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("group_id = ? AND disbanded = ?", groupID, false).
		First(&group).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetByGroupIDWithLock - group does not exist or is disbanded: %s", constants.LogPrefixRepo, groupID)
			return nil, xerror.GroupNotFound
		}
		logger.Debugf("%s GetByGroupIDWithLock - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetByGroupIDWithLock - locked query succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return &group, nil
}

// BatchGetByGroupIDs gets the group information in batch by a list of group IDs
func (r *GroupRepo) BatchGetByGroupIDs(ctx *apicontext.ApiContext, groupIDs []string) (map[string]*modelGorm.Group, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchGetByGroupIDs - batch query groups, Count: %d", constants.LogPrefixRepo, len(groupIDs))

	if len(groupIDs) == 0 {
		return make(map[string]*modelGorm.Group), nil
	}

	var groups []*modelGorm.Group
	if err := r.db.DB.Where("group_id IN ?", groupIDs).Find(&groups).Error; err != nil {
		logger.Debugf("%s BatchGetByGroupIDs - batch query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Convert to a map for easy lookup
	groupMap := make(map[string]*modelGorm.Group, len(groups))
	for _, group := range groups {
		groupMap[group.GroupID] = group
	}

	logger.Debugf("%s BatchGetByGroupIDs - batch query succeeded, requested: %d, found: %d", constants.LogPrefixRepo, len(groupIDs), len(groupMap))
	return groupMap, nil
}

// GetMetadataVerByGroupIDAndGenkeyVer gets the metadata version number by group ID and genkey version number
func (r *GroupRepo) GetMetadataVerByGroupIDAndGenkeyVer(ctx *apicontext.ApiContext, groupID string, genkeyVer int64) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetMetadataVerByGroupIDAndGenkeyVer - query, GroupID: %s, GenkeyVer: %d",
		constants.LogPrefixRepo, groupID, genkeyVer)

	var row modelGorm.Group
	if err := r.db.DB.
		Select("metadata_ver").
		Where("group_id = ? AND genkey_ver = ?", groupID, genkeyVer).
		Order("metadata_ver DESC").
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetMetadataVerByGroupIDAndGenkeyVer - record not found", constants.LogPrefixRepo)
			return 0, err
		}
		logger.Debugf("%s GetMetadataVerByGroupIDAndGenkeyVer - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	return row.MetadataVer, nil
}

// CreateWithTx creates a group using an external transaction
func (r *GroupRepo) CreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, group *modelGorm.Group) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateWithTx - start creating group, GroupID: %s", constants.LogPrefixRepo, group.GroupID)

	if err := tx.Create(group).Error; err != nil {
		logger.Debugf("%s CreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return fmt.Errorf("failed to create group: %w", err)
	}

	logger.Debugf("%s CreateWithTx - group created, GroupID: %s", constants.LogPrefixRepo, group.GroupID)
	return nil
}

// UpdateMetadataVerWithTx updates the group metadata version number using an external transaction
// Note: updated_at is updated automatically by the GORM callback, no need to set it manually
func (r *GroupRepo) UpdateMetadataVerWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, metadataVer int64) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateMetadataVerWithTx - update metadata version, GroupID: %s, MetadataVer: %d", constants.LogPrefixRepo, groupID, metadataVer)

	result := tx.Model(&modelGorm.Group{}).Where("group_id = ?", groupID).Update("metadata_ver", metadataVer)

	if result.Error != nil {
		logger.Debugf("%s UpdateMetadataVerWithTx - update failed: %v", constants.LogPrefixRepo, result.Error)
		return fmt.Errorf("failed to update metadata version: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		logger.Debugf("%s UpdateMetadataVerWithTx - no record found to update", constants.LogPrefixRepo)
		return fmt.Errorf("no rows affected")
	}

	logger.Debugf("%s UpdateMetadataVerWithTx - update succeeded", constants.LogPrefixRepo)
	return nil
}

// UpdateAdminListWithTx updates the group's admin list and admin version using an external transaction
func (r *GroupRepo) UpdateAdminListWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, group *modelGorm.Group) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	if group == nil || group.GroupID == "" {
		logger.Debugf("%s UpdateAdminListWithTx - invalid group information", constants.LogPrefixRepo)
		return xerror.DatabaseError
	}
	groupID := group.GroupID
	updateData := make(map[string]interface{})
	if len(group.AdminList) != 0 {
		updateData["admin_list"] = group.AdminList
	}
	if group.GenkeyVer != 0 {
		updateData["genkey_ver"] = group.GenkeyVer
	}
	if group.MetadataVer != 0 {
		updateData["metadata_ver"] = group.MetadataVer
	}
	if group.MemberVer != 0 {
		updateData["member_ver"] = group.MemberVer
	}

	logger.Debugf("%s UpdateAdminListWithTx - update admin list, GroupID: %s", constants.LogPrefixRepo, groupID)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Updates(updateData).Error; err != nil {
		logger.Debugf("%s UpdateAdminListWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return fmt.Errorf("failed to update admin list: %w", err)
	}

	logger.Debugf("%s UpdateAdminListWithTx - update succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// UpdateMemberVersionsWithTx updates the group's member, genkey and metadata version numbers using an external transaction
func (r *GroupRepo) UpdateMemberVersionsWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberVer, genkeyVer, metadataVer int64) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateMemberVersionsWithTx - update version numbers, GroupID: %s, MemberVer: %d, GenkeyVer: %d, MetadataVer: %d",
		constants.LogPrefixRepo, groupID, memberVer, genkeyVer, metadataVer)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Updates(map[string]interface{}{
			"member_ver":   memberVer,
			"genkey_ver":   genkeyVer,
			"metadata_ver": metadataVer,
		}).Error; err != nil {
		logger.Debugf("%s UpdateMemberVersionsWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return fmt.Errorf("failed to update member versions: %w", err)
	}

	logger.Debugf("%s UpdateMemberVersionsWithTx - update succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// UpdateSeedWithTx updates the group seed using an external transaction
func (r *GroupRepo) UpdateSeedWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, seed string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateSeedWithTx - update seed, GroupID: %s", constants.LogPrefixRepo, groupID)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Update("seed", seed).Error; err != nil {
		logger.Debugf("%s UpdateSeedWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s UpdateSeedWithTx - update succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// UpdateIsDisbandedWithTx updates the group IsDisbanded using an external transaction
func (r *GroupRepo) UpdateIsDisbandedWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, isDisbanded bool) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateIsDisbandedWithTx - update isDisbanded, GroupID: %s", constants.LogPrefixRepo, groupID)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Update("disbanded", isDisbanded).Error; err != nil {
		logger.Debugf("%s UpdateIsDisbandedWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s UpdateIsDisbandedWithTx - update succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// UpdateUnhandledWithTx updates the group Unhandled status using an external transaction
func (r *GroupRepo) UpdateUnhandledWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, unhandled bool) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateUnhandledWithTx - update unhandled, GroupID: %s, Unhandled: %v", constants.LogPrefixRepo, groupID, unhandled)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Update("unhandled", unhandled).Error; err != nil {
		logger.Debugf("%s UpdateUnhandledWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s UpdateUnhandledWithTx - update succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// GetGroupIDsByOwnerPubkey gets the list of group IDs by owner pubkey
func (r *GroupRepo) GetGroupIDsByOwnerPubkey(ctx *apicontext.ApiContext, ownerPubkey string) ([]string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGroupIDsByOwnerPubkey - query, OwnerPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(ownerPubkey))

	var groupIDs []string
	if err := r.db.DB.Model(&modelGorm.Group{}).
		Where("owner_pubkey = ?", ownerPubkey).
		Pluck("group_id", &groupIDs).Error; err != nil {
		logger.Debugf("%s GetGroupIDsByOwnerPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetGroupIDsByOwnerPubkey - query succeeded, Count: %d", constants.LogPrefixRepo, len(groupIDs))
	return groupIDs, nil
}

// UpdateDisbandedWithTx updates the group's disband status and version numbers using an external transaction
func (r *GroupRepo) UpdateDisbandedWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberVer, genkeyVer, metadataVer int64) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateDisbandedWithTx - update disband status, GroupID: %s, MemberVer: %d, GenkeyVer: %d, MetadataVer: %d",
		constants.LogPrefixRepo, groupID, memberVer, genkeyVer, metadataVer)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Updates(map[string]interface{}{
			"disbanded":    true,
			"member_ver":   memberVer,
			"genkey_ver":   genkeyVer,
			"metadata_ver": metadataVer,
		}).Error; err != nil {
		logger.Debugf("%s UpdateDisbandedWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return fmt.Errorf("failed to update disbanded status: %w", err)
	}

	logger.Debugf("%s UpdateDisbandedWithTx - update succeeded, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// UpdateOwnerPubkeyAndVersionsWithTx updates the group's owner and version numbers using an external transaction
func (r *GroupRepo) UpdateOwnerPubkeyAndVersionsWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, ownerPubkey string, memberVer, genkeyVer, metadataVer int64) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateOwnerPubkeyAndVersionsWithTx - Update owner and versions, GroupID: %s, NewOwner: %s, MemberVer: %d, GenkeyVer: %d, MetadataVer: %d",
		constants.LogPrefixRepo, groupID, logmask.Pubkey(ownerPubkey), memberVer, genkeyVer, metadataVer)

	if err := tx.Model(&modelGorm.Group{}).
		Where("group_id = ?", groupID).
		Updates(map[string]interface{}{
			"owner_pubkey": ownerPubkey,
			"member_ver":   memberVer,
			"genkey_ver":   genkeyVer,
			"metadata_ver": metadataVer,
		}).Error; err != nil {
		logger.Debugf("%s UpdateOwnerPubkeyAndVersionsWithTx - Update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return fmt.Errorf("failed to update owner and versions: %w", err)
	}

	logger.Debugf("%s UpdateOwnerPubkeyAndVersionsWithTx - Update successful, GroupID: %s", constants.LogPrefixRepo, groupID)
	return nil
}

// GetUnhandledStatus queries the unhandled status of a group
// Used to determine whether the members of the group need to be marked "unhandled" (the genkey needs updating)
func (r *GroupRepo) GetUnhandledStatus(ctx *apicontext.ApiContext, groupID string) (bool, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetUnhandledStatus - query group unhandled status, GroupID: %s", constants.LogPrefixRepo, groupID)

	var group modelGorm.Group
	if err := r.db.DB.Select("unhandled").Where("group_id = ?", groupID).First(&group).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetUnhandledStatus - group does not exist, GroupID: %s", constants.LogPrefixRepo, groupID)
			return false, nil
		}
		logger.Debugf("%s GetUnhandledStatus - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return false, err
	}

	logger.Debugf("%s GetUnhandledStatus - query succeeded, GroupID: %s, Unhandled: %v", constants.LogPrefixRepo, groupID, group.Unhandled)
	return group.Unhandled, nil
}

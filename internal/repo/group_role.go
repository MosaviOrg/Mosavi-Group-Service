package repo

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"gorm.io/gorm"
)

type GroupRoleRepo struct {
	db *infra.Client
}

func NewGroupRoleRepo(db *infra.Client) *GroupRoleRepo {
	return &GroupRoleRepo{db: db}
}

// CreateRoleDef creates a role definition (with transaction)
func (r *GroupRoleRepo) CreateRoleDef(ctx *apicontext.ApiContext, roleDef *modelGorm.RoleDef) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.CreateRoleDef - start, RoleID: %d", constants.LogPrefixRepo, roleDef.RoleID)

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(roleDef).Error; err != nil {
			logger.Debugf("%s GroupRoleRepo.CreateRoleDef - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})

	if err != nil {
		return err
	}

	logger.Debugf("%s GroupRoleRepo.CreateRoleDef - succeeded, ID: %d", constants.LogPrefixRepo, roleDef.ID)
	return nil
}

// GetRoleDefByID gets the role definition by role ID
func (r *GroupRoleRepo) GetRoleDefByID(ctx *apicontext.ApiContext, roleID int) (*modelGorm.RoleDef, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.GetRoleDefByID - query, RoleID: %d", constants.LogPrefixRepo, roleID)

	var roleDef modelGorm.RoleDef
	if err := r.db.DB.Where("role_id = ?", roleID).First(&roleDef).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupRoleRepo.GetRoleDefByID - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupRoleRepo.GetRoleDefByID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &roleDef, nil
}

// GetAllRoleDefs gets all role definitions
func (r *GroupRoleRepo) GetAllRoleDefs(ctx *apicontext.ApiContext) ([]*modelGorm.RoleDef, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.GetAllRoleDefs - query", constants.LogPrefixRepo)

	var roleDefs []*modelGorm.RoleDef
	if err := r.db.DB.Order("priority ASC").Find(&roleDefs).Error; err != nil {
		logger.Debugf("%s GroupRoleRepo.GetAllRoleDefs - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupRoleRepo.GetAllRoleDefs - query succeeded, Count: %d", constants.LogPrefixRepo, len(roleDefs))
	return roleDefs, nil
}

// GetGroupRolesByGroupID gets all roles by group ID
func (r *GroupRoleRepo) GetGroupRolesByGroupID(ctx *apicontext.ApiContext, groupID string) ([]*modelGorm.GroupRole, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.GetGroupRolesByGroupID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var groupRoles []*modelGorm.GroupRole
	if err := r.db.DB.Where("group_id = ?", groupID).Find(&groupRoles).Error; err != nil {
		logger.Debugf("%s GroupRoleRepo.GetGroupRolesByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupRoleRepo.GetGroupRolesByGroupID - query succeeded, Count: %d", constants.LogPrefixRepo, len(groupRoles))
	return groupRoles, nil
}

// GetGroupRoleByGroupIDAndMemberPubkey gets the role by group ID and member public key
func (r *GroupRoleRepo) GetGroupRoleByGroupIDAndMemberPubkey(ctx *apicontext.ApiContext, groupID, memberPubkey string) (*modelGorm.GroupRole, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey - query, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var groupRole modelGorm.GroupRole
	if err := r.db.DB.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).First(&groupRole).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &groupRole, nil
}

// UpdateGroupRole updates a group role (with transaction)
func (r *GroupRoleRepo) UpdateGroupRole(ctx *apicontext.ApiContext, groupRole *modelGorm.GroupRole) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.UpdateGroupRole - start, ID: %d", constants.LogPrefixRepo, groupRole.ID)

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(groupRole).Error; err != nil {
			logger.Debugf("%s GroupRoleRepo.UpdateGroupRole - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})

	if err != nil {
		return err
	}

	logger.Debugf("%s GroupRoleRepo.UpdateGroupRole - succeeded", constants.LogPrefixRepo)
	return nil
}

// DeleteGroupRole deletes a group role (with transaction)
func (r *GroupRoleRepo) DeleteGroupRole(ctx *apicontext.ApiContext, groupID, memberPubkey string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.DeleteGroupRole - start, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).Delete(&modelGorm.GroupRole{}).Error; err != nil {
			logger.Debugf("%s GroupRoleRepo.DeleteGroupRole - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})

	if err != nil {
		return err
	}

	logger.Debugf("%s GroupRoleRepo.DeleteGroupRole - succeeded", constants.LogPrefixRepo)
	return nil
}

// GetMembersByRoleID gets all members by role ID
func (r *GroupRoleRepo) GetMembersByRoleID(ctx *apicontext.ApiContext, groupID string, roleID int) ([]*modelGorm.GroupRole, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupRoleRepo.GetMembersByRoleID - query, GroupID: %s, RoleID: %d", constants.LogPrefixRepo, groupID, roleID)

	var groupRoles []*modelGorm.GroupRole
	if err := r.db.DB.Where("group_id = ? AND role_id = ?", groupID, roleID).Find(&groupRoles).Error; err != nil {
		logger.Debugf("%s GroupRoleRepo.GetMembersByRoleID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupRoleRepo.GetMembersByRoleID - query succeeded, Count: %d", constants.LogPrefixRepo, len(groupRoles))
	return groupRoles, nil
}

// CreateWithTx creates a group role using an external transaction
func (r *GroupRoleRepo) CreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, role *modelGorm.GroupRole) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateWithTx - create group role, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, role.GroupID, logmask.Pubkey(role.MemberPubkey))

	if err := tx.Create(role).Error; err != nil {
		logger.Debugf("%s CreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// DeleteByMemberPubkeysWithTx deletes the roles of the specified members in batch using an external transaction
func (r *GroupRoleRepo) DeleteByMemberPubkeysWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, memberPubkeys []string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s DeleteByMemberPubkeysWithTx - batch delete group roles, GroupID: %s, MemberCount: %d", constants.LogPrefixRepo, groupID, len(memberPubkeys))

	if len(memberPubkeys) == 0 {
		logger.Debugf("%s DeleteByMemberPubkeysWithTx - no members to delete", constants.LogPrefixRepo)
		return nil
	}

	if err := tx.Where("group_id = ? AND member_pubkey IN ?", groupID, memberPubkeys).Delete(&modelGorm.GroupRole{}).Error; err != nil {
		logger.Debugf("%s DeleteByMemberPubkeysWithTx - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s DeleteByMemberPubkeysWithTx - delete succeeded", constants.LogPrefixRepo)
	return nil
}

// GetGroupIDsByRoleAndMemberPubkey gets the list of group IDs by member public key and role
func (r *GroupRoleRepo) GetGroupIDsByRoleAndMemberPubkey(ctx *apicontext.ApiContext, memberPubkey string, roleID int) ([]string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGroupIDsByRoleAndMemberPubkey - query, MemberPubkey: %s, RoleID: %d", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey), roleID)

	var groupIDs []string
	if err := r.db.DB.Model(&modelGorm.GroupRole{}).
		Where("member_pubkey = ? AND role_id = ?", memberPubkey, roleID).
		Pluck("group_id", &groupIDs).Error; err != nil {
		logger.Debugf("%s GetGroupIDsByRoleAndMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetGroupIDsByRoleAndMemberPubkey - query succeeded, Count: %d", constants.LogPrefixRepo, len(groupIDs))
	return groupIDs, nil
}

// CountByMemberPubkeyAndRole counts the groups where the user has the given role
func (r *GroupRoleRepo) CountByMemberPubkeyAndRole(ctx *apicontext.ApiContext, memberPubkey string, roleID int) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountByMemberPubkeyAndRole - count the user's role, MemberPubkey: %s, RoleID: %d", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey), roleID)

	var count int64
	if err := r.db.DB.Model(&modelGorm.GroupRole{}).
		Where("member_pubkey = ? AND role_id = ?", memberPubkey, roleID).
		Count(&count).Error; err != nil {
		logger.Debugf("%s CountByMemberPubkeyAndRole - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountByMemberPubkeyAndRole - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// CountByMemberPubkeyAndRoleWithTx counts the groups where the user has the given role using an external transaction
func (r *GroupRoleRepo) CountByMemberPubkeyAndRoleWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, memberPubkey string, roleID int) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountByMemberPubkeyAndRoleWithTx - count the user's role, MemberPubkey: %s, RoleID: %d", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey), roleID)

	var count int64
	if err := tx.Model(&modelGorm.GroupRole{}).
		Where("member_pubkey = ? AND role_id = ?", memberPubkey, roleID).
		Count(&count).Error; err != nil {
		logger.Debugf("%s CountByMemberPubkeyAndRoleWithTx - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountByMemberPubkeyAndRoleWithTx - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// DeleteAdminRolesByGroupIDWithTx deletes all admin roles of the given group using an external transaction
func (r *GroupRoleRepo) DeleteAdminRolesByGroupIDWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s DeleteAdminRolesByGroupIDWithTx - delete group admin roles, GroupID: %s", constants.LogPrefixRepo, groupID)

	if err := tx.Where("group_id = ? AND role_id = ?", groupID, constants.RoleAdmin).Delete(&modelGorm.GroupRole{}).Error; err != nil {
		logger.Debugf("%s DeleteAdminRolesByGroupIDWithTx - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s DeleteAdminRolesByGroupIDWithTx - delete succeeded", constants.LogPrefixRepo)
	return nil
}

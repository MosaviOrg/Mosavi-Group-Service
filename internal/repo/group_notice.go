package repo

import (
	"errors"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

type GroupNoticeRepo struct {
	db *infra.Client
}

// NewGroupNoticeRepo creates the group notice repo.
func NewGroupNoticeRepo(db *infra.Client) *GroupNoticeRepo {
	return &GroupNoticeRepo{db: db}
}

// ListByUserBefore queries the notices created before enteredAt and not soft deleted.
// The ordering is fixed to created_at DESC, id DESC, so the order is stable for notices within the same millisecond.
func (r *GroupNoticeRepo) ListByUserBefore(ctx *apicontext.ApiContext, pubkey string, enteredAt int64, limit int) ([]*modelGorm.GroupNotice, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var notices []*modelGorm.GroupNotice
	if err := r.db.DB.
		Where("user_pubkey = ? AND deleted_at IS NULL AND created_at <= ?", pubkey, enteredAt).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&notices).Error; err != nil {
		logger.Debugf("%s GroupNoticeRepo.ListByUserBefore - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return notices, nil
}

// GetByNoticeID queries a notice by its business NoticeID.
// Mainly used to look up the internal auto-increment ID from last_read_notice_id.
func (r *GroupNoticeRepo) GetByNoticeID(ctx *apicontext.ApiContext, noticeID string) (*modelGorm.GroupNotice, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var notice modelGorm.GroupNotice
	if err := r.db.DB.Where("notice_id = ?", noticeID).First(&notice).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		logger.Debugf("%s GroupNoticeRepo.GetByNoticeID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &notice, nil
}

// GetReadStatus queries the user's current read watermark.
func (r *GroupNoticeRepo) GetReadStatus(ctx *apicontext.ApiContext, pubkey string) (*modelGorm.GroupNoticeReadStatus, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var status modelGorm.GroupNoticeReadStatus
	if err := r.db.DB.Where("user_pubkey = ?", pubkey).First(&status).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		logger.Debugf("%s GroupNoticeRepo.GetReadStatus - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &status, nil
}

// GetReadStatusWithLock reads the watermark with a lock within a transaction.
// This prevents concurrent requests from overwriting each other and making the watermark go backwards.
func (r *GroupNoticeRepo) GetReadStatusWithLock(ctx *apicontext.ApiContext, tx *gorm.DB, pubkey string) (*modelGorm.GroupNoticeReadStatus, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var status modelGorm.GroupNoticeReadStatus
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_pubkey = ?", pubkey).First(&status).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		logger.Debugf("%s GroupNoticeRepo.GetReadStatusWithLock - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &status, nil
}

// UpsertReadStatusWithTx creates or updates the watermark within a transaction.
// The caller is responsible for first deciding whether the new watermark should overwrite the old value.
func (r *GroupNoticeRepo) UpsertReadStatusWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, status *modelGorm.GroupNoticeReadStatus) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	if status == nil {
		return nil
	}

	if status.ID == 0 {
		if err := tx.Create(status).Error; err != nil {
			logger.Debugf("%s GroupNoticeRepo.UpsertReadStatusWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	}

	if err := tx.Model(&modelGorm.GroupNoticeReadStatus{}).
		Where("id = ?", status.ID).
		Updates(map[string]interface{}{
			"last_read_notice_id": status.LastReadNoticeID,
			"last_read_at":        status.LastReadAt,
		}).Error; err != nil {
		logger.Debugf("%s GroupNoticeRepo.UpsertReadStatusWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// SoftDeleteByNoticeIDs soft deletes the given list of notice_id.
// The deletion scope is strictly limited to the current user's own notices.
func (r *GroupNoticeRepo) SoftDeleteByNoticeIDs(ctx *apicontext.ApiContext, pubkey string, noticeIDs []string, deletedAt int64) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	result := r.db.DB.Model(&modelGorm.GroupNotice{}).
		Where("user_pubkey = ? AND notice_id IN ? AND deleted_at IS NULL", pubkey, noticeIDs).
		UpdateColumns(map[string]interface{}{
			"deleted_at": deletedAt,
			"updated_at": deletedAt,
		})
	if result.Error != nil {
		logger.Debugf("%s GroupNoticeRepo.SoftDeleteByNoticeIDs - delete failed: %v", constants.LogPrefixRepo, result.Error)
		return 0, result.Error
	}

	return result.RowsAffected, nil
}

// SoftDeleteAllByUser soft deletes all notices of the current user.
func (r *GroupNoticeRepo) SoftDeleteAllByUser(ctx *apicontext.ApiContext, pubkey string, deletedAt int64) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	result := r.db.DB.Model(&modelGorm.GroupNotice{}).
		Where("user_pubkey = ? AND deleted_at IS NULL", pubkey).
		UpdateColumns(map[string]interface{}{
			"deleted_at": deletedAt,
			"updated_at": deletedAt,
		})
	if result.Error != nil {
		logger.Debugf("%s GroupNoticeRepo.SoftDeleteAllByUser - delete failed: %v", constants.LogPrefixRepo, result.Error)
		return 0, result.Error
	}

	return result.RowsAffected, nil
}

// BatchCreateWithTx inserts notices in batch within a transaction.
// Currently mainly used to create the notices of both parties at once when a group owner transfer is requested.
func (r *GroupNoticeRepo) BatchCreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, notices []modelGorm.GroupNotice) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	if len(notices) == 0 {
		return nil
	}
	if err := tx.Create(&notices).Error; err != nil {
		logger.Debugf("%s GroupNoticeRepo.BatchCreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}
	return nil
}

// UpdateOwnerTransferStatusByTransferIDWithTx updates the status of owner_transfer notices.
// Only status_info is changed here, no new notice record is created.
func (r *GroupNoticeRepo) UpdateOwnerTransferStatusByTransferIDWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	transferID string,
	statusInfo datatypes.JSON,
	updatedAt int64,
) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	// UpdateColumns sets SkipHooks=true internally and skips the timestamp:before_update callback, to avoid assigning updated_at twice (SQLSTATE 42601)
	if err := tx.Model(&modelGorm.GroupNotice{}).
		Where("notice_type = ? AND content->>'transfer_id' = ?", constants.GroupNoticeTypeOwnerTransfer, transferID).
		UpdateColumns(map[string]interface{}{
			"status_info": statusInfo,
			"updated_at":  updatedAt,
		}).Error; err != nil {
		logger.Debugf("%s GroupNoticeRepo.UpdateOwnerTransferStatusByTransferIDWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// UpdateOwnerTransferStatusByTransferID updates the status of owner_transfer notices (non-transactional version).
// For non-transactional scenarios such as scheduled tasks.
func (r *GroupNoticeRepo) UpdateOwnerTransferStatusByTransferID(
	ctx *apicontext.ApiContext,
	transferID string,
	statusInfo datatypes.JSON,
	updatedAt int64,
) error {
	return r.UpdateOwnerTransferStatusByTransferIDWithTx(ctx, r.db.DB, transferID, statusInfo, updatedAt)
}

// TrimUserNoticesWithTx marks old notices beyond the limit as soft deleted.
// This way each user keeps only the latest maxCount undeleted notices at any time.
func (r *GroupNoticeRepo) TrimUserNoticesWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, pubkey string, maxCount int, deletedAt int64) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	if maxCount <= 0 {
		return nil
	}

	sql := `
WITH ranked_notices AS (
    SELECT id,
           ROW_NUMBER() OVER (PARTITION BY user_pubkey ORDER BY created_at DESC, id DESC) AS rn
    FROM group_notices
    WHERE user_pubkey = ? AND deleted_at IS NULL
)
UPDATE group_notices
SET deleted_at = ?, updated_at = ?
WHERE id IN (
    SELECT id FROM ranked_notices WHERE rn > ?
)`

	if err := tx.Exec(sql, pubkey, deletedAt, deletedAt, maxCount).Error; err != nil {
		logger.Debugf("%s GroupNoticeRepo.TrimUserNoticesWithTx - cleanup failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

package repo

import (
	"errors"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"gorm.io/gorm"
)

type GroupOwnerRepo struct {
	db *infra.Client
}

func NewGroupOwnerRepo(db *infra.Client) *GroupOwnerRepo {
	return &GroupOwnerRepo{db: db}
}

// CreateTransfer creates an owner transfer record (with transaction)
func (r *GroupOwnerRepo) CreateTransfer(ctx *apicontext.ApiContext, transfer *modelGorm.GroupOwnerTransfer) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.CreateTransfer - start, GroupID: %s", constants.LogPrefixRepo, transfer.GroupID)

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(transfer).Error; err != nil {
			logger.Debugf("%s GroupOwnerRepo.CreateTransfer - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})

	if err != nil {
		return err
	}

	logger.Debugf("%s GroupOwnerRepo.CreateTransfer - succeeded, TransferID: %s", constants.LogPrefixRepo, transfer.TransferID)
	return nil
}

// CreateTransferWithTx creates an owner transfer record using an external transaction
func (r *GroupOwnerRepo) CreateTransferWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, transfer *modelGorm.GroupOwnerTransfer) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.CreateTransferWithTx - start, GroupID: %s", constants.LogPrefixRepo, transfer.GroupID)

	if err := tx.Create(transfer).Error; err != nil {
		logger.Debugf("%s GroupOwnerRepo.CreateTransferWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupOwnerRepo.CreateTransferWithTx - succeeded, TransferID: %s", constants.LogPrefixRepo, transfer.TransferID)
	return nil
}

// GetTransferByID gets the transfer record by transfer ID
func (r *GroupOwnerRepo) GetTransferByID(ctx *apicontext.ApiContext, transferID string) (*modelGorm.GroupOwnerTransfer, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.GetTransferByID - query, TransferID: %s", constants.LogPrefixRepo, transferID)

	var transfer modelGorm.GroupOwnerTransfer
	if err := r.db.DB.Where("transfer_id = ?", transferID).First(&transfer).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GroupOwnerRepo.GetTransferByID - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupOwnerRepo.GetTransferByID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &transfer, nil
}

// GetPendingTransfersByGroupID gets the pending transfer records of a group
func (r *GroupOwnerRepo) GetPendingTransfersByGroupID(ctx *apicontext.ApiContext, groupID string) ([]*modelGorm.GroupOwnerTransfer, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.GetPendingTransfersByGroupID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var transfers []*modelGorm.GroupOwnerTransfer
	if err := r.db.DB.Where("group_id = ? AND status = ?", groupID, constants.TransferStatusPending).Find(&transfers).Error; err != nil {
		logger.Debugf("%s GroupOwnerRepo.GetPendingTransfersByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupOwnerRepo.GetPendingTransfersByGroupID - query succeeded, Count: %d", constants.LogPrefixRepo, len(transfers))
	return transfers, nil
}

// GetActiveTransfersByPubkey gets the pending transfer records that relate to the current user and are still valid.
// Mainly serves the re-push when a websocket connection is established.
// The query conditions contain 3 layers of constraints:
// 1. The current user is the transferor or the transferee.
// 2. The status is still legacy requested.
// 3. expires_at is empty, or still greater than the current time.
func (r *GroupOwnerRepo) GetActiveTransfersByPubkey(ctx *apicontext.ApiContext, pubkey string, now int64) ([]*modelGorm.GroupOwnerTransfer, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.GetActiveTransfersByPubkey - query, Pubkey: %s, Now: %d", constants.LogPrefixRepo, logmask.Pubkey(pubkey), now)

	var transfers []*modelGorm.GroupOwnerTransfer
	if err := r.db.DB.
		Where("status = ?", constants.TransferStatusPending).
		Where("(from_owner_pubkey = ? OR to_owner_pubkey = ?)", pubkey, pubkey).
		Where("(expires_at IS NULL OR expires_at > ?)", now).
		Order("requested_at DESC").
		Find(&transfers).Error; err != nil {
		logger.Debugf("%s GroupOwnerRepo.GetActiveTransfersByPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupOwnerRepo.GetActiveTransfersByPubkey - query succeeded, Count: %d", constants.LogPrefixRepo, len(transfers))
	return transfers, nil
}

// UpdateTransferStatusWithTx updates the transfer status using an external transaction
// transfer only needs the fields to update to be set, the other fields are ignored
func (r *GroupOwnerRepo) UpdateTransferStatusWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, transfer *modelGorm.GroupOwnerTransfer) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateTransferStatusWithTx - Start, TransferID: %s, Status: %s", constants.LogPrefixRepo, transfer.TransferID, transfer.Status)

	// Build updates map with only non-nil fields
	updates := map[string]interface{}{
		"status": transfer.Status,
	}

	if transfer.AcceptedAt != nil {
		updates["accepted_at"] = transfer.AcceptedAt
	}
	if transfer.RejectedAt != nil {
		updates["rejected_at"] = transfer.RejectedAt
	}
	if transfer.CanceledAt != nil {
		updates["canceled_at"] = transfer.CanceledAt
	}
	if transfer.AcceptTraceID != nil {
		updates["accept_trace_id"] = transfer.AcceptTraceID
	}
	if transfer.RejectTraceID != nil {
		updates["reject_trace_id"] = transfer.RejectTraceID
	}

	if err := tx.Model(&modelGorm.GroupOwnerTransfer{}).
		Where("transfer_id = ?", transfer.TransferID).
		Updates(updates).Error; err != nil {
		logger.Debugf("%s UpdateTransferStatusWithTx - Update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s UpdateTransferStatusWithTx - Update successful", constants.LogPrefixRepo)
	return nil
}

// UpdatePendingTransferStatus is a conditional update without a transaction (only pending -> target status)
// Returns (whether actually updated, error)
func (r *GroupOwnerRepo) UpdatePendingTransferStatus(ctx *apicontext.ApiContext, transfer *modelGorm.GroupOwnerTransfer) (bool, error) {
	return r.UpdatePendingTransferStatusWithTx(ctx, r.db.DB, transfer)
}

// UpdatePendingTransferStatusWithTx updates only transfer records in the pending status (atomic conditional update)
// Returns (whether actually updated, error)
func (r *GroupOwnerRepo) UpdatePendingTransferStatusWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, transfer *modelGorm.GroupOwnerTransfer) (bool, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdatePendingTransferStatusWithTx - Start, TransferID: %s, Status: %s", constants.LogPrefixRepo, transfer.TransferID, transfer.Status)

	result := tx.Model(&modelGorm.GroupOwnerTransfer{}).
		Where("transfer_id = ? AND status = ?", transfer.TransferID, constants.TransferStatusPending).
		Update("status", transfer.Status)
	if result.Error != nil {
		logger.Debugf("%s UpdatePendingTransferStatusWithTx - Update failed: %v", constants.LogPrefixRepo, result.Error)
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		logger.Debugf("%s UpdatePendingTransferStatusWithTx - No pending transfer found, TransferID: %s (already processed)",
			constants.LogPrefixRepo, transfer.TransferID)
		return false, nil
	}

	logger.Debugf("%s UpdatePendingTransferStatusWithTx - Update successful, RowsAffected: %d", constants.LogPrefixRepo, result.RowsAffected)
	return true, nil
}

// CreateHistoryWithTx creates an owner history record using an external transaction
func (r *GroupOwnerRepo) CreateHistoryWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, history *modelGorm.GroupOwnerHistory) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateHistoryWithTx - create owner history, GroupID: %s, OwnerPubkey: %s", constants.LogPrefixRepo, history.GroupID, logmask.Pubkey(history.OwnerPubkey))

	if err := tx.Create(history).Error; err != nil {
		logger.Debugf("%s CreateHistoryWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// GetOwnerHistoryByGroupID gets the owner history of a group
func (r *GroupOwnerRepo) GetOwnerHistoryByGroupID(ctx *apicontext.ApiContext, groupID string) ([]*modelGorm.GroupOwnerHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.GetOwnerHistoryByGroupID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var histories []*modelGorm.GroupOwnerHistory
	if err := r.db.DB.Where("group_id = ?", groupID).Order("ver ASC").Find(&histories).Error; err != nil {
		logger.Debugf("%s GroupOwnerRepo.GetOwnerHistoryByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupOwnerRepo.GetOwnerHistoryByGroupID - query succeeded, Count: %d", constants.LogPrefixRepo, len(histories))
	return histories, nil
}

// UpdateExpiredPendingTransfers atomically updates expired pending records to expired and returns the records actually updated.
// Uses UPDATE...RETURNING to make sure pushes are sent only for rows that were updated successfully, avoiding wrong pushes under concurrency.
func (r *GroupOwnerRepo) UpdateExpiredPendingTransfers(ctx *apicontext.ApiContext, nowMs int64) ([]*modelGorm.GroupOwnerTransfer, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.UpdateExpiredPendingTransfers - start, nowMs: %d", constants.LogPrefixRepo, nowMs)

	var updated []*modelGorm.GroupOwnerTransfer
	err := r.db.DB.Raw(
		"UPDATE "+constants.TableNameGroupOwnerTransfers+" SET status = ? WHERE status = ? AND expires_at IS NOT NULL AND expires_at < ? RETURNING *",
		constants.TransferStatusExpired,
		constants.TransferStatusPending,
		nowMs,
	).Scan(&updated).Error
	if err != nil {
		logger.Debugf("%s GroupOwnerRepo.UpdateExpiredPendingTransfers - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupOwnerRepo.UpdateExpiredPendingTransfers - updated %d records successfully", constants.LogPrefixRepo, len(updated))
	return updated, nil
}

// GetCurrentOwner gets the current owner (the record with the highest version number)
func (r *GroupOwnerRepo) GetCurrentOwner(ctx *apicontext.ApiContext, groupID string) (*modelGorm.GroupOwnerHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupOwnerRepo.GetCurrentOwner - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var history modelGorm.GroupOwnerHistory
	if err := r.db.DB.Where("group_id = ?", groupID).Order("ver DESC").First(&history).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupOwnerRepo.GetCurrentOwner - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupOwnerRepo.GetCurrentOwner - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &history, nil
}

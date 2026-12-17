package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
)

type ownerTransferNoticeContent struct {
	TransferID      string `json:"transfer_id"`
	FromOwnerPubkey string `json:"from_owner_pubkey"`
	ToOwnerPubkey   string `json:"to_owner_pubkey"`
}

// ownerTransferNoticeStatusInfo is the minimal persisted structure of the owner_transfer notice status.
// Currently it stores only the status value and the status update time.
type ownerTransferNoticeStatusInfo struct {
	Status          string `json:"status"`
	StatusUpdatedAt int64  `json:"status_updated_at"`
}

// GroupNoticeService is responsible for 3 things.
// 1. The group notice HTTP endpoints.
// 2. The linkage between group owner transfers and the group notice table.
// 3. The re-push of applyOwner / groupNotification after a websocket connection is established.
type GroupNoticeService struct {
	config            model.Env
	groupNoticeRepo   *repo.GroupNoticeRepo
	groupOwnerRepo    *repo.GroupOwnerRepo
	switchboardClient *SwitchboardClient
	txManager         *infra.TransactionManager
}

func NewGroupNoticeService(
	config model.Env,
	groupNoticeRepo *repo.GroupNoticeRepo,
	groupOwnerRepo *repo.GroupOwnerRepo,
	switchboardClient *SwitchboardClient,
	txManager *infra.TransactionManager,
) *GroupNoticeService {
	return &GroupNoticeService{
		config:            config,
		groupNoticeRepo:   groupNoticeRepo,
		groupOwnerRepo:    groupOwnerRepo,
		switchboardClient: switchboardClient,
		txManager:         txManager,
	}
}

// GetGroupNotices gets the group notice list and advances the read watermark.
// unreadCount counts only notices before enteredAt, to avoid wrongly marking notices created after the page was opened as read.
func (s *GroupNoticeService) GetGroupNotices(apiCtx *apicontext.ApiContext) (res.GetGroupNoticesResponseData, error) {
	subCtx := apiCtx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var response res.GetGroupNoticesResponseData
	pubkey := apiCtx.GetPubkey()
	if pubkey == "" {
		return response, xerror.MissingPubkeyError
	}

	enteredAt := time.Now().UnixMilli()
	notices, err := s.groupNoticeRepo.ListByUserBefore(subCtx, pubkey, enteredAt, constants.GroupNoticeMaxPerUser)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.GetGroupNotices - list notices failed, pubkey:%s, enteredAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, log.SafeErr(err))
		return response, err
	}

	readStatus, err := s.groupNoticeRepo.GetReadStatus(subCtx, pubkey)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.GetGroupNotices - get read status failed, pubkey:%s, enteredAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, log.SafeErr(err))
		return response, err
	}

	lastReadRowID, err := s.resolveReadRowID(subCtx, readStatus)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.GetGroupNotices - resolve read row id failed, pubkey:%s, enteredAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, log.SafeErr(err))
		return response, err
	}

	// The server judges the unread count internally but does not return isRead for each notice.
	items := make([]res.GroupNoticeItem, 0, len(notices))
	var unreadCount int64
	for _, notice := range notices {
		if notice == nil {
			continue
		}
		item, err := buildGroupNoticeResponseItem(notice)
		if err != nil {
			logger.Warnf("%s GroupNoticeService.GetGroupNotices - skip invalid notice, noticeID:%s, err:%v",
				constants.LogPrefixService, notice.NoticeID, log.SafeErr(err))
			continue
		}
		if isNoticeUnread(notice, readStatus, lastReadRowID) {
			unreadCount++
		}
		items = append(items, item)
	}

	response = res.GetGroupNoticesResponseData{
		EnteredAt:   enteredAt,
		UnreadCount: unreadCount,
		HasUnread:   unreadCount > 0,
		Notices:     items,
	}

	if err := s.advanceReadWatermark(subCtx, pubkey, enteredAt, notices); err != nil {
		logger.Debugf("%s GroupNoticeService.GetGroupNotices - advance read watermark failed, pubkey:%s, enteredAt:%d, noticeCount:%d, unreadCount:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, len(notices), unreadCount, log.SafeErr(err))
		return response, err
	}
	if err := s.PushGroupNotificationSnapshot(apiCtx, pubkey); err != nil {
		logger.Warnf("%s GroupNoticeService.GetGroupNotices - push group notification snapshot failed, pubkey:%s, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), log.SafeErr(err))
	}

	logger.Debugf("%s GroupNoticeService.GetGroupNotices - notices fetched, pubkey:%s, enteredAt:%d, dbCount:%d, responseCount:%d, unreadCount:%d, hasUnread:%t",
		constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, len(notices), len(items), unreadCount, unreadCount > 0)

	return response, nil
}

// RemoveGroupNotices deletes group notices.
// An empty NoticeIDs means clearing all notices of the current user.
func (s *GroupNoticeService) RemoveGroupNotices(apiCtx *apicontext.ApiContext, params req.RemoveGroupNoticesParams) (res.RemoveGroupNoticesResponseData, error) {
	subCtx := apiCtx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	pubkey := apiCtx.GetPubkey()
	if pubkey == "" {
		return res.RemoveGroupNoticesResponseData{}, xerror.MissingPubkeyError
	}

	logger.Debugf(
		"%s GroupNoticeService.RemoveGroupNotices - delete request received, pubkey:%s, noticeIDs:%v",
		constants.LogPrefixService,
		logmask.Pubkey(pubkey),
		params.NoticeIDs,
	)

	now := time.Now().UnixMilli()
	var (
		deletedCount int64
		err          error
	)
	if len(params.NoticeIDs) == 0 {
		deletedCount, err = s.groupNoticeRepo.SoftDeleteAllByUser(subCtx, pubkey, now)
	} else {
		deletedCount, err = s.groupNoticeRepo.SoftDeleteByNoticeIDs(subCtx, pubkey, params.NoticeIDs, now)
	}
	if err != nil {
		logger.Debugf("%s GroupNoticeService.RemoveGroupNotices - delete notices failed, pubkey:%s, deleteAll:%t, requestedCount:%d, deletedAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), len(params.NoticeIDs) == 0, len(params.NoticeIDs), now, log.SafeErr(err))
		return res.RemoveGroupNoticesResponseData{}, err
	}
	if err := s.PushGroupNotificationSnapshot(apiCtx, pubkey); err != nil {
		logger.Warnf("%s GroupNoticeService.RemoveGroupNotices - push group notification snapshot failed, pubkey:%s, deletedCount:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), deletedCount, log.SafeErr(err))
	}

	logger.Debugf("%s GroupNoticeService.RemoveGroupNotices - notices deleted, pubkey:%s, deleteAll:%t, requestedCount:%d, deletedCount:%d, deletedAt:%d",
		constants.LogPrefixService, logmask.Pubkey(pubkey), len(params.NoticeIDs) == 0, len(params.NoticeIDs), deletedCount, now)

	return res.RemoveGroupNoticesResponseData{DeletedCount: deletedCount}, nil
}

// CreateOwnerTransferRequestNoticesWithTx writes the notices of both parties after a group owner transfer request is created.
// Exactly 2 notices are created here, one for the original group owner and one for the transferee.
func (s *GroupNoticeService) CreateOwnerTransferRequestNoticesWithTx(
	apiCtx *apicontext.ApiContext,
	tx *gorm.DB,
	transfer *modelGorm.GroupOwnerTransfer,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if transfer == nil {
		logger.Debugf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - skip nil transfer",
			constants.LogPrefixService)
		return nil
	}

	contentJSON, err := marshalNoticeContent(ownerTransferNoticeContent{
		TransferID:      transfer.TransferID,
		FromOwnerPubkey: transfer.FromOwnerPubkey,
		ToOwnerPubkey:   transfer.ToOwnerPubkey,
	})
	if err != nil {
		logger.Debugf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - marshal content failed, transferID:%s, groupID:%s, err:%v",
			constants.LogPrefixService, transfer.TransferID, transfer.GroupID, log.SafeErr(err))
		return err
	}
	statusJSON, err := marshalNoticeStatus(ownerTransferNoticeStatusInfo{
		Status:          constants.GroupNoticeStatusPending,
		StatusUpdatedAt: transfer.RequestedAt,
	})
	if err != nil {
		logger.Debugf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - marshal status failed, transferID:%s, groupID:%s, err:%v",
			constants.LogPrefixService, transfer.TransferID, transfer.GroupID, log.SafeErr(err))
		return err
	}

	now := transfer.RequestedAt
	var expiredAt int64
	if transfer.ExpiresAt != nil {
		expiredAt = *transfer.ExpiresAt
	} else {
		expiredAt = transfer.RequestedAt + int64(s.config.Basic.OwnerTransferExpirationSec)*1000
		logger.Warnf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - ExpiresAt is nil, fallback to config expiration, transferID:%s, groupID:%s, expiredAt:%d",
			constants.LogPrefixService, transfer.TransferID, transfer.GroupID, expiredAt)
	}
	notices := []modelGorm.GroupNotice{
		{
			NoticeID:   uuid.NewString(),
			UserPubkey: transfer.FromOwnerPubkey,
			GroupID:    transfer.GroupID,
			NoticeType: constants.GroupNoticeTypeOwnerTransfer,
			Content:    contentJSON,
			StatusInfo: statusJSON,
			CreatedAt:  now,
			ExpiredAt:  expiredAt,
		},
		{
			NoticeID:   uuid.NewString(),
			UserPubkey: transfer.ToOwnerPubkey,
			GroupID:    transfer.GroupID,
			NoticeType: constants.GroupNoticeTypeOwnerTransfer,
			Content:    contentJSON,
			StatusInfo: statusJSON,
			CreatedAt:  now,
			ExpiredAt:  expiredAt,
		},
	}

	if err := s.groupNoticeRepo.BatchCreateWithTx(apiCtx, tx, notices); err != nil {
		logger.Debugf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - batch create notices failed, transferID:%s, groupID:%s, fromPubkey:%s, toPubkey:%s, err:%v",
			constants.LogPrefixService, transfer.TransferID, transfer.GroupID, logmask.Pubkey(transfer.FromOwnerPubkey), logmask.Pubkey(transfer.ToOwnerPubkey), log.SafeErr(err))
		return err
	}
	// After each new notice, old notices beyond the limit are cleaned up in the same transaction.
	for _, pubkey := range uniqueNonEmptyStrings(transfer.FromOwnerPubkey, transfer.ToOwnerPubkey) {
		if err := s.groupNoticeRepo.TrimUserNoticesWithTx(apiCtx, tx, pubkey, constants.GroupNoticeMaxPerUser, now); err != nil {
			logger.Debugf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - trim notices failed, transferID:%s, groupID:%s, pubkey:%s, limit:%d, err:%v",
				constants.LogPrefixService, transfer.TransferID, transfer.GroupID, logmask.Pubkey(pubkey), constants.GroupNoticeMaxPerUser, log.SafeErr(err))
			return err
		}
	}

	logger.Debugf("%s GroupNoticeService.CreateOwnerTransferRequestNoticesWithTx - notices created, transferID:%s, groupID:%s, fromPubkey:%s, toPubkey:%s, createdAt:%d, noticeCount:%d",
		constants.LogPrefixService, transfer.TransferID, transfer.GroupID, logmask.Pubkey(transfer.FromOwnerPubkey), logmask.Pubkey(transfer.ToOwnerPubkey), now, len(notices))
	return nil
}

// UpdateOwnerTransferNoticeStatusWithTx updates the notices of both parties after the transfer status changes.
// This operation does not generate a new notice and only updates the status_info of the old records.
func (s *GroupNoticeService) UpdateOwnerTransferNoticeStatusWithTx(
	apiCtx *apicontext.ApiContext,
	tx *gorm.DB,
	transferID string,
	status string,
	statusUpdatedAt int64,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	statusJSON, err := marshalNoticeStatus(ownerTransferNoticeStatusInfo{
		Status:          status,
		StatusUpdatedAt: statusUpdatedAt,
	})
	if err != nil {
		logger.Debugf("%s GroupNoticeService.UpdateOwnerTransferNoticeStatusWithTx - marshal status failed, transferID:%s, status:%s, statusUpdatedAt:%d, err:%v",
			constants.LogPrefixService, transferID, status, statusUpdatedAt, log.SafeErr(err))
		return err
	}
	if err := s.groupNoticeRepo.UpdateOwnerTransferStatusByTransferIDWithTx(apiCtx, tx, transferID, statusJSON, statusUpdatedAt); err != nil {
		logger.Debugf("%s GroupNoticeService.UpdateOwnerTransferNoticeStatusWithTx - update notice status failed, transferID:%s, status:%s, statusUpdatedAt:%d, err:%v",
			constants.LogPrefixService, transferID, status, statusUpdatedAt, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupNoticeService.UpdateOwnerTransferNoticeStatusWithTx - notice status updated, transferID:%s, status:%s, statusUpdatedAt:%d",
		constants.LogPrefixService, transferID, status, statusUpdatedAt)
	return nil
}

// UpdateOwnerTransferNoticeStatus updates the notices of both parties after the transfer status changes (non-transactional version).
// For non-transactional scenarios such as scheduled tasks.
func (s *GroupNoticeService) UpdateOwnerTransferNoticeStatus(
	apiCtx *apicontext.ApiContext,
	transferID string,
	status string,
	statusUpdatedAt int64,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	statusJSON, err := marshalNoticeStatus(ownerTransferNoticeStatusInfo{
		Status:          status,
		StatusUpdatedAt: statusUpdatedAt,
	})
	if err != nil {
		logger.Debugf("%s GroupNoticeService.UpdateOwnerTransferNoticeStatus - marshal status failed, transferID:%s, status:%s, statusUpdatedAt:%d, err:%v",
			constants.LogPrefixService, transferID, status, statusUpdatedAt, log.SafeErr(err))
		return err
	}
	if err := s.groupNoticeRepo.UpdateOwnerTransferStatusByTransferID(apiCtx, transferID, statusJSON, statusUpdatedAt); err != nil {
		logger.Debugf("%s GroupNoticeService.UpdateOwnerTransferNoticeStatus - update notice status failed, transferID:%s, status:%s, statusUpdatedAt:%d, err:%v",
			constants.LogPrefixService, transferID, status, statusUpdatedAt, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupNoticeService.UpdateOwnerTransferNoticeStatus - notice status updated, transferID:%s, status:%s, statusUpdatedAt:%d",
		constants.LogPrefixService, transferID, status, statusUpdatedAt)
	return nil
}

// HandleUserOnline re-pushes applyOwner and groupNotification after the user's websocket connection is established.
func (s *GroupNoticeService) HandleUserOnline(apiCtx *apicontext.ApiContext, pubkey string) error {
	subCtx := apiCtx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	if pubkey == "" {
		return nil
	}
	if s.switchboardClient == nil {
		logger.Warnf("%s GroupNoticeService.HandleUserOnline - switchboard client is nil, pubkey:%s",
			constants.LogPrefixService, logmask.Pubkey(pubkey))
		return nil
	}

	now := time.Now().UnixMilli()
	transfers, err := s.groupOwnerRepo.GetActiveTransfersByPubkey(subCtx, pubkey, now)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.HandleUserOnline - query active transfers failed, pubkey:%s, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), log.SafeErr(err))
		return err
	}
	logger.Debugf("%s GroupNoticeService.HandleUserOnline - preparing online sync, pubkey:%s, activeTransferCount:%d, syncAt:%d",
		constants.LogPrefixService, logmask.Pubkey(pubkey), len(transfers), now)

	items := make([]dto.OwnerTransferApplyItem, 0, len(transfers))
	var skippedTransferCount int
	for _, transfer := range transfers {
		if transfer == nil || transfer.ExpiresAt == nil {
			skippedTransferCount++
			continue
		}
		// The external protocol always returns pending.
		// Even if the underlying table still stores legacy requested, it is not passed through directly here.
		items = append(items, dto.OwnerTransferApplyItem{
			GroupID:      transfer.GroupID,
			ApplyID:      transfer.TransferID,
			TargetPubkey: transfer.ToOwnerPubkey,
			ExpiredAt:    *transfer.ExpiresAt,
			Status:       constants.GroupNoticeStatusPending,
		})
	}

	message := dto.OwnerTransferApplyMessage{
		Action: constants.ActionApplyOwner,
		Data:   items,
	}

	payload, err := json.Marshal(message)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.HandleUserOnline - marshal apply owner payload failed, pubkey:%s, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), log.SafeErr(err))
		return err
	}

	sendCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.switchboardClient.SendForward(sendCtx, []string{pubkey}, payload); err != nil {
		logger.Debugf("%s GroupNoticeService.HandleUserOnline - send apply owner sync failed, pubkey:%s, itemCount:%d, skippedTransferCount:%d, payloadBytes:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), len(items), skippedTransferCount, len(payload), log.SafeErr(err))
		return errors.Join(err, s.PushGroupNotificationSnapshot(apiCtx, pubkey))
	}

	logger.Debugf("%s GroupNoticeService.HandleUserOnline - apply owner sync sent, pubkey:%s, itemCount:%d, skippedTransferCount:%d, payloadBytes:%d",
		constants.LogPrefixService, logmask.Pubkey(pubkey), len(items), skippedTransferCount, len(payload))
	if err := s.PushGroupNotificationSnapshot(apiCtx, pubkey); err != nil {
		logger.Debugf("%s GroupNoticeService.HandleUserOnline - send group notification snapshot failed, pubkey:%s, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), log.SafeErr(err))
		return err
	}
	return nil
}

// PushGroupNotificationSnapshots re-pushes the group notification red-dot snapshots to several users.
func (s *GroupNoticeService) PushGroupNotificationSnapshots(apiCtx *apicontext.ApiContext, pubkeys []string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	targetPubkeys := uniqueNonEmptyStrings(pubkeys...)
	var errs []error
	for _, pubkey := range targetPubkeys {
		if err := s.PushGroupNotificationSnapshot(apiCtx, pubkey); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		logger.Debugf("%s GroupNoticeService.PushGroupNotificationSnapshots - push snapshots completed with errors, requestedCount:%d, targetCount:%d, errCount:%d, err:%v",
			constants.LogPrefixService, len(pubkeys), len(targetPubkeys), len(errs), log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupNoticeService.PushGroupNotificationSnapshots - snapshots sent, requestedCount:%d, targetCount:%d",
		constants.LogPrefixService, len(pubkeys), len(targetPubkeys))
	return nil
}

// PushGroupNotificationSnapshot delivers the groupNotification red-dot snapshot to a single user.
func (s *GroupNoticeService) PushGroupNotificationSnapshot(apiCtx *apicontext.ApiContext, pubkey string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if pubkey == "" {
		logger.Debugf("%s GroupNoticeService.PushGroupNotificationSnapshot - skip empty pubkey",
			constants.LogPrefixService)
		return nil
	}
	if s.switchboardClient == nil {
		logger.Warnf("%s GroupNoticeService.PushGroupNotificationSnapshot - switchboard client is nil, pubkey:%s",
			constants.LogPrefixService, logmask.Pubkey(pubkey))
		return nil
	}

	syncAt := time.Now().UnixMilli()
	snapshot, err := s.buildGroupNotificationSnapshot(apiCtx, pubkey, syncAt)
	if err != nil {
		logger.Warnf("%s GroupNoticeService.PushGroupNotificationSnapshot - build snapshot failed, fallback to initial snapshot, pubkey:%s, syncAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), syncAt, log.SafeErr(err))
	}

	message := dto.GroupNotificationMessage{
		Action: constants.ActionGroupNotification,
		Data:   snapshot,
	}
	payload, err := json.Marshal(message)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.PushGroupNotificationSnapshot - marshal snapshot payload failed, pubkey:%s, syncAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), syncAt, log.SafeErr(err))
		return err
	}

	sendCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.switchboardClient.SendForward(sendCtx, []string{pubkey}, payload); err != nil {
		logger.Debugf("%s GroupNoticeService.PushGroupNotificationSnapshot - send snapshot failed, pubkey:%s, unreadCount:%d, hasUnread:%t, latestNoticeAt:%d, syncAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), snapshot.UnreadCount, snapshot.HasUnread, snapshot.LatestNoticeAt, snapshot.SyncAt, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupNoticeService.PushGroupNotificationSnapshot - snapshot sent, pubkey:%s, unreadCount:%d, hasUnread:%t, latestNoticeAt:%d, syncAt:%d",
		constants.LogPrefixService, logmask.Pubkey(pubkey), snapshot.UnreadCount, snapshot.HasUnread, snapshot.LatestNoticeAt, snapshot.SyncAt)
	return nil
}

func (s *GroupNoticeService) buildGroupNotificationSnapshot(
	apiCtx *apicontext.ApiContext,
	pubkey string,
	syncAt int64,
) (dto.GroupNotificationSnapshotData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	initialSnapshot := dto.GroupNotificationSnapshotData{SyncAt: syncAt}

	notices, err := s.groupNoticeRepo.ListByUserBefore(apiCtx, pubkey, syncAt, constants.GroupNoticeMaxPerUser)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.buildGroupNotificationSnapshot - list notices failed, pubkey:%s, syncAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), syncAt, log.SafeErr(err))
		return initialSnapshot, err
	}

	readStatus, err := s.groupNoticeRepo.GetReadStatus(apiCtx, pubkey)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.buildGroupNotificationSnapshot - get read status failed, pubkey:%s, syncAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), syncAt, log.SafeErr(err))
		return initialSnapshot, err
	}

	lastReadRowID, err := s.resolveReadRowID(apiCtx, readStatus)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.buildGroupNotificationSnapshot - resolve read row id failed, pubkey:%s, syncAt:%d, err:%v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), syncAt, log.SafeErr(err))
		return initialSnapshot, err
	}

	snapshot := calculateGroupNotificationSnapshot(notices, readStatus, lastReadRowID, syncAt)
	logger.Debugf("%s GroupNoticeService.buildGroupNotificationSnapshot - snapshot built, pubkey:%s, syncAt:%d, noticeCount:%d, unreadCount:%d, hasUnread:%t, latestNoticeAt:%d, lastReadRowID:%d",
		constants.LogPrefixService, logmask.Pubkey(pubkey), syncAt, len(notices), snapshot.UnreadCount, snapshot.HasUnread, snapshot.LatestNoticeAt, lastReadRowID)
	return snapshot, nil
}

// resolveReadRowID looks up the internal auto-increment ID from the business NoticeID.
// This way, when created_at is the same, the order of watermarks can still be judged stably.
func (s *GroupNoticeService) resolveReadRowID(apiCtx *apicontext.ApiContext, readStatus *modelGorm.GroupNoticeReadStatus) (uint, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if readStatus == nil || readStatus.LastReadNoticeID == nil || *readStatus.LastReadNoticeID == "" {
		return 0, nil
	}
	notice, err := s.groupNoticeRepo.GetByNoticeID(apiCtx, *readStatus.LastReadNoticeID)
	if err != nil {
		logger.Debugf("%s GroupNoticeService.resolveReadRowID - get notice by notice id failed, lastReadNoticeID:%s, err:%v",
			constants.LogPrefixService, *readStatus.LastReadNoticeID, log.SafeErr(err))
		return 0, err
	}
	if notice == nil {
		logger.Debugf("%s GroupNoticeService.resolveReadRowID - notice not found, lastReadNoticeID:%s",
			constants.LogPrefixService, *readStatus.LastReadNoticeID)
		return 0, err
	}
	return notice.ID, nil
}

// advanceReadWatermark advances the read watermark of the current user.
// The overwrite rules are:
// 1. A later enteredAt always overwrites.
// 2. For an equal enteredAt, it overwrites only when the internal row ID is later.
func (s *GroupNoticeService) advanceReadWatermark(apiCtx *apicontext.ApiContext, pubkey string, enteredAt int64, notices []*modelGorm.GroupNotice) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if s.txManager == nil {
		logger.Warnf("%s GroupNoticeService.advanceReadWatermark - tx manager is nil, pubkey:%s, enteredAt:%d",
			constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt)
		return nil
	}

	return s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		current, err := s.groupNoticeRepo.GetReadStatusWithLock(apiCtx, tx, pubkey)
		if err != nil {
			logger.Debugf("%s GroupNoticeService.advanceReadWatermark - get read status with lock failed, pubkey:%s, enteredAt:%d, err:%v",
				constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, log.SafeErr(err))
			return err
		}

		var newNoticeID *string
		var newRowID uint
		if len(notices) > 0 && notices[0] != nil {
			// notices are already sorted by created_at DESC, id DESC.
			id := notices[0].NoticeID
			newNoticeID = &id
			newRowID = notices[0].ID
		}

		if current == nil {
			current = &modelGorm.GroupNoticeReadStatus{
				UserPubkey:       pubkey,
				LastReadNoticeID: newNoticeID,
				LastReadAt:       enteredAt,
			}
			if err := s.groupNoticeRepo.UpsertReadStatusWithTx(apiCtx, tx, current); err != nil {
				logger.Debugf("%s GroupNoticeService.advanceReadWatermark - create read status failed, pubkey:%s, enteredAt:%d, newRowID:%d, err:%v",
					constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, newRowID, log.SafeErr(err))
				return err
			}
			logger.Debugf("%s GroupNoticeService.advanceReadWatermark - read status created, pubkey:%s, enteredAt:%d, newRowID:%d",
				constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, newRowID)
			return nil
		}

		if current.LastReadAt > enteredAt {
			return nil
		}
		if current.LastReadAt == enteredAt {
			currentRowID, err := s.resolveReadRowID(apiCtx, current)
			if err != nil {
				return err
			}
			if currentRowID >= newRowID {
				return nil
			}
		}

		current.LastReadAt = enteredAt
		current.LastReadNoticeID = newNoticeID
		if err := s.groupNoticeRepo.UpsertReadStatusWithTx(apiCtx, tx, current); err != nil {
			logger.Debugf("%s GroupNoticeService.advanceReadWatermark - update read status failed, pubkey:%s, enteredAt:%d, newRowID:%d, err:%v",
				constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, newRowID, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s GroupNoticeService.advanceReadWatermark - read status advanced, pubkey:%s, enteredAt:%d, newRowID:%d",
			constants.LogPrefixService, logmask.Pubkey(pubkey), enteredAt, newRowID)
		return nil
	})
}

// buildGroupNoticeResponseItem converts a DB record into the external response structure.
// Currently only owner_transfer is supported.
func buildGroupNoticeResponseItem(notice *modelGorm.GroupNotice) (res.GroupNoticeItem, error) {
	var content ownerTransferNoticeContent
	if err := json.Unmarshal(notice.Content, &content); err != nil {
		return res.GroupNoticeItem{}, err
	}
	var status ownerTransferNoticeStatusInfo
	if len(notice.StatusInfo) > 0 {
		if err := json.Unmarshal(notice.StatusInfo, &status); err != nil {
			return res.GroupNoticeItem{}, err
		}
	}

	return res.GroupNoticeItem{
		NoticeID:   notice.NoticeID,
		NoticeType: notice.NoticeType,
		Content: res.GroupNoticeContent{
			GroupID:         notice.GroupID,
			ApplyID:         content.TransferID,
			FromOwnerPubkey: content.FromOwnerPubkey,
			ToOwnerPubkey:   content.ToOwnerPubkey,
			Status:          status.Status,
			CreatedAt:       notice.CreatedAt,
			ExpiredAt:       notice.ExpiredAt,
		},
	}, nil
}

func calculateGroupNotificationSnapshot(
	notices []*modelGorm.GroupNotice,
	readStatus *modelGorm.GroupNoticeReadStatus,
	lastReadRowID uint,
	syncAt int64,
) dto.GroupNotificationSnapshotData {
	var unreadCount int64
	var latestNoticeAt int64

	for _, notice := range notices {
		if notice == nil || !isNoticeUnread(notice, readStatus, lastReadRowID) {
			continue
		}
		unreadCount++
		if notice.CreatedAt > latestNoticeAt {
			latestNoticeAt = notice.CreatedAt
		}
	}

	return dto.GroupNotificationSnapshotData{
		UnreadCount:    unreadCount,
		HasUnread:      unreadCount > 0,
		LatestNoticeAt: latestNoticeAt,
		SyncAt:         syncAt,
	}
}

// isNoticeUnread determines whether a notice counts toward this unreadCount.
// The result here is used only for counting and is not returned per notice.
func isNoticeUnread(notice *modelGorm.GroupNotice, readStatus *modelGorm.GroupNoticeReadStatus, lastReadRowID uint) bool {
	if readStatus == nil {
		return true
	}
	if notice.CreatedAt > readStatus.LastReadAt {
		return true
	}
	if notice.CreatedAt < readStatus.LastReadAt {
		return false
	}
	if lastReadRowID == 0 {
		return false
	}
	return notice.ID > lastReadRowID
}

// marshalNoticeContent serializes the notice content to jsonb.
func marshalNoticeContent(content ownerTransferNoticeContent) (datatypes.JSON, error) {
	data, err := json.Marshal(content)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(data), nil
}

// marshalNoticeStatus serializes the notice status to jsonb.
func marshalNoticeStatus(status ownerTransferNoticeStatusInfo) (datatypes.JSON, error) {
	data, err := json.Marshal(status)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(data), nil
}

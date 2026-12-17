package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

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
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/pushserver"
)

type GroupOwnerTransferService struct {
	groupRepo          *repo.GroupRepo
	groupMemberRepo    *repo.GroupMemberRepo
	groupOwnerRepo     *repo.GroupOwnerRepo
	groupKeyRepo       *repo.GroupKeyRepo
	groupMetadataRepo  *repo.GroupMetadataRepo
	groupRoleRepo      *repo.GroupRoleRepo
	changeLogRepo      *repo.GroupChangeLogRepo
	txManager          *infra.TransactionManager
	nostrSender        *NostrEventSender
	switchboardClient  *SwitchboardClient
	groupService       *GroupService             // used to access the Nostr event sending feature.
	groupNoticeService *GroupNoticeService       // used to persist group notices and link their status.
	switchboardHelper  *SwitchboardHelperService // push helper service
	config             model.Env
}

func NewGroupOwnerTransferService(
	config model.Env,
	groupRepo *repo.GroupRepo,
	groupMemberRepo *repo.GroupMemberRepo,
	groupOwnerRepo *repo.GroupOwnerRepo,
	groupKeyRepo *repo.GroupKeyRepo,
	groupMetadataRepo *repo.GroupMetadataRepo,
	groupRoleRepo *repo.GroupRoleRepo,
	changeLogRepo *repo.GroupChangeLogRepo,
	txManager *infra.TransactionManager,
	switchboardClient *SwitchboardClient,
	groupService *GroupService,
	groupNoticeService *GroupNoticeService,
	switchboardHelper *SwitchboardHelperService,
	nostrSender *NostrEventSender,
) *GroupOwnerTransferService {
	return &GroupOwnerTransferService{
		groupRepo:          groupRepo,
		groupMemberRepo:    groupMemberRepo,
		groupOwnerRepo:     groupOwnerRepo,
		groupKeyRepo:       groupKeyRepo,
		groupMetadataRepo:  groupMetadataRepo,
		groupRoleRepo:      groupRoleRepo,
		changeLogRepo:      changeLogRepo,
		txManager:          txManager,
		switchboardClient:  switchboardClient,
		groupService:       groupService,
		groupNoticeService: groupNoticeService,
		switchboardHelper:  switchboardHelper,
		nostrSender:        nostrSender,
		config:             config,
	}
}

// RequestOwnerTransfer is the group transfer request
func (s *GroupOwnerTransferService) RequestOwnerTransfer(
	apiCtx *apicontext.ApiContext,
	groupID string,
	params req.PostOwnerTransferRequestParams,
) (res.PostOwnerTransferRequestResponseData, error) {
	// Create a child context
	subCtx := apiCtx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	logger.Debugf("%s RequestOwnerTransfer - Start processing owner transfer request, GroupID: %s, TargetPubkey: %s",
		constants.LogPrefixService, groupID, logmask.Pubkey(params.TargetPubkey))

	var response res.PostOwnerTransferRequestResponseData
	// Variables used for asynchronous pushes outside the Tx (built inside the Tx, sent after the Tx commits)
	var pendingNotifyTargets []string
	var pendingNotifyData json.RawMessage

	// Outside the transaction: variables for the expiry push (detected inside the transaction, pushed after the transaction commits)
	var expiredTransfers []*modelGorm.GroupOwnerTransfer

	// 1. Get current user pubkey (owner)
	ownerPubkey := apiCtx.GetPubkey()
	if ownerPubkey == "" {
		logger.Debugf("%s RequestOwnerTransfer - Owner pubkey is empty", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}

	// 2. Generate transferID on server side
	transferID := uuid.NewString()
	var newMemberVer, newGenkeyVer, newMetadataVer int64

	// Calculate expiration time from config (seconds)
	expiredAt := time.Now().Add(time.Duration(s.config.Basic.OwnerTransferExpirationSec) * time.Second).UnixMilli()
	// 3. Create transfer request in transaction
	err := s.txManager.WithTransaction(subCtx, func(tx *gorm.DB) error {
		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return xerror.GroupNotFound
			}
			return err
		}

		if group.OwnerPubkey != ownerPubkey {
			logger.Debugf("%s RequestOwnerTransfer - Current user is not owner, OwnerPubkey: %s, CurrentPubkey: %s",
				constants.LogPrefixService, logmask.Pubkey(group.OwnerPubkey), logmask.Pubkey(ownerPubkey))
			return xerror.NewWithField(xerror.PermissionDenied.Code, "pubkey", constants.ErrMsgOnlyOwnerCanTransfer)
		}

		if err := verifyOwnerTransferSignature(ownerPubkey, groupID, params.TargetPubkey, params.CreatedAt, params.OwnerSig); err != nil {
			logger.Debugf("%s RequestOwnerTransfer - Invalid owner transfer signature, GroupID: %s, TargetPubkey: %s, Error: %v",
				constants.LogPrefixService, groupID, logmask.Pubkey(params.TargetPubkey), log.SafeErr(err))
			return xerror.NewWithField(xerror.RequestParamsError.Code, "ownerSig", constants.ErrMsgInvalidOwnerTransferSig)
		}

		mismatchVersions := map[string]int64{}
		if params.VersionNumber.MemberVer != group.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = group.MemberVer
		}
		if params.VersionNumber.GenkeyVer != group.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = group.GenkeyVer
		}
		if params.VersionNumber.MetadataVer != group.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = group.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s RequestOwnerTransfer - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionApplyOwner, &group)

		var targetCount int64
		if err := tx.Model(&modelGorm.GroupMember{}).
			Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, params.TargetPubkey).
			Count(&targetCount).Error; err != nil {
			return err
		}
		if targetCount == 0 {
			logger.Debugf("%s RequestOwnerTransfer - Target is not a member, TargetPubkey: %s", constants.LogPrefixService, logmask.Pubkey(params.TargetPubkey))
			return xerror.NewWithField(xerror.RequestParamsError.Code, "targetPubkey", constants.ErrMsgTargetNotMember)
		}

		// Scenario S2: detect a pending transfer and handle it proactively if expired
		var pendingTransfers []*modelGorm.GroupOwnerTransfer
		if err := tx.Where("group_id = ? AND status = ?", groupID, constants.TransferStatusPending).
			Find(&pendingTransfers).Error; err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		hasActivePending := false
		for _, pt := range pendingTransfers {
			if pt.ExpiresAt != nil && *pt.ExpiresAt < now {
				// Expired: update pending -> expired in the DB inside the transaction
				logger.Debugf("%s RequestOwnerTransfer - Pending transfer expired, TransferID: %s, ExpiresAt: %d, running expiry handling proactively",
					constants.LogPrefixService, pt.TransferID, *pt.ExpiresAt)
				updated, updateErr := s.groupOwnerRepo.UpdatePendingTransferStatusWithTx(subCtx, tx, &modelGorm.GroupOwnerTransfer{
					TransferID: pt.TransferID,
					Status:     constants.TransferStatusExpired,
				})
				if updateErr != nil {
					logger.Debugf("%s RequestOwnerTransfer - failed to update the expired status: %v", constants.LogPrefixService, log.SafeErr(updateErr))
					return updateErr
				}
				if updated {
					pt.Status = constants.TransferStatusExpired
					expiredTransfers = append(expiredTransfers, pt)
				}
			} else {
				// A pending record that has not expired
				hasActivePending = true
			}
		}
		if hasActivePending {
			logger.Debugf("%s RequestOwnerTransfer - Active pending transfer exists", constants.LogPrefixService)
			return xerror.GroupOwnerChangeDuplicateApply
		}

		var existingTransferCount int64
		if err := tx.Model(&modelGorm.GroupOwnerTransfer{}).
			Where("transfer_id = ?", transferID).
			Count(&existingTransferCount).Error; err != nil {
			return err
		}
		if existingTransferCount > 0 {
			logger.Debugf("%s RequestOwnerTransfer - TransferID already exists, TransferID: %s", constants.LogPrefixService, transferID)
			return xerror.NewWithField(xerror.RequestParamsError.Code, "applyId", constants.ErrMsgTransferIDExists)
		}

		now = time.Now().UnixMilli()
		transfer := &modelGorm.GroupOwnerTransfer{
			TransferID:      transferID,
			GroupID:         groupID,
			FromOwnerPubkey: ownerPubkey,
			ToOwnerPubkey:   params.TargetPubkey,
			OwnerSig:        params.OwnerSig,
			RequestedAt:     now,
			Status:          constants.TransferStatusPending,
			ExpiresAt:       &expiredAt,
			RequestTraceID:  &subCtx.TraceId,
		}

		if err := s.groupOwnerRepo.CreateTransferWithTx(subCtx, tx, transfer); err != nil {
			logger.Debugf("%s RequestOwnerTransfer - Failed to create transfer request: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		// After the group owner transfer request is created successfully, write the notices of both parties in the same transaction.
		if s.groupNoticeService != nil {
			if err := s.groupNoticeService.CreateOwnerTransferRequestNoticesWithTx(subCtx, tx, transfer); err != nil {
				logger.Debugf("%s RequestOwnerTransfer - Failed to create owner transfer notices: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		logger.Debugf("%s RequestOwnerTransfer - Transfer request created successfully, TransferID: %s", constants.LogPrefixService, transferID)

		// 4. Build response data
		response = res.PostOwnerTransferRequestResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID:      groupID,
			ApplyID:      transferID,
			TargetPubkey: transfer.ToOwnerPubkey,
			ExpiredAt:    *transfer.ExpiresAt,
			Status:       transfer.Status,
		}

		// 5. Send notification to owner and target asynchronously
		targetPubkeys := uniqueNonEmptyStrings(transfer.FromOwnerPubkey, transfer.ToOwnerPubkey)
		if len(targetPubkeys) == 0 {
			logger.Debugf("%s RequestOwnerTransfer - Notification recipients are empty, skip notification", constants.LogPrefixService)
			return nil
		}

		// Build notification message
		notificationData := buildOwnerTransferNotification(groupID, response)
		jsonData, err := json.Marshal(notificationData)
		if err != nil {
			logger.Warnf("%s RequestOwnerTransfer - Failed to serialize notification message, TargetCount: %d, Error: %v",
				constants.LogPrefixService, len(targetPubkeys), log.SafeErr(err))
			// Don't fail the transaction due to notification error
			return nil
		}

		// Build the push data, sent outside the Tx after the Tx commits
		pendingNotifyTargets = targetPubkeys
		pendingNotifyData = jsonData

		return nil
	})

	if err != nil {
		return response, err
	}

	// After the Tx commits: expired transfer push (Notice + WebSocket + push server)
	for _, et := range expiredTransfers {
		s.ProcessExpiredTransfer(subCtx, et)
	}

	// Start the goroutine only after the Tx commits, to avoid pushes already sent when the Tx is rolled back
	if len(pendingNotifyTargets) > 0 && len(pendingNotifyData) > 0 {
		logger.Debugf("%s RequestOwnerTransfer - WS push: GroupID=%s ApplyID=%s status=pending targetCount=%d", constants.LogPrefixService, groupID, response.ApplyID, len(pendingNotifyTargets))
		go s.sendOwnerTransferNotification(subCtx.Detach(), pendingNotifyTargets, pendingNotifyData)
	}
	// Push server: initiating a group transfer -> push to the transferee
	pushserver.PushGroupMessageAsync(s.config, pushserver.PushGroupMessageParams{
		RecipientPubkey: response.TargetPubkey,
		SenderPubkey:    ownerPubkey,
		NotificationKey: constants.GroupTransferInvitationPendingKey,
		GroupInfo: pushserver.GroupInfo{
			GroupID:      groupID,
			ApplyID:      response.ApplyID,
			ExpiredAt:    strconv.FormatInt(response.ExpiredAt, 10),
			Status:       response.Status,
			TargetPubkey: response.TargetPubkey,
		},
	})
	if s.groupNoticeService != nil {
		targetPubkeys := uniqueNonEmptyStrings(ownerPubkey, response.TargetPubkey)
		if err := s.groupNoticeService.PushGroupNotificationSnapshots(apiCtx, targetPubkeys); err != nil {
			logger.Warnf("%s RequestOwnerTransfer - push group notification snapshot failed, targetCount:%d, err:%v",
				constants.LogPrefixService, len(targetPubkeys), log.SafeErr(err))
		}
	}

	logger.Debugf("%s RequestOwnerTransfer - Transfer request completed, ApplyID: %s",
		constants.LogPrefixService, response.ApplyID)

	return response, nil
}

// buildOwnerTransferNotification builds the group owner transfer notification message
func buildOwnerTransferNotification(groupID string, response res.PostOwnerTransferRequestResponseData) dto.OwnerTransferApplyMessage {

	return dto.OwnerTransferApplyMessage{
		Action: constants.ActionApplyOwner,
		Data: []dto.OwnerTransferApplyItem{
			{
				GroupID:      groupID,
				ApplyID:      response.ApplyID,
				TargetPubkey: response.TargetPubkey,
				ExpiredAt:    response.ExpiredAt,
				Status:       response.Status,
			},
		},
	}
}

func uniqueNonEmptyStrings(values ...string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func verifyOwnerTransferSignature(ownerPubkey, groupID, targetPubkey string, createdAt int64, ownerSig string) error {
	if ownerPubkey == "" || groupID == "" || targetPubkey == "" || ownerSig == "" || createdAt <= 0 {
		return fmt.Errorf("missing signature fields")
	}

	message := buildOwnerTransferSignatureMessage(groupID, targetPubkey, createdAt)
	hash := sha256.Sum256([]byte(message))

	pubkeyBytes, err := hex.DecodeString(ownerPubkey)
	if err != nil || len(pubkeyBytes) != 32 {
		return fmt.Errorf("invalid owner pubkey")
	}

	sigBytes, err := hex.DecodeString(ownerSig)
	if err != nil || len(sigBytes) != 64 {
		return fmt.Errorf("invalid owner signature")
	}

	pubkey, err := schnorr.ParsePubKey(pubkeyBytes)
	if err != nil {
		return err
	}

	signature, err := schnorr.ParseSignature(sigBytes)
	if err != nil {
		return err
	}

	if !signature.Verify(hash[:], pubkey) {
		return fmt.Errorf("owner signature mismatch")
	}

	return nil
}

func buildOwnerTransferSignatureMessage(groupID, targetPubkey string, createdAt int64) string {
	createdAtStr := strconv.FormatInt(createdAt, 10)
	return lengthPrefixed(constants.OwnerTransferSignaturePurposeGroupOwnerPubkey) + "|" +
		lengthPrefixed(groupID) +
		lengthPrefixed(targetPubkey) +
		lengthPrefixed(createdAtStr)
}

func lengthPrefixed(value string) string {
	return strconv.Itoa(len(value)) + value
}

// ProcessExpiredTransfer handles the expiry of a single transfer (Notice update + WebSocket push + push server)
// The DB status update is the caller's responsibility
func (s *GroupOwnerTransferService) ProcessExpiredTransfer(
	apiCtx *apicontext.ApiContext,
	transfer *modelGorm.GroupOwnerTransfer,
) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	now := time.Now().UnixMilli()

	var expiredAtStr string
	var expiredAt int64
	if transfer.ExpiresAt != nil {
		expiredAtStr = strconv.FormatInt(*transfer.ExpiresAt, 10)
		expiredAt = *transfer.ExpiresAt
	}

	// 1. Notice status update
	if s.groupNoticeService != nil {
		if err := s.groupNoticeService.UpdateOwnerTransferNoticeStatus(apiCtx, transfer.TransferID, constants.GroupNoticeStatusExpired, now); err != nil {
			logger.Warnf("%s ProcessExpiredTransfer - failed to update the notice status: transferID=%s, err=%v", constants.LogPrefixService, transfer.TransferID, log.SafeErr(err))
		}
	}

	// 2. WebSocket push (applyOwner + status:expired -> transferor and transferee)
	expiredMessage := dto.OwnerTransferApplyMessage{
		Action: constants.ActionApplyOwner,
		Data: []dto.OwnerTransferApplyItem{
			{
				GroupID:      transfer.GroupID,
				ApplyID:      transfer.TransferID,
				TargetPubkey: transfer.ToOwnerPubkey,
				ExpiredAt:    expiredAt,
				Status:       constants.TransferStatusExpired,
			},
		},
	}
	jsonData, err := json.Marshal(expiredMessage)
	if err != nil {
		logger.Warnf("%s ProcessExpiredTransfer - failed to serialize the WebSocket message: transferID=%s, err=%v", constants.LogPrefixService, transfer.TransferID, log.SafeErr(err))
	} else {
		targets := uniqueNonEmptyStrings(transfer.FromOwnerPubkey, transfer.ToOwnerPubkey)
		go s.sendOwnerTransferNotification(apiCtx.Detach(), targets, jsonData)
	}

	// 3. Push server -> original group owner
	pushserver.PushGroupMessageAsync(s.config, pushserver.PushGroupMessageParams{
		RecipientPubkey: transfer.FromOwnerPubkey,
		SenderPubkey:    "",
		NotificationKey: constants.GroupTransferExpiredKey,
		GroupInfo: pushserver.GroupInfo{
			GroupID:      transfer.GroupID,
			ApplyID:      transfer.TransferID,
			ExpiredAt:    expiredAtStr,
			Status:       constants.TransferStatusExpired,
			TargetPubkey: transfer.ToOwnerPubkey,
		},
	})

	logger.Infof("%s ProcessExpiredTransfer - expiry handling finished: transferID=%s, groupID=%s", constants.LogPrefixService, transfer.TransferID, transfer.GroupID)
}

// sendOwnerTransferNotification sends the group owner transfer notification
func (s *GroupOwnerTransferService) sendOwnerTransferNotification(
	apiCtx *apicontext.ApiContext,
	targetPubkeys []string,
	jsonData json.RawMessage,
) {
	// always started with go: a panic is logged with its stack and does not stop the process
	defer log.RecoverAndLog("owner transfer notification")
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Validate input parameters
	if len(targetPubkeys) == 0 {
		logger.Debugf("%s sendOwnerTransferNotification - No target pubkeys provided, skipping notification", constants.LogPrefixService)
		return
	}

	if len(jsonData) == 0 {
		logger.Debugf("%s sendOwnerTransferNotification - Empty notification data, skipping notification", constants.LogPrefixService)
		return
	}

	logger.Debugf("%s sendOwnerTransferNotification - Preparing to send transfer notification, TargetCount: %d, DataSize: %d bytes",
		constants.LogPrefixService, len(targetPubkeys), len(jsonData))

	// Check switchboard client availability
	if s.switchboardClient == nil {
		logger.Errorf("%s sendOwnerTransferNotification - Switchboard client is nil, cannot send notification", constants.LogPrefixService)
		return
	}

	// Send to target members
	if err := s.switchboardClient.SendForward(apiCtx, targetPubkeys, jsonData); err != nil {
		logger.Warnf("%s sendOwnerTransferNotification - Failed to send message, TargetCount: %d, Error: %v",
			constants.LogPrefixService, len(targetPubkeys), log.SafeErr(err))
	} else {
		logger.Debugf("%s sendOwnerTransferNotification - Message sent successfully, TargetCount: %d",
			constants.LogPrefixService, len(targetPubkeys))
	}

	logger.Debugf("%s sendOwnerTransferNotification - Transfer notification completed", constants.LogPrefixService)
}

// handleAcceptTransfer handles accepting the transfer request
func (s *GroupOwnerTransferService) handleAcceptTransfer(
	apiCtx *apicontext.ApiContext,
	groupID string,
	applyID string,
	operatorPubkey string,
	transfer *modelGorm.GroupOwnerTransfer,
	params req.PostOwnerTransferHandleParams,
) (res.PostOwnerTransferHandleResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s handleAcceptTransfer - start handling transfer acceptance | GroupID: %s | ApplyID: %s | FromOwner: %s -> ToOwner: %s | GenkeyCount: %d",
		constants.LogPrefixService, groupID, applyID, logmask.Pubkey(transfer.FromOwnerPubkey), logmask.Pubkey(operatorPubkey), len(params.MemberGenkeyList))

	var response res.PostOwnerTransferHandleResponseData

	// 1. Verify current user is the target
	if operatorPubkey != transfer.ToOwnerPubkey {
		logger.Debugf("%s handleAcceptTransfer - permission check failed: the current user is not the transfer target | Expected: %s | Got: %s",
			constants.LogPrefixService, logmask.Pubkey(transfer.ToOwnerPubkey), logmask.Pubkey(operatorPubkey))
		return response, xerror.NewWithField(xerror.PermissionDenied.Code, "pubkey", constants.ErrMsgOnlyTargetCanAccept)
	}

	// 1.1 Verify that the operator is still an active group member (safeguard: prevents operating a transfer after leaving the group)
	activeMember, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, operatorPubkey)
	if err != nil {
		logger.Debugf("%s handleAcceptTransfer - failed to query membership: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("handleAcceptTransfer - failed to query membership: %w", err))
	}
	if activeMember == nil {
		logger.Debugf("%s handleAcceptTransfer - operator is no longer an active group member | GroupID: %s | Pubkey: %s",
			constants.LogPrefixService, groupID, logmask.Pubkey(operatorPubkey))
		return response, xerror.OwnerTransferInvalidated
	}

	// 2. Validate required fields for accepted action
	if params.GenPubkey == "" {
		logger.Debugf("%s handleAcceptTransfer - parameter validation failed: GenPubkey is empty", constants.LogPrefixService)
		return response, xerror.NewWithField(xerror.RequestParamsError.Code, "genPubkey", constants.ErrMsgGenPubkeyRequired)
	}
	if len(params.MemberGenkeyList) == 0 {
		logger.Debugf("%s handleAcceptTransfer - parameter validation failed: MemberGenkeyList is empty", constants.LogPrefixService)
		return response, xerror.NewWithField(xerror.RequestParamsError.Code, "memberGenkeyList", constants.ErrMsgMemberGenkeyListRequired)
	}
	if params.Metadata == nil {
		logger.Debugf("%s handleAcceptTransfer - parameter validation failed: Metadata is empty", constants.LogPrefixService)
		return response, xerror.NewWithField(xerror.RequestParamsError.Code, "metadata", constants.ErrMsgMetadataRequired)
	}

	var newMemberVer, newGenkeyVer, newMetadataVer int64

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey
	var targetRolePubkeys map[string]*MemberWithKey
	var message1 dto.Message[res.PostOwnerTransferHandleResponseData]
	var message2 dto.OwnerTransferApplyMessage

	// 3. Execute in transaction
	err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// The new owner's owner lock first (the same lock as group creation, held until the end of the transaction),
		// so that the owned-group count below cannot be exceeded by a concurrent create or acceptance
		if s.config.Basic.GetMaxOwnedGroupsPerPubkey() > 0 {
			if err := s.groupRepo.LockOwnerWithTx(apiCtx, tx, operatorPubkey); err != nil {
				return err
			}
		}

		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return xerror.GroupNotFound
			}
			return err
		}

		// 3.0 Check if the new owner has reached the maximum owned group limit
		if ownedLimit := s.config.Basic.GetMaxOwnedGroupsPerPubkey(); ownedLimit > 0 {
			ownedGroupCount, err := s.groupRepo.CountGroupsByOwnerWithTx(apiCtx, tx, operatorPubkey)
			if err != nil {
				logger.Debugf("%s handleAcceptTransfer - Failed to count owned groups: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if ownedGroupCount >= int64(ownedLimit) {
				logger.Debugf("%s handleAcceptTransfer - New owner has reached the maximum owned group limit, Count: %d, Limit: %d",
					constants.LogPrefixService, ownedGroupCount, ownedLimit)
				return xerror.UserOwnedGroupLimitExceeded
			}
		}

		mismatchVersions := map[string]int64{}
		if params.VersionNumber.MemberVer != group.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = group.MemberVer
		}
		if params.VersionNumber.GenkeyVer != group.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = group.GenkeyVer
		}
		if params.VersionNumber.MetadataVer != group.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = group.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s handleAcceptTransfer - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionChangeOwner, &group)

		now := time.Now().UnixMilli()
		traceID := apiCtx.GetTraceId()

		// 3.1 Update owner_pubkey and versions in groups table
		if err := s.groupRepo.UpdateOwnerPubkeyAndVersionsWithTx(apiCtx, tx, groupID, operatorPubkey, newMemberVer, newGenkeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to update owner: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.1.1 Update group_roles: delete the existing role records of the old and new group owners, and create the owner role for the new group owner
		if err := s.groupRoleRepo.DeleteByMemberPubkeysWithTx(
			apiCtx, tx, groupID,
			[]string{transfer.FromOwnerPubkey, operatorPubkey},
		); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to delete old group roles: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		if err := s.groupRoleRepo.CreateWithTx(apiCtx, tx, &modelGorm.GroupRole{
			GroupID:      groupID,
			MemberPubkey: operatorPubkey,
			RoleID:       constants.RoleOwner,
		}); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to create new owner role: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.1.2 If the new group owner (operatorPubkey) was an admin before, remove them from admin_list
		var currentAdminList []string
		if err := json.Unmarshal(group.AdminList, &currentAdminList); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to parse AdminList: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		filteredAdminList := currentAdminList[:0]
		for _, pubkey := range currentAdminList {
			if pubkey != operatorPubkey {
				filteredAdminList = append(filteredAdminList, pubkey)
			}
		}
		if len(filteredAdminList) != len(currentAdminList) {
			newAdminListJSON, marshalErr := json.Marshal(filteredAdminList)
			if marshalErr != nil {
				logger.Debugf("%s handleAcceptTransfer - Failed to marshal filtered AdminList: %v", constants.LogPrefixService, log.SafeErr(marshalErr))
				return marshalErr
			}
			if err := s.groupRepo.UpdateAdminListWithTx(apiCtx, tx, &modelGorm.Group{
				GroupID:   groupID,
				AdminList: datatypes.JSON(newAdminListJSON),
			}); err != nil {
				logger.Debugf("%s handleAcceptTransfer - Failed to update admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to update unhandled: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Save operatorGenkey for the HTTP response
		var operatorGenkeyResponse *res.GenkeyResponse
		targetPubkeys = make(map[string]*MemberWithKey)
		// 3.2 Batch create genkeys (similar to AddMember)
		genKeys := make([]*modelGorm.GroupGenKey, 0, len(params.MemberGenkeyList))
		for _, memberGenkey := range params.MemberGenkeyList {
			genKey := &modelGorm.GroupGenKey{
				TraceID:      traceID,
				GroupID:      groupID,
				Ver:          newGenkeyVer,
				MemberPubkey: memberGenkey.Pubkey,
				EncryptedKey: memberGenkey.EncryptedKey,
			}
			genKeys = append(genKeys, genKey)

			if memberGenkey.Pubkey == operatorPubkey {
				operatorGenkeyResponse = &res.GenkeyResponse{
					EncryptedKey:  memberGenkey.EncryptedKey,
					EncryptPubkey: operatorPubkey,
				}
			}

			targetPubkeys[memberGenkey.Pubkey] = &MemberWithKey{
				Member:         nil, // filled in later
				EncryptedKey:   memberGenkey.EncryptedKey,
				OperatorPubkey: operatorPubkey,
			}
		}

		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s handleAcceptTransfer - failed to batch create genkeys | GroupID: %s | Count: %d | Error: %v",
				constants.LogPrefixService, groupID, len(genKeys), log.SafeErr(err))
			return err
		}
		logger.Debugf("%s handleAcceptTransfer - genkeys batch created | GroupID: %s | Count: %d | NewVer: %d",
			constants.LogPrefixService, groupID, len(genKeys), newGenkeyVer)

		// 3.3 Create group_metadata_history record
		// First query the latest metadata history (inside the transaction to ensure consistency)
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s handleAcceptTransfer - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.WithCause(xerror.DatabaseError, fmt.Errorf("handleAcceptTransfer - failed to get the latest metadata: %w", err))
		}

		nameEnc, pictureEnc, noticeEnc := extractMetadataFields(params.Metadata.EncryptedMetadata)

		// Handle the BurnAfterRead inheritance and override logic
		burnAfterReadJSON, err := inheritBurnAfterRead(latestMetadata, params.Metadata.BurnAfterRead)
		if err != nil {
			logger.Debugf("%s handleAcceptTransfer - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.RequestParamsError
		}

		metadataHistory := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  nameEnc,
			PictureEnc:               pictureEnc,
			NoticeEnc:                noticeEnc,
			RequireReview:            group.RequireReview,
			Disbanded:                group.Disbanded,
			MinAppVersion:            group.MinAppVersion,
			EncryptPubkeyForMetadata: params.Metadata.MetadataEncryptPubkey,
			BurnAfterRead:            burnAfterReadJSON, // inherited or overridden
		}

		createdMetadata, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory)
		if err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.4 Update client genkey if provided
		if s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) { // not saved when the switch is on
			clientGenKey := &modelGorm.GroupClientGenKey{
				GroupID:       groupID,
				Ver:           newGenkeyVer,
				EncryptPubkey: operatorPubkey,
				EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
				TraceID:       &traceID,
			}
			if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
				logger.Debugf("%s handleAcceptTransfer - Failed to save client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.5 Create owner history record
		ownerHistory := &modelGorm.GroupOwnerHistory{
			GroupID:           groupID,
			Ver:               newMetadataVer,
			OwnerPubkey:       operatorPubkey,
			ChangedFromPubkey: transfer.FromOwnerPubkey,
			TraceID:           traceID,
		}
		if err := s.groupOwnerRepo.CreateHistoryWithTx(apiCtx, tx, ownerHistory); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to create owner history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.6 Update transfer status to accepted
		acceptedAt := now

		updateTransfer := &modelGorm.GroupOwnerTransfer{
			TransferID:    applyID,
			Status:        constants.TransferStatusAccepted,
			AcceptedAt:    &acceptedAt,
			AcceptTraceID: &traceID,
		}

		if err := s.groupOwnerRepo.UpdateTransferStatusWithTx(apiCtx, tx, updateTransfer); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to update transfer status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		// accept only updates the notice status and does not add a notice.
		if s.groupNoticeService != nil {
			if err := s.groupNoticeService.UpdateOwnerTransferNoticeStatusWithTx(apiCtx, tx, applyID, constants.GroupNoticeStatusAccepted, now); err != nil {
				logger.Debugf("%s handleAcceptTransfer - Failed to update owner transfer notices: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.7 Validate gen_pubkey uniqueness
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, group.GenkeyVer+1); err != nil {
			return err
		}

		// 3.8 Batch write the group_change_log table (split into several records by version change)
		changeInfos := GetChangedVersions(constants.ActionChangeOwner, &group)

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]interface{}{
			"action":     constants.OwnerTransferActionAccept,
			"fromOwner":  transfer.FromOwnerPubkey,
			"toOwner":    operatorPubkey,
			"transferId": applyID,
		}))

		for _, changeInfo := range changeInfos {
			changeLogs = append(changeLogs, modelGorm.GroupChangeLog{
				TraceID:             traceID,
				GroupID:             groupID,
				Ver:                 changeInfo.NewVer,
				ChangeType:          changeInfo.ChangeType,
				ActorPubkey:         operatorPubkey,
				GenPubkey:           &params.GenPubkey,
				MemberEncryptPubkey: &operatorPubkey,
				Payload:             payload,
				InsertedAt:          now,
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s handleAcceptTransfer - Failed to create change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.7.1 Send Nostr events (inside the transaction, synchronously)
		if len(params.EventList) > 0 {
			if s.groupService == nil {
				logger.Warnf("%s handleAcceptTransfer - groupService is nil, skip Nostr events", constants.LogPrefixService)
			} else if err := s.groupService.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s handleAcceptTransfer - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.8 Build response
		// adminList uses the filteredAdminList from 3.1.2 with the new group owner already removed
		// (group.AdminList is the old value at the start of the transaction and must not be used)

		// Build the metadata response
		metadataResp := res.GroupMetadataResponse{
			EncryptedMetadata:     params.Metadata.EncryptedMetadata,
			RequireReview:         group.RequireReview,
			Disbanded:             group.Disbanded,
			Version:               group.MinAppVersion,
			MetadataEncryptPubkey: params.Metadata.MetadataEncryptPubkey,
			CreatedAt:             createdMetadata.InsertedAt / 1000,
		}

		// Deserialize the BurnAfterRead field
		if createdMetadata.BurnAfterRead != nil {
			var burnAfterRead res.BurnAfterReadResponse
			if err := json.Unmarshal(createdMetadata.BurnAfterRead, &burnAfterRead); err != nil {
				logger.Warnf("%s handleAcceptTransfer - Failed to parse BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
			} else {
				metadataResp.BurnAfterRead = &burnAfterRead
			}
		}

		response = res.PostOwnerTransferHandleResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID:   groupID,
			Owner:     operatorPubkey,
			Metadata:  metadataResp,
			AdminList: append([]string{}, filteredAdminList...),
		}

		// Build targetPubkeys (for pushes outside the transaction)
		// Use the repo layer method to query all active members
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s handleAcceptTransfer - failed to query active members | GroupID: %s | Error: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s handleAcceptTransfer - active members queried | GroupID: %s | ActiveMemberCount: %d",
			constants.LogPrefixService, groupID, len(groupMembers))

		// Build map[pubkey]*MemberWithKey
		for _, member := range groupMembers {
			if memberWithKey, exists := targetPubkeys[member.MemberPubkey]; exists {
				memberWithKey.Member = member
			}
		}
		logger.Debugf("%s handleAcceptTransfer - targetPubkeys populated | GroupID: %s | TargetCount: %d",
			constants.LogPrefixService, groupID, len(targetPubkeys))

		// Build the first push message: group data change
		message1 = dto.Message[res.PostOwnerTransferHandleResponseData]{
			Action: constants.ActionChangeOwner,
			Data:   response,
		}

		// Build the target users of the second push message (pushed only to the transferor and the transferee)
		// Use the transfer passed in as a function parameter (data queried before the transaction started)
		var expiresAt int64
		if transfer.ExpiresAt != nil {
			expiresAt = *transfer.ExpiresAt
		}

		message2 = dto.OwnerTransferApplyMessage{
			Action: constants.ActionApplyOwner,
			Data: []dto.OwnerTransferApplyItem{
				{
					GroupID:      groupID,
					ApplyID:      applyID,
					TargetPubkey: transfer.ToOwnerPubkey,
					ExpiredAt:    expiresAt,
					Status:       constants.TransferStatusAccepted,
				},
			},
		}

		// Build the target users of message2 (only the transferor and the transferee)
		targetRolePubkeys = make(map[string]*MemberWithKey)

		// Add the transferor (FromOwnerPubkey)
		if mwk, exists := targetPubkeys[transfer.FromOwnerPubkey]; exists {
			targetRolePubkeys[transfer.FromOwnerPubkey] = mwk
			logger.Debugf("%s handleAcceptTransfer - message2 target: transferor | Pubkey: %s",
				constants.LogPrefixService, logmask.Pubkey(transfer.FromOwnerPubkey))
		}

		// Add the transferee (ToOwnerPubkey)
		if mwk, exists := targetPubkeys[transfer.ToOwnerPubkey]; exists {
			targetRolePubkeys[transfer.ToOwnerPubkey] = mwk
			logger.Debugf("%s handleAcceptTransfer - message2 target: transferee | Pubkey: %s",
				constants.LogPrefixService, logmask.Pubkey(transfer.ToOwnerPubkey))
		}

		logger.Debugf("%s handleAcceptTransfer - message2 target user statistics | TotalCount: %d | FromOwner: %s | ToOwner: %s",
			constants.LogPrefixService, len(targetRolePubkeys), logmask.Pubkey(transfer.FromOwnerPubkey), logmask.Pubkey(transfer.ToOwnerPubkey))

		response.Genkey = operatorGenkeyResponse
		return nil
	})

	if err != nil {
		logger.Debugf("%s handleAcceptTransfer - transaction failed | GroupID: %s | ApplyID: %s | Error: %v",
			constants.LogPrefixService, groupID, applyID, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, send two pushes asynchronously (without waiting for the result)
	if len(targetPubkeys) > 0 && s.switchboardHelper != nil {
		logger.Debugf("%s handleAcceptTransfer - preparing to send Switchboard notifications asynchronously | GroupID: %s | TargetCount: %d | NewOwner: %s | ApplyID: %s",
			constants.LogPrefixService, groupID, len(targetPubkeys), logmask.Pubkey(operatorPubkey), applyID)

		// First push: group data change notification (pushed to all active members)
		logger.Debugf("%s handleAcceptTransfer - push 1: group data change | GroupID: %s | Action: %s | TargetCount: %d",
			constants.LogPrefixService, groupID, message1.Action, len(targetPubkeys))
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message1)

		// Second push: transfer request status notification (pushed only to the transferor and the transferee)
		if len(targetRolePubkeys) > 0 {
			logger.Debugf("%s handleAcceptTransfer - push 2: transfer request status | ApplyID: %s | Status: %s | Action: %s | TargetCount: %d (pushed only to the transferor and the transferee)",
				constants.LogPrefixService, applyID, constants.TransferStatusAccepted, message2.Action, len(targetRolePubkeys))
			s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetRolePubkeys, message2)
		}
	}

	// Push server: accepting the group transfer -> push to the original group owner
	var acceptExpiredAtStr string
	if transfer.ExpiresAt != nil {
		acceptExpiredAtStr = strconv.FormatInt(*transfer.ExpiresAt, 10)
	}
	pushserver.PushGroupMessageAsync(s.config, pushserver.PushGroupMessageParams{
		RecipientPubkey: transfer.FromOwnerPubkey,
		SenderPubkey:    operatorPubkey,
		NotificationKey: constants.GroupTransferSuccessKey,
		GroupInfo: pushserver.GroupInfo{
			GroupID:      groupID,
			ApplyID:      applyID,
			ExpiredAt:    acceptExpiredAtStr,
			Status:       constants.TransferStatusAccepted,
			TargetPubkey: transfer.ToOwnerPubkey,
		},
	})

	logger.Debugf("%s handleAcceptTransfer - transfer accepted | GroupID: %s | FromOwner: %s -> ToOwner: %s | ApplyID: %s | version change [Member: %d, Genkey: %d, Metadata: %d]",
		constants.LogPrefixService, groupID, logmask.Pubkey(transfer.FromOwnerPubkey), logmask.Pubkey(operatorPubkey), applyID, newMemberVer, newGenkeyVer, newMetadataVer)
	return response, nil
}

// handleRejectTransfer handles rejecting the transfer request
func (s *GroupOwnerTransferService) handleRejectTransfer(
	apiCtx *apicontext.ApiContext,
	groupID string,
	applyID string,
	currentPubkey string,
	transfer *modelGorm.GroupOwnerTransfer,
	params req.PostOwnerTransferHandleParams,
) (res.PostOwnerTransferHandleResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s handleRejectTransfer - Start, ApplyID: %s", constants.LogPrefixService, applyID)

	var response res.PostOwnerTransferHandleResponseData
	// Variables used for asynchronous pushes outside the Tx
	var rejectNotifyTargets []string
	var rejectNotifyData json.RawMessage

	// 1. Verify current user is the target
	if currentPubkey != transfer.ToOwnerPubkey {
		logger.Debugf("%s handleRejectTransfer - Current user is not the target, Expected: %s, Got: %s",
			constants.LogPrefixService, logmask.Pubkey(transfer.ToOwnerPubkey), logmask.Pubkey(currentPubkey))
		return response, xerror.NewWithField(xerror.PermissionDenied.Code, "pubkey", constants.ErrMsgOnlyTargetCanReject)
	}

	// 1.1 Verify that the operator is still an active group member (safeguard: prevents operating a transfer after leaving the group)
	activeMember, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, currentPubkey)
	if err != nil {
		logger.Debugf("%s handleRejectTransfer - failed to query membership: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("handleRejectTransfer - failed to query membership: %w", err))
	}
	if activeMember == nil {
		logger.Debugf("%s handleRejectTransfer - operator is no longer an active group member | GroupID: %s | Pubkey: %s",
			constants.LogPrefixService, groupID, logmask.Pubkey(currentPubkey))
		return response, xerror.OwnerTransferInvalidated
	}

	// 2. Execute in transaction
	err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return xerror.GroupNotFound
			}
			return err
		}

		mismatchVersions := map[string]int64{}
		if params.VersionNumber.MemberVer != group.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = group.MemberVer
		}
		if params.VersionNumber.GenkeyVer != group.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = group.GenkeyVer
		}
		if params.VersionNumber.MetadataVer != group.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = group.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s handleRejectTransfer - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		now := time.Now().UnixMilli()
		traceID := apiCtx.GetTraceId()

		// 2.1 Update transfer status to rejected
		updateTransfer := &modelGorm.GroupOwnerTransfer{
			TransferID:    applyID,
			Status:        constants.TransferStatusRejected,
			RejectedAt:    &now,
			RejectTraceID: &traceID,
		}

		if err := s.groupOwnerRepo.UpdateTransferStatusWithTx(apiCtx, tx, updateTransfer); err != nil {
			logger.Debugf("%s handleRejectTransfer - Failed to update transfer status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		// reject likewise only updates the status_info of the existing notices.
		if s.groupNoticeService != nil {
			if err := s.groupNoticeService.UpdateOwnerTransferNoticeStatusWithTx(apiCtx, tx, applyID, constants.GroupNoticeStatusRejected, now); err != nil {
				logger.Debugf("%s handleRejectTransfer - Failed to update owner transfer notices: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 2.2 Send Nostr events (inside the transaction, synchronously)
		if len(params.EventList) > 0 {
			if s.groupService == nil {
				logger.Warnf("%s handleRejectTransfer - groupService is nil, skip Nostr events", constants.LogPrefixService)
			} else if err := s.groupService.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s handleRejectTransfer - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// Build the push data, sent outside the Tx after the Tx commits
		// Push to all devices of the original group owner (FromOwnerPubkey) and the transferee (ToOwnerPubkey)
		// Although the transferee is the one performing the reject, their other devices still need to sync the status change
		notificationData := buildOwnerTransferNotification(groupID,
			res.PostOwnerTransferRequestResponseData{
				VersionNumber: res.VersionNumber{
					MemberVer:   group.MemberVer,
					GenkeyVer:   group.GenkeyVer,
					MetadataVer: group.MetadataVer,
				},
				ApplyID:      applyID,
				TargetPubkey: transfer.ToOwnerPubkey,
				Status:       constants.TransferStatusRejected,
			})
		jsonData, err := json.Marshal(notificationData)
		if err != nil {
			logger.Warnf("%s handleRejectTransfer - Failed to serialize notification message, Error: %v",
				constants.LogPrefixService, log.SafeErr(err))
			return nil
		}
		rejectNotifyTargets = uniqueNonEmptyStrings(transfer.FromOwnerPubkey, transfer.ToOwnerPubkey)
		rejectNotifyData = jsonData

		return nil
	})

	if err != nil {
		return response, err
	}
	// Start the goroutine only after the Tx commits
	if len(rejectNotifyTargets) > 0 && len(rejectNotifyData) > 0 {
		logger.Debugf("%s handleRejectTransfer - WS push: GroupID=%s ApplyID=%s status=rejected targetCount=%d", constants.LogPrefixService, groupID, applyID, len(rejectNotifyTargets))
		go s.sendOwnerTransferNotification(apiCtx.Detach(), rejectNotifyTargets, rejectNotifyData)
	}
	// Push server: rejecting the group transfer -> push to the original group owner
	var rejectExpiredAtStr string
	if transfer.ExpiresAt != nil {
		rejectExpiredAtStr = strconv.FormatInt(*transfer.ExpiresAt, 10)
	}
	pushserver.PushGroupMessageAsync(s.config, pushserver.PushGroupMessageParams{
		RecipientPubkey: transfer.FromOwnerPubkey,
		SenderPubkey:    currentPubkey,
		NotificationKey: constants.GroupTransferDeclinedKey,
		GroupInfo: pushserver.GroupInfo{
			GroupID:      groupID,
			ApplyID:      applyID,
			ExpiredAt:    rejectExpiredAtStr,
			Status:       constants.TransferStatusRejected,
			TargetPubkey: transfer.ToOwnerPubkey,
		},
	})

	logger.Debugf("%s handleRejectTransfer - Transfer rejected successfully", constants.LogPrefixService)
	return response, nil
}

// handleCancelTransfer handles the group owner cancelling the transfer request
func (s *GroupOwnerTransferService) handleCancelTransfer(
	apiCtx *apicontext.ApiContext,
	groupID string,
	applyID string,
	currentPubkey string,
	transfer *modelGorm.GroupOwnerTransfer,
	params req.PostOwnerTransferHandleParams,
) (res.PostOwnerTransferHandleResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s handleCancelTransfer - Start, ApplyID: %s", constants.LogPrefixService, applyID)

	var response res.PostOwnerTransferHandleResponseData
	// Variables used for asynchronous pushes outside the Tx
	var cancelNotifyTargets []string
	var cancelNotifyData json.RawMessage

	// 1. Verify current user is the original owner
	if currentPubkey != transfer.FromOwnerPubkey {
		logger.Debugf("%s handleCancelTransfer - Current user is not the original owner, Expected: %s, Got: %s",
			constants.LogPrefixService, logmask.Pubkey(transfer.FromOwnerPubkey), logmask.Pubkey(currentPubkey))
		return response, xerror.NewWithField(xerror.PermissionDenied.Code, "pubkey", constants.ErrMsgOnlyOwnerCanCancel)
	}

	// 2. Execute in transaction
	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return xerror.GroupNotFound
			}
			return err
		}

		mismatchVersions := map[string]int64{}
		if params.VersionNumber.MemberVer != group.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = group.MemberVer
		}
		if params.VersionNumber.GenkeyVer != group.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = group.GenkeyVer
		}
		if params.VersionNumber.MetadataVer != group.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = group.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s handleCancelTransfer - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		now := time.Now().UnixMilli()

		// 2.1 Update transfer status to canceled
		updateTransfer := &modelGorm.GroupOwnerTransfer{
			TransferID: applyID,
			Status:     constants.TransferStatusCanceled,
			CanceledAt: &now,
			// Note: No CancelTraceID field in the model
		}

		if err := s.groupOwnerRepo.UpdateTransferStatusWithTx(apiCtx, tx, updateTransfer); err != nil {
			logger.Debugf("%s handleCancelTransfer - Failed to update transfer status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		// cancel does not create a new notice, and only changes the old notices of both parties to canceled.
		if s.groupNoticeService != nil {
			if err := s.groupNoticeService.UpdateOwnerTransferNoticeStatusWithTx(apiCtx, tx, applyID, constants.GroupNoticeStatusCanceled, now); err != nil {
				logger.Debugf("%s handleCancelTransfer - Failed to update owner transfer notices: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 2.2 Send Nostr events (inside the transaction, synchronously)
		if len(params.EventList) > 0 {
			if s.groupService == nil {
				logger.Warnf("%s handleCancelTransfer - groupService is nil, skip Nostr events", constants.LogPrefixService)
			} else if err := s.groupService.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s handleCancelTransfer - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// Build the push data, sent outside the Tx after the Tx commits
		notificationData := buildOwnerTransferNotification(groupID,
			res.PostOwnerTransferRequestResponseData{
				VersionNumber: res.VersionNumber{
					MemberVer:   group.MemberVer,
					GenkeyVer:   group.GenkeyVer,
					MetadataVer: group.MetadataVer,
				},
				ApplyID:      applyID,
				TargetPubkey: transfer.ToOwnerPubkey,
				Status:       constants.TransferStatusCanceled,
			})
		jsonData, err := json.Marshal(notificationData)
		if err != nil {
			logger.Warnf("%s handleCancelTransfer - Failed to serialize notification message, Error: %v",
				constants.LogPrefixService, log.SafeErr(err))
			return nil
		}
		cancelNotifyTargets = uniqueNonEmptyStrings(transfer.FromOwnerPubkey, transfer.ToOwnerPubkey)
		cancelNotifyData = jsonData

		return nil
	})

	if err != nil {
		return response, err
	}
	// Start the goroutine only after the Tx commits
	if len(cancelNotifyTargets) > 0 && len(cancelNotifyData) > 0 {
		go s.sendOwnerTransferNotification(apiCtx.Detach(), cancelNotifyTargets, cancelNotifyData)
	}

	logger.Debugf("%s handleCancelTransfer - Transfer canceled successfully", constants.LogPrefixService)
	return response, nil
}

// HandleOwnerTransfer: the transferee handles the transfer request (accept or reject), or the group owner cancels the transfer
func (s *GroupOwnerTransferService) HandleOwnerTransfer(
	apiCtx *apicontext.ApiContext,
	groupID string,
	applyID string,
	params req.PostOwnerTransferHandleParams,
) (interface{}, error) {
	subCtx := apiCtx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	logger.Debugf("%s HandleOwnerTransfer - Start processing transfer request, GroupID: %s, ApplyID: %s, Action: %s",
		constants.LogPrefixService, groupID, applyID, params.Action)

	var response res.PostOwnerTransferHandleResponseData

	// 1. Get current user pubkey
	currentPubkey := apiCtx.GetPubkey()
	if currentPubkey == "" {
		logger.Debugf("%s HandleOwnerTransfer - Current pubkey is empty", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}

	// 2. Check if transfer request exists
	transfer, err := s.groupOwnerRepo.GetTransferByID(subCtx, applyID)
	if err != nil {
		logger.Debugf("%s HandleOwnerTransfer - Failed to query transfer: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("HandleOwnerTransfer - Failed to query transfer: %w", err))
	}
	if transfer == nil {
		logger.Debugf("%s HandleOwnerTransfer - Transfer request not found, ApplyID: %s", constants.LogPrefixService, applyID)
		return response, xerror.NewWithField(xerror.OwnerTransferNotFound.Code, "applyId", constants.ErrMsgTransferNotFound)
	}

	// 3. Verify group ID matches
	if transfer.GroupID != groupID {
		logger.Debugf("%s HandleOwnerTransfer - GroupID mismatch, Expected: %s, Got: %s",
			constants.LogPrefixService, transfer.GroupID, groupID)
		return response, xerror.NewWithField(xerror.RequestParamsError.Code, "groupID", constants.ErrMsgGroupIDMismatch)
	}

	// 4. Check if already processed (canceled/rejected/expired/accepted -> the transfer is no longer valid)
	if transfer.Status != constants.TransferStatusPending {
		logger.Debugf("%s HandleOwnerTransfer - Transfer already processed, Status: %s", constants.LogPrefixService, transfer.Status)
		return response, xerror.OwnerTransferInvalidated
	}

	// 4.1 Check if transfer has expired (the case where cron has not scanned it yet)
	// Run the expiry handling proactively (same logic as cron: conditional DB update + Notice + WebSocket + push server)
	if transfer.ExpiresAt != nil && *transfer.ExpiresAt < time.Now().UnixMilli() {
		logger.Debugf("%s HandleOwnerTransfer - Transfer has expired, ApplyID: %s, ExpiresAt: %d, running expiry handling proactively",
			constants.LogPrefixService, applyID, *transfer.ExpiresAt)

		// DB: pending -> expired (conditional update, to avoid duplicate handling with cron)
		updated, err := s.groupOwnerRepo.UpdatePendingTransferStatus(subCtx, &modelGorm.GroupOwnerTransfer{
			TransferID: applyID,
			Status:     constants.TransferStatusExpired,
		})
		if err != nil {
			logger.Debugf("%s HandleOwnerTransfer - failed to update the expired status: %v", constants.LogPrefixService, log.SafeErr(err))
			// DB failed, skip the push and leave it to cron as the fallback
			return response, xerror.OwnerTransferInvalidated
		}

		if updated {
			// This time pending -> expired succeeded, run Notice + WebSocket + push server
			transfer.Status = constants.TransferStatusExpired
			s.ProcessExpiredTransfer(subCtx, transfer)
		} else {
			// Already handled by another flow (cron), skip the push
			logger.Debugf("%s HandleOwnerTransfer - Transfer already processed by cron, skip push, ApplyID: %s",
				constants.LogPrefixService, applyID)
		}

		return response, xerror.OwnerTransferInvalidated
	}

	// 5. Route to different handlers based on action
	switch params.Action {
	case constants.OwnerTransferActionAccept:
		return s.handleAcceptTransfer(subCtx, groupID, applyID, currentPubkey, transfer, params)
	case constants.OwnerTransferActionReject:
		if _, err := s.handleRejectTransfer(subCtx, groupID, applyID, currentPubkey, transfer, params); err != nil {
			return response, err
		}
		return struct{}{}, nil
	case constants.OwnerTransferActionCancel:
		if _, err := s.handleCancelTransfer(subCtx, groupID, applyID, currentPubkey, transfer, params); err != nil {
			return response, err
		}
		return struct{}{}, nil
	default:
		logger.Debugf("%s HandleOwnerTransfer - Invalid action: %s", constants.LogPrefixService, params.Action)
		return response, xerror.NewWithField(xerror.RequestParamsError.Code, "action", constants.ErrMsgInvalidAction)
	}
}

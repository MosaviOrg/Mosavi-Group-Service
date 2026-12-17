package service

import (
	"errors"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// DisbandGroup disbands a group
//
// Description:
//
//	Disbands the group and marks all members as left
//
// Permission requirements:
//   - the operator must be the group owner (group.owner_pubkey)
//
// Main flow:
//  1. Verify that the group exists and is not disbanded
//  2. Verify that the operator is the group owner
//  3. Verify the version numbers
//  4. Get the current active member list
//  5. In the transaction:
//     a) update the groups table: disbanded=true, version numbers incremented
//     b) batch update the group_members table: set left_ver and left_at
//     c) create the group_metadata_history record
//     d) write group_change_log (one each for member/genkey/metadata)
//  6. Send Nostr events asynchronously
//  7. Send Switchboard notifications concurrently to all members
//  8. Return the response
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - groupID: group ID
//   - params: disband group request parameters
//
// Returns:
//   - res.PostDisbandGroupResponseData: response data
//   - error: error information
func (s *GroupService) DisbandGroup(apiCtx *apicontext.ApiContext, groupID string, params req.PostDisbandGroupParams) (res.PostDisbandGroupResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s DisbandGroup - start disbanding group, GroupID: %s", constants.LogPrefixService, groupID)

	var response res.PostDisbandGroupResponseData
	var group *modelGorm.Group

	// Get the operator public key from the ApiContext
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s DisbandGroup - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	// 1. Version numbers and permissions are validated and computed inside the transaction
	var newMemberVer, newGenkeyVer, newMetadataVer int64
	disbandedAt := time.Now().UnixMilli()

	// 5. Run all database operations in the transaction
	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		var lockedGroup modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&lockedGroup).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return xerror.GroupNotFound
			}
			return err
		}

		if lockedGroup.Disbanded {
			logger.Debugf("%s DisbandGroup - group is disbanded, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.GroupAlreadyDisbanded
		}

		if lockedGroup.OwnerPubkey != operatorPubkey {
			logger.Debugf("%s DisbandGroup - operator is not the group owner, OperatorPubkey: %s, OwnerPubkey: %s",
				constants.LogPrefixService, logmask.Pubkey(operatorPubkey), logmask.Pubkey(lockedGroup.OwnerPubkey))
			return xerror.NotGroupOwner
		}

		mismatchVersions := map[string]int64{}
		if params.VersionNumber.MemberVer != lockedGroup.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = lockedGroup.MemberVer
		}
		if params.VersionNumber.GenkeyVer != lockedGroup.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = lockedGroup.GenkeyVer
		}
		if params.VersionNumber.MetadataVer != lockedGroup.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = lockedGroup.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s DisbandGroup - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionDisbandGroup, &lockedGroup)
		group = &lockedGroup

		// 5.1 Get the current active member list (for later notifications)
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s DisbandGroup - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.2 Update the groups table: disbanded=true, version numbers incremented
		if err := s.groupRepo.UpdateDisbandedWithTx(apiCtx, tx, groupID, newMemberVer, newGenkeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s DisbandGroup - failed to update group disband status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s DisbandGroup - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.3 Get the latest metadata history record (used to build leftInfo)
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s DisbandGroup - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Prepare the default values of the inherited fields
		var nameEnc, pictureEnc, noticeEnc, encryptPubkey string
		var burnAfterRead datatypes.JSON
		if latestMetadata != nil {
			nameEnc = latestMetadata.NameEnc
			pictureEnc = latestMetadata.PictureEnc
			noticeEnc = latestMetadata.NoticeEnc
			encryptPubkey = latestMetadata.EncryptPubkeyForMetadata
			burnAfterRead = latestMetadata.BurnAfterRead
		}

		// 5.4 Batch update the group_members table: set left_ver, left_at and left_info
		if len(groupMembers) > 0 {
			memberPubkeys := make([]string, 0, len(groupMembers))
			for _, member := range groupMembers {
				memberPubkeys = append(memberPubkeys, member.MemberPubkey)
			}

			// Build leftInfo (a snapshot of the group metadata before the disband)
			leftInfo := datatypes.JSON(mustMarshal(dto.MemberLeftInfo{
				GroupID:     groupID,
				MetadataVer: newMetadataVer,  // use the version number after the disband
				GenkeyVer:   group.GenkeyVer, // use the version number before the disband
				MemberVer:   group.MemberVer, // use the version number before the disband
			}))

			if _, err := s.groupMemberRepo.UpdateLeftStatusBatch(apiCtx, tx, groupID, memberPubkeys, params.VersionNumber.MemberVer, disbandedAt, leftInfo); err != nil {
				logger.Debugf("%s DisbandGroup - failed to batch update member leave status: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			logger.Debugf("%s DisbandGroup - marked %d members as left", constants.LogPrefixService, len(memberPubkeys))
		}

		// 5.5 Create the group_metadata_history record
		metadataHistory := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  nameEnc,
			PictureEnc:               pictureEnc,
			NoticeEnc:                noticeEnc,
			RequireReview:            group.RequireReview,
			Disbanded:                true,
			MinAppVersion:            group.MinAppVersion,
			EncryptPubkeyForMetadata: encryptPubkey,
			BurnAfterRead:            burnAfterRead,
		}
		if _, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory); err != nil {
			logger.Debugf("%s DisbandGroup - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.6 Batch write the group_change_log table
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		changeInfos := GetChangedVersions(constants.ActionDisbandGroup, group)
		traceID := apiCtx.GetTraceId()

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionDisbandGroup}))

		for _, changeInfo := range changeInfos {
			changeLogs = append(changeLogs, modelGorm.GroupChangeLog{
				TraceID:     traceID,
				GroupID:     groupID,
				Ver:         changeInfo.NewVer,
				ChangeType:  changeInfo.ChangeType,
				ActorPubkey: operatorPubkey,
				Payload:     payload,
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s DisbandGroup - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.7 Send Nostr events asynchronously
		if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s DisbandGroup - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.8 Send Switchboard pushes
		// Build the targetPubkeys map (DisbandGroup needs no genkey)
		targetPubkeys := make(map[string]*MemberWithKey)
		for _, member := range groupMembers {
			if member.MemberPubkey == operatorPubkey {
				continue // exclude the operator
			}
			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   "", // DisbandGroup needs no genkey
				OperatorPubkey: operatorPubkey,
			}
		}

		// Build the message
		message := dto.Message[dto.DisbandOperationData]{
			Action: constants.ActionDisbandGroup,
			Data: dto.DisbandOperationData{
				VersionNumber: dto.VersionNumber{
					MemberVer:   newMemberVer,
					GenkeyVer:   newGenkeyVer,
					MetadataVer: newMetadataVer,
				},
				GroupID:     groupID,
				Owner:       group.OwnerPubkey,
				Disbanded:   true,
				DisbandedAt: disbandedAt,
			},
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)

		return nil
	})
	if err != nil {
		logger.Debugf("%s DisbandGroup - failed to disband group: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	// 6. Build the response
	response = res.PostDisbandGroupResponseData{
		GroupID: groupID,
		VersionNumber: res.VersionNumber{
			MemberVer:   newMemberVer,
			GenkeyVer:   newGenkeyVer,
			MetadataVer: newMetadataVer,
		},
		Owner:       group.OwnerPubkey,
		Disbanded:   true,
		DisbandedAt: disbandedAt,
	}

	logger.Debugf("%s DisbandGroup - group disbanded, GroupID: %s, version numbers MemberVer: %d->%d, GenkeyVer: %d->%d, MetadataVer: %d->%d",
		constants.LogPrefixService, groupID, group.MemberVer, newMemberVer,
		group.GenkeyVer, newGenkeyVer, group.MetadataVer, newMetadataVer)
	return response, nil
}

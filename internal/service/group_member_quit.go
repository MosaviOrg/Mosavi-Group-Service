package service

import (
	"database/sql"
	"encoding/json"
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

// QuitMember handles a member leaving the group voluntarily
func (s *GroupService) QuitMember(apiCtx *apicontext.ApiContext, groupID string, params req.PostMemberQuitParams) (res.PostMemberQuitResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s QuitMember - start handling member leave, GroupID: %s", constants.LogPrefixService, groupID)

	var response res.PostMemberQuitResponseData
	var forwardMembers []*modelGorm.GroupMember
	var forwardQuitMsg dto.QuitGroupMessageData
	var forwardMemberGenkeyMap map[string]*dto.Genkey

	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s QuitMember - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("%s QuitMember - group does not exist: %s", constants.LogPrefixService, groupID)
				return xerror.GroupNotFound
			}
			logger.Debugf("%s QuitMember - failed to query group: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if group.Disbanded {
			logger.Debugf("%s QuitMember - group is disbanded: %s", constants.LogPrefixService, groupID)
			return xerror.Newf(xerror.RequestParamsError.Code, "group is disbanded")
		}

		if group.OwnerPubkey == operatorPubkey {
			logger.Debugf("%s QuitMember - the group owner cannot leave the group: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
			return xerror.Newf(xerror.RequestParamsError.Code, "owner cannot quit group")
		}

		// Validate that the member is active
		var activeMember modelGorm.GroupMember
		if err := tx.Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, operatorPubkey).
			First(&activeMember).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("%s QuitMember - not an active member, returning directly: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
				return nil
			}
			return err
		}

		// Whether an admin
		var role modelGorm.GroupRole
		isAdmin := false
		if err := tx.Where("group_id = ? AND member_pubkey = ? AND role_id = ?", groupID, operatorPubkey, constants.RoleAdmin).
			First(&role).Error; err == nil {
			isAdmin = true
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		now := time.Now().UnixMilli()
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionMemberQuit}))

		if !isAdmin {
			newMemberVer := group.MemberVer + 1

			updatedMembers, err := s.groupMemberRepo.UpdateLeftStatusBatch(apiCtx, tx, groupID, []string{operatorPubkey}, newMemberVer, now, nil)
			if err != nil {
				logger.Debugf("%s QuitMember - failed to update member leave status: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if len(updatedMembers) == 0 {
				return xerror.MemberNotFound
			}

			if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, group.GenkeyVer, group.MetadataVer); err != nil {
				logger.Debugf("%s QuitMember - failed to update version numbers: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, true); err != nil {
				logger.Debugf("%s QuitMember - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			changeLogs := []modelGorm.GroupChangeLog{
				{
					TraceID:     apiCtx.GetTraceId(),
					GroupID:     groupID,
					Ver:         newMemberVer,
					ChangeType:  constants.ChangeTypeMember,
					ActorPubkey: operatorPubkey,
					Payload:     payload,
				},
			}
			if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
				logger.Debugf("%s QuitMember - failed to write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			var adminList []string
			if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
				logger.Errorf("%s QuitMember - failed to deserialize admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
				adminList = []string{}
			}

			groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
			if err != nil {
				logger.Debugf("%s QuitMember - failed to query member list: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			var metadata modelGorm.GroupMetadataHistory
			if err := tx.Where("group_id = ? AND ver = ?", groupID, group.MetadataVer).
				First(&metadata).Error; err != nil {
				logger.Debugf("%s QuitMember - failed to query metadata: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			memberPubkeys := make([]string, 0, len(groupMembers))
			for _, member := range groupMembers {
				memberPubkeys = append(memberPubkeys, member.MemberPubkey)
			}

			var genKeys []modelGorm.GroupGenKey
			memberGenkeyMap := make(map[string]*dto.Genkey, len(memberPubkeys))
			if len(memberPubkeys) > 0 {
				if err := tx.Where("group_id = ? AND ver = ? AND member_pubkey IN ?", groupID, group.GenkeyVer, memberPubkeys).
					Find(&genKeys).Error; err != nil {
					logger.Debugf("%s QuitMember - failed to query genkey: %v", constants.LogPrefixService, log.SafeErr(err))
					return err
				}
				for _, genKey := range genKeys {
					var encryptPubkey sql.NullString
					err := tx.Table(tableName).
						Select("member_encrypt_pubkey").
						Where("group_id = ? AND trace_id = ? AND change_type = ?", groupID, genKey.TraceID, constants.ChangeTypeGenkey).
						Limit(1).
						Scan(&encryptPubkey).Error
					if err != nil {
						logger.Warnf("%s QuitMember - failed to query member_encrypt_pubkey, GroupID: %s, TraceID: %s, Error: %v",
							constants.LogPrefixService, groupID, genKey.TraceID, log.SafeErr(err))
					}
					useEncryptPubkey := encryptPubkey.String
					if !encryptPubkey.Valid {
						useEncryptPubkey = ""
					}
					if useEncryptPubkey == "" {
						useEncryptPubkey = genKey.MemberPubkey
					}
					memberGenkeyMap[genKey.MemberPubkey] = &dto.Genkey{
						EncryptedKey:  genKey.EncryptedKey,
						EncryptPubkey: useEncryptPubkey,
					}
				}
			}

			forwardMembers = groupMembers
			forwardMemberGenkeyMap = memberGenkeyMap
			forwardQuitMsg = dto.QuitGroupMessageData{
				VersionNumber: dto.VersionNumber{
					MemberVer:   newMemberVer,
					GenkeyVer:   group.GenkeyVer,
					MetadataVer: group.MetadataVer,
				},
				IsAdminQuit: isAdmin,
				GroupID:     groupID,
				LeftPubkey:  operatorPubkey,
				AdminList:   adminList,
				Metadata: dto.GroupMetadata{
					EncryptedMetadata: [][]string{
						{constants.MetadataFieldName, metadata.NameEnc},
						{constants.MetadataFieldPicture, metadata.PictureEnc},
						{constants.MetadataFieldNotice, metadata.NoticeEnc},
					},
					RequireReview:         metadata.RequireReview,
					Disbanded:             metadata.Disbanded,
					Version:               metadata.MinAppVersion,
					MetadataEncryptPubkey: metadata.EncryptPubkeyForMetadata,
					CreatedAt:             metadata.InsertedAt / 1000,
				},
			}

			if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s QuitMember - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			return nil
		}

		// Validate the parameters of an admin leaving the group
		if params.GenPubkey == "" || len(params.MemberGenkeyList) == 0 || params.Metadata == nil {
			logger.Debugf("%s QuitMember - incomplete parameters for an admin leaving the group", constants.LogPrefixService)
			return xerror.RequestParamsError
		}
		if params.Metadata.MetadataEncryptPubkey == "" {
			logger.Debugf("%s QuitMember - metadataEncryptPubkey is empty", constants.LogPrefixService)
			return xerror.RequestParamsError
		}
		if len(params.Metadata.EncryptedMetadata) == 0 {
			logger.Debugf("%s QuitMember - encryptedMetadata is empty", constants.LogPrefixService)
			return xerror.RequestParamsError
		}
		// a deployment that has disabled joining without review no longer requires this field (when the switch is off the condition is the same as before the change)
		if !group.RequireReview && params.Metadata.EncryptedGenkeyWithClientKey == "" && !s.noReviewJoinDisabled() {
			logger.Debugf("%s QuitMember - requireReview=false and encryptedGenkeyWithClientKey is empty", constants.LogPrefixService)
			return xerror.RequestParamsError
		}
		for _, memberGenkey := range params.MemberGenkeyList {
			if memberGenkey.Pubkey == "" || memberGenkey.EncryptedKey == "" {
				logger.Debugf("%s QuitMember - memberGenkeyList parameters are incomplete", constants.LogPrefixService)
				return xerror.RequestParamsError
			}
		}
		nameEnc, pictureEnc, noticeEnc := extractMetadataFields(params.Metadata.EncryptedMetadata)
		if nameEnc == "" {
			logger.Debugf("%s QuitMember - encryptedMetadata is missing name", constants.LogPrefixService)
			return xerror.RequestParamsError
		}

		newMemberVer := group.MemberVer + 1
		newGenkeyVer := group.GenkeyVer + 1
		newMetadataVer := group.MetadataVer + 1

		// Build leftInfo (a snapshot of the group metadata before leaving)
		leftInfo := datatypes.JSON(mustMarshal(dto.MemberLeftInfo{
			GroupID:     groupID,
			MetadataVer: group.MetadataVer, // use the version number before leaving
			GenkeyVer:   group.GenkeyVer,   // use the version number before leaving
			MemberVer:   group.MemberVer,   // use the version number before leaving
		}))

		updatedMembers, err := s.groupMemberRepo.UpdateLeftStatusBatch(apiCtx, tx, groupID, []string{operatorPubkey}, newMemberVer, now, leftInfo)
		if err != nil {
			logger.Debugf("%s QuitMember - failed to update member leave status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		if len(updatedMembers) == 0 {
			return xerror.MemberNotFound
		}

		// Update admin_list (admin_ver unchanged)
		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
			logger.Debugf("%s QuitMember - failed to deserialize admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		filtered := make([]string, 0, len(adminList))
		for _, admin := range adminList {
			if admin != operatorPubkey {
				filtered = append(filtered, admin)
			}
		}
		adminListJSON, err := json.Marshal(filtered)
		if err != nil {
			logger.Debugf("%s QuitMember - failed to serialize admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		group.AdminList = adminListJSON
		group.MemberVer = newMemberVer
		group.MetadataVer = newMetadataVer
		group.GenkeyVer = newGenkeyVer
		if err := s.groupRepo.UpdateAdminListWithTx(apiCtx, tx, &group); err != nil {
			logger.Debugf("%s QuitMember - failed to update admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s QuitMember - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRoleRepo.DeleteByMemberPubkeysWithTx(apiCtx, tx, groupID, []string{operatorPubkey}); err != nil {
			logger.Debugf("%s QuitMember - failed to delete admin role: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		traceID := apiCtx.GetTraceId()
		genKeys := make([]*modelGorm.GroupGenKey, 0, len(params.MemberGenkeyList))
		for _, memberGenkey := range params.MemberGenkeyList {
			genKeys = append(genKeys, &modelGorm.GroupGenKey{
				TraceID:      traceID,
				GroupID:      groupID,
				Ver:          newGenkeyVer,
				MemberPubkey: memberGenkey.Pubkey,
				EncryptedKey: memberGenkey.EncryptedKey,
			})
		}
		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s QuitMember - failed to batch create genkeys: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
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
		}

		// Handle the BurnAfterRead field (serialized and stored only when non-empty)
		if params.Metadata.BurnAfterRead != nil {
			jsonBytes, err := json.Marshal(params.Metadata.BurnAfterRead)
			if err != nil {
				logger.Debugf("%s QuitMember - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
				return xerror.RequestParamsError
			}
			metadataHistory.BurnAfterRead = jsonBytes
		}

		createdMetadata, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory)
		if err != nil {
			logger.Debugf("%s QuitMember - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) { // not saved when the switch is on
			clientGenKey := &modelGorm.GroupClientGenKey{
				GroupID:       groupID,
				Ver:           newGenkeyVer,
				EncryptPubkey: operatorPubkey,
				EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
				TraceID:       &traceID,
			}
			if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
				logger.Debugf("%s QuitMember - failed to save client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// Validate gen_pubkey uniqueness
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, newGenkeyVer); err != nil {
			return err
		}

		genPubkey := params.GenPubkey
		changeLogs := []modelGorm.GroupChangeLog{
			{
				TraceID:     traceID,
				GroupID:     groupID,
				Ver:         newMemberVer,
				ChangeType:  constants.ChangeTypeMember,
				ActorPubkey: operatorPubkey,
				Payload:     payload,
			},
			{
				TraceID:             traceID,
				GroupID:             groupID,
				Ver:                 newGenkeyVer,
				ChangeType:          constants.ChangeTypeGenkey,
				ActorPubkey:         operatorPubkey,
				GenPubkey:           &genPubkey,
				MemberEncryptPubkey: &operatorPubkey,
				Payload:             payload,
			},
			{
				TraceID:     traceID,
				GroupID:     groupID,
				Ver:         newMetadataVer,
				ChangeType:  constants.ChangeTypeMetadata,
				ActorPubkey: operatorPubkey,
				Payload:     payload,
			},
		}
		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s QuitMember - failed to write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s QuitMember - failed to query member list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		memberPubkeys := make([]string, 0, len(groupMembers))
		for _, member := range groupMembers {
			memberPubkeys = append(memberPubkeys, member.MemberPubkey)
		}

		memberGenkeyMap := make(map[string]*dto.Genkey, len(memberPubkeys))
		if len(memberPubkeys) > 0 {
			var genKeys []modelGorm.GroupGenKey
			if err := tx.Where("group_id = ? AND ver = ? AND member_pubkey IN ?", groupID, newGenkeyVer, memberPubkeys).
				Find(&genKeys).Error; err != nil {
				logger.Debugf("%s QuitMember - failed to query genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			var encryptPubkey sql.NullString
			err := tx.Table(tableName).
				Select("member_encrypt_pubkey").
				Where("group_id = ? AND trace_id = ? AND change_type = ?", groupID, traceID, constants.ChangeTypeGenkey).
				Limit(1).
				Scan(&encryptPubkey).Error
			if err != nil {
				logger.Warnf("%s QuitMember - failed to query member_encrypt_pubkey, GroupID: %s, TraceID: %s, Error: %v",
					constants.LogPrefixService, groupID, traceID, log.SafeErr(err))
			}

			for _, genKey := range genKeys {
				useEncryptPubkey := encryptPubkey.String
				if !encryptPubkey.Valid {
					useEncryptPubkey = ""
				}
				if useEncryptPubkey == "" {
					useEncryptPubkey = operatorPubkey
				}
				memberGenkeyMap[genKey.MemberPubkey] = &dto.Genkey{
					EncryptedKey:  genKey.EncryptedKey,
					EncryptPubkey: useEncryptPubkey,
				}
			}
		}

		var burnAfterReadDTO *dto.BurnAfterReadDTO
		if len(createdMetadata.BurnAfterRead) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(createdMetadata.BurnAfterRead, &bar); err == nil {
				burnAfterReadDTO = &dto.BurnAfterReadDTO{Type: bar.Type, TTL: bar.TTL}
			}
		}

		forwardMembers = groupMembers
		forwardMemberGenkeyMap = memberGenkeyMap
		forwardQuitMsg = dto.QuitGroupMessageData{
			VersionNumber: dto.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   group.GenkeyVer,
				MetadataVer: group.MetadataVer,
			},
			IsAdminQuit: isAdmin,
			GroupID:     groupID,
			LeftPubkey:  operatorPubkey,
			AdminList:   filtered,
			Metadata: dto.GroupMetadata{
				EncryptedMetadata: [][]string{
					{constants.MetadataFieldName, createdMetadata.NameEnc},
					{constants.MetadataFieldPicture, createdMetadata.PictureEnc},
					{constants.MetadataFieldNotice, createdMetadata.NoticeEnc},
				},
				RequireReview:         createdMetadata.RequireReview,
				Disbanded:             createdMetadata.Disbanded,
				Version:               createdMetadata.MinAppVersion,
				MetadataEncryptPubkey: createdMetadata.EncryptPubkeyForMetadata,
				CreatedAt:             createdMetadata.InsertedAt / 1000,
				BurnAfterRead:         burnAfterReadDTO,
			},
		}

		if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s QuitMember - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		logger.Debugf("%s QuitMember - failed to leave the group: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	// After the transaction succeeds, check whether the member who left is the transferee of a pending transfer, and if so cancel the transfer
	s.expirePendingTransferForMember(apiCtx, groupID, []string{operatorPubkey})

	// Send Switchboard pushes
	if len(forwardMembers) > 0 {
		// Build the targetPubkeys map
		targetPubkeys := make(map[string]*MemberWithKey)
		for _, member := range forwardMembers {
			// Find the genkey of this member
			var encryptedKey string
			var encryptPubkey string
			if genkey, ok := forwardMemberGenkeyMap[member.MemberPubkey]; ok {
				encryptedKey = genkey.EncryptedKey
				encryptPubkey = genkey.EncryptPubkey
			}

			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   encryptedKey,
				OperatorPubkey: encryptPubkey,
			}
		}

		// Build the message
		message := dto.Message[dto.QuitGroupMessageData]{
			Action: constants.ActionMemberQuit,
			Data:   forwardQuitMsg,
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)
	}
	// Push to the member who left voluntarily
	targetOperator := make(map[string]*MemberWithKey)
	targetOperator[operatorPubkey] = &MemberWithKey{
		Member:         &modelGorm.GroupMember{},
		EncryptedKey:   "",
		OperatorPubkey: "",
	}
	message := dto.Message[dto.QuitGroupMessageData]{
		Action: constants.ActionMemberQuit,
		Data:   forwardQuitMsg,
	}
	s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetOperator, message)

	logger.Debugf("%s QuitMember - left the group, GroupID: %s", constants.LogPrefixService, groupID)
	return response, nil
}

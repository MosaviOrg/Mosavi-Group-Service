package service

import (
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

// InviteMemberNoReview invites members without review
func (s *GroupService) InviteMemberNoReview(apiCtx *apicontext.ApiContext, groupID string, params req.PostMemberInviteNoReviewParams) (res.PostMemberInviteNoReviewResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s InviteMemberNoReview - start inviting members, GroupID: %s", constants.LogPrefixService, groupID)

	var response res.PostMemberInviteNoReviewResponseData

	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s InviteMemberNoReview - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	if params.GenPubkey == "" {
		logger.Debugf("%s InviteMemberNoReview - genPubkey is empty", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}

	if len(params.InviteeGenkeyList) == 0 {
		logger.Debugf("%s InviteMemberNoReview - inviteeGenkeyList is empty", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}

	// Validate the limit on the number of members invited in batch
	if len(params.InviteeGenkeyList) > constants.GroupBatchAddMemberLimit {
		logger.Debugf("%s InviteMemberNoReview - batch invite members count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, len(params.InviteeGenkeyList), constants.GroupBatchAddMemberLimit)
		return response, xerror.BatchSizeLimitExceeded
	}

	inviteeEncryptedMap := make(map[string]string, len(params.InviteeGenkeyList))
	inviteePubkeys := make([]string, 0, len(params.InviteeGenkeyList))
	for _, item := range params.InviteeGenkeyList {
		if item.Pubkey == "" || item.EncryptedKey == "" {
			logger.Debugf("%s InviteMemberNoReview - inviteeGenkeyList parameters are incomplete", constants.LogPrefixService)
			return response, xerror.RequestParamsError
		}
		if existing, ok := inviteeEncryptedMap[item.Pubkey]; ok {
			if existing != item.EncryptedKey {
				logger.Debugf("%s InviteMemberNoReview - duplicate pubkey with inconsistent encryptedKey: %s", constants.LogPrefixService, logmask.Pubkey(item.Pubkey))
				return response, xerror.RequestParamsError
			}
			continue
		}
		inviteeEncryptedMap[item.Pubkey] = item.EncryptedKey
		inviteePubkeys = append(inviteePubkeys, item.Pubkey)
	}

	var versionNumber res.VersionNumber
	memberList := make([]dto.MemberItem, 0, len(inviteePubkeys))
	var forwardTargets []string
	var forwardMembers []*modelGorm.GroupMember
	var forwardOtherMembers []*modelGorm.GroupMember
	var forwardMetadata *modelGorm.GroupMetadataHistory
	var forwardCreateDTO dto.CreateGroupDTO
	var forwardMemberGenkeyMap map[string]*dto.Genkey
	var forwardOtherMemberGenkeyMap map[string]*dto.Genkey
	inviteeSet := make(map[string]struct{}, len(inviteePubkeys))
	for _, pubkey := range inviteePubkeys {
		inviteeSet[pubkey] = struct{}{}
	}

	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("%s InviteMemberNoReview - group does not exist: %s", constants.LogPrefixService, groupID)
				return xerror.GroupNotFound
			}
			logger.Debugf("%s InviteMemberNoReview - failed to query group: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Check that the operator is a member before the version / group state checks: a non-member learns neither the
		// current version nor whether the group requires review or is disbanded
		activeMembers, err := s.groupMemberRepo.GetActiveMembersMap(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to query active members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if !activeMembers[operatorPubkey] {
			logger.Debugf("%s InviteMemberNoReview - operator is not a group member, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
			return xerror.PermissionDenied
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
			logger.Debugf("%s InviteMemberNoReview - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		if group.Disbanded {
			logger.Debugf("%s InviteMemberNoReview - group is disbanded, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.Newf(xerror.RequestParamsError.Code, "group is disbanded")
		}
		if group.RequireReview {
			logger.Debugf("%s InviteMemberNoReview - the group requires review, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.Newf(xerror.PermissionDenied.Code, "group requires review")
		}

		targetPubkeys := make([]string, 0, len(inviteePubkeys))
		for _, pubkey := range inviteePubkeys {
			if activeMembers[pubkey] {
				logger.Debugf("%s InviteMemberNoReview - member is already in the group, skipping: %s", constants.LogPrefixService, logmask.Pubkey(pubkey))
				continue
			}
			targetPubkeys = append(targetPubkeys, pubkey)
		}

		if len(targetPubkeys) == 0 {
			versionNumber = res.VersionNumber{
				MemberVer:   group.MemberVer,
				GenkeyVer:   group.GenkeyVer,
				MetadataVer: group.MetadataVer,
			}
			return nil
		}

		if len(activeMembers)+len(targetPubkeys) > constants.GroupMemberLimit {
			logger.Debugf("%s InviteMemberNoReview - exceeds the group member limit, Active: %d, Invitee: %d, Limit: %d",
				constants.LogPrefixService, len(activeMembers), len(targetPubkeys), constants.GroupMemberLimit)
			return xerror.Newf(xerror.RequestParamsError.Code, "group member limit exceeded")
		}

		// Query the group counts of all invited members in batch (one database query, avoiding O(N) nested queries)
		groupCounts, err := s.groupMemberRepo.BatchCountGroupsByMembersWithTx(apiCtx, tx, targetPubkeys)
		if err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to batch count the users' groups: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Validate UserMaxGroupCount for each invited member
		for _, pubkey := range targetPubkeys {
			userGroupCount := groupCounts[pubkey]
			if userGroupCount >= int64(constants.UserMaxGroupCount) {
				logger.Debugf("%s InviteMemberNoReview - the invited member's group count has reached the limit, Pubkey: %s, Count: %d, Limit: %d",
					constants.LogPrefixService, logmask.Pubkey(pubkey), userGroupCount, constants.UserMaxGroupCount)
				return xerror.UserGroupLimitExceeded
			}
		}

		// Invite rate limit (regular members; the group owner / admins are not limited), see invite_guard.go.
		// After all other checks, so that an invitation rejected by them consumes no quota
		if err := s.joinGuard.CheckInviteRate(apiCtx, groupID, operatorPubkey, targetPubkeys, isOwnerOrAdmin(&group, operatorPubkey)); err != nil {
			return err
		}

		var existingMembers []modelGorm.GroupMember
		if err := tx.Where("group_id = ? AND member_pubkey IN ?", groupID, targetPubkeys).
			Order("id DESC").
			Find(&existingMembers).Error; err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to query historical members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		existingMap := make(map[string]modelGorm.GroupMember, len(existingMembers))
		for _, existing := range existingMembers {
			if _, ok := existingMap[existing.MemberPubkey]; ok {
				continue
			}
			existingMap[existing.MemberPubkey] = existing
		}

		now := time.Now().UnixMilli()
		newMemberVer := group.MemberVer + 1
		newMembers := make([]*modelGorm.GroupMember, 0)

		for _, pubkey := range targetPubkeys {
			if existing, ok := existingMap[pubkey]; ok {
				if err := tx.Model(&modelGorm.GroupMember{}).
					Where("id = ?", existing.ID).
					Updates(map[string]interface{}{
						"join_ver":  newMemberVer,
						"joined_at": now,
						"left_ver":  nil,
						"left_at":   nil,
					}).Error; err != nil {
					logger.Debugf("%s InviteMemberNoReview - failed to update the member as rejoined: %v", constants.LogPrefixService, log.SafeErr(err))
					return err
				}
			} else {
				newMembers = append(newMembers, &modelGorm.GroupMember{
					GroupID:      groupID,
					MemberPubkey: pubkey,
					JoinVer:      newMemberVer,
					JoinedAt:     now,
					LeftVer:      nil,
					LeftAt:       nil,
					Alias:        nil,
				})
			}

			memberList = append(memberList, dto.MemberItem{
				SortID: now,
				Pubkey: pubkey,
			})
		}

		if err := s.groupMemberRepo.BatchCreateWithTx(apiCtx, tx, newMembers); err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to batch insert members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// After inviting members into the group (new join / rejoin), clean up their historical join request records
		if err := s.groupJoinRepo.DeleteByGroupIDAndPubkeysWithTx(apiCtx, tx, groupID, targetPubkeys); err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to delete join requests: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		genKeys := make([]*modelGorm.GroupGenKey, 0, len(targetPubkeys))
		for _, pubkey := range targetPubkeys {
			genKeys = append(genKeys, &modelGorm.GroupGenKey{
				TraceID:      apiCtx.GetTraceId(),
				GroupID:      groupID,
				Ver:          group.GenkeyVer,
				MemberPubkey: pubkey,
				EncryptedKey: inviteeEncryptedMap[pubkey],
			})
		}
		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to batch create genkeys: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, group.GenkeyVer, group.MetadataVer); err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to update version numbers: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, true); err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)

		// Validate gen_pubkey uniqueness
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, group.GenkeyVer); err != nil {
			return err
		}

		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionMemberInviteNoReview}))
		genPubkey := params.GenPubkey
		changeLogs := []modelGorm.GroupChangeLog{
			{
				TraceID:             apiCtx.GetTraceId(),
				GroupID:             groupID,
				Ver:                 newMemberVer,
				ChangeType:          constants.ChangeTypeMember,
				ActorPubkey:         operatorPubkey,
				GenPubkey:           &genPubkey,
				MemberEncryptPubkey: &operatorPubkey,
				Payload:             payload,
			},
			{
				TraceID:             apiCtx.GetTraceId(),
				GroupID:             groupID,
				Ver:                 group.GenkeyVer,
				ChangeType:          constants.ChangeTypeGenkey,
				ActorPubkey:         operatorPubkey,
				GenPubkey:           &genPubkey,
				MemberEncryptPubkey: &operatorPubkey,
				Payload:             payload,
			},
		}
		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Send the Nostr events (inside the transaction, synchronously)
		if len(params.EventList) > 0 {
			if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s InviteMemberNoReview - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		versionNumber = res.VersionNumber{
			MemberVer:   newMemberVer,
			GenkeyVer:   group.GenkeyVer,
			MetadataVer: group.MetadataVer,
		}

		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
			logger.Errorf("%s InviteMemberNoReview - failed to deserialize admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
			adminList = []string{}
		}

		var metadata modelGorm.GroupMetadataHistory
		if err := tx.Where("group_id = ? AND ver = ?", groupID, group.MetadataVer).
			First(&metadata).Error; err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to query metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		targetMembers := make([]*modelGorm.GroupMember, 0, len(targetPubkeys))
		for _, pubkey := range targetPubkeys {
			targetMembers = append(targetMembers, &modelGorm.GroupMember{MemberPubkey: pubkey})
		}

		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s InviteMemberNoReview - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		memberGenkeyMap := make(map[string]*dto.Genkey, len(targetPubkeys))
		if len(targetPubkeys) > 0 {
			var genKeys []modelGorm.GroupGenKey
			if err := tx.Where("group_id = ? AND ver = ? AND trace_id = ? AND member_pubkey IN ?", groupID, group.GenkeyVer, apiCtx.GetTraceId(), targetPubkeys).
				Find(&genKeys).Error; err != nil {
				logger.Debugf("%s InviteMemberNoReview - failed to query genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			var encryptPubkey string
			err := tx.Table(tableName).
				Select("member_encrypt_pubkey").
				Where("group_id = ? AND trace_id = ? AND change_type = ?", groupID, apiCtx.GetTraceId(), constants.ChangeTypeGenkey).
				Limit(1).
				Scan(&encryptPubkey).Error
			if err != nil {
				logger.Warnf("%s InviteMemberNoReview - failed to query member_encrypt_pubkey, GroupID: %s, TraceID: %s, Error: %v",
					constants.LogPrefixService, groupID, apiCtx.GetTraceId(), log.SafeErr(err))
			}

			for _, genKey := range genKeys {
				useEncryptPubkey := encryptPubkey
				if useEncryptPubkey == "" {
					useEncryptPubkey = genKey.MemberPubkey
				}
				memberGenkeyMap[genKey.MemberPubkey] = &dto.Genkey{
					EncryptedKey:  genKey.EncryptedKey,
					EncryptPubkey: useEncryptPubkey,
				}
			}
		}

		forwardTargets = targetPubkeys
		forwardMembers = targetMembers
		forwardMetadata = &metadata
		forwardMemberGenkeyMap = memberGenkeyMap
		forwardCreateDTO = dto.CreateGroupDTO{
			GroupID:       groupID,
			FounderPubkey: group.OwnerPubkey,
			AdminList:     adminList,
			MemberVer:     newMemberVer,
			GenkeyVer:     group.GenkeyVer,
			MetadataVer:   group.MetadataVer,
			MinAppVersion: group.MinAppVersion,
		}

		otherMembers := make([]*modelGorm.GroupMember, 0, len(groupMembers))
		otherPubkeys := make([]string, 0, len(groupMembers))
		for _, member := range groupMembers {
			if _, ok := inviteeSet[member.MemberPubkey]; ok {
				continue
			}
			otherMembers = append(otherMembers, member)
			otherPubkeys = append(otherPubkeys, member.MemberPubkey)
		}
		forwardOtherMembers = otherMembers

		if len(otherPubkeys) > 0 {
			genKeys, err := s.groupKeyRepo.GetGenKeysByGroupIDAndMembersAndVerWithTx(apiCtx, tx, groupID, group.GenkeyVer, otherPubkeys)
			if err != nil {
				logger.Debugf("%s InviteMemberNoReview - failed to query genkeys of other members: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			otherGenkeyMap := make(map[string]*dto.Genkey, len(genKeys))
			for _, genKey := range genKeys {
				var encryptPubkey string
				err := tx.Table(tableName).
					Select("member_encrypt_pubkey").
					Where("group_id = ? AND trace_id = ? AND change_type = ?", groupID, genKey.TraceID, constants.ChangeTypeGenkey).
					Limit(1).
					Scan(&encryptPubkey).Error
				if err != nil {
					logger.Warnf("%s InviteMemberNoReview - failed to query member_encrypt_pubkey, GroupID: %s, TraceID: %s, Error: %v",
						constants.LogPrefixService, groupID, genKey.TraceID, log.SafeErr(err))
				}
				if encryptPubkey == "" {
					encryptPubkey = genKey.MemberPubkey
				}
				otherGenkeyMap[genKey.MemberPubkey] = &dto.Genkey{
					EncryptedKey:  genKey.EncryptedKey,
					EncryptPubkey: encryptPubkey,
				}
			}
			if len(otherGenkeyMap) != len(otherPubkeys) {
				logger.Debugf("%s InviteMemberNoReview - genkey count of other members does not match, Expected: %d, Got: %d",
					constants.LogPrefixService, len(otherPubkeys), len(otherGenkeyMap))
			}
			forwardOtherMemberGenkeyMap = otherGenkeyMap
		}

		return nil
	})
	if err != nil {
		logger.Debugf("%s InviteMemberNoReview - failed to invite members: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group (for the internal API GET /internal/v1/groups/:id/members)
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	if len(forwardTargets) > 0 {
		// Build the targetPubkeys map (sent to the newly invited members)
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

		var burnAfterReadDTO *dto.BurnAfterReadDTO
		if len(forwardMetadata.BurnAfterRead) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(forwardMetadata.BurnAfterRead, &bar); err == nil {
				burnAfterReadDTO = &dto.BurnAfterReadDTO{Type: bar.Type, TTL: bar.TTL}
			}
		}

		// Build the message data
		messageData := dto.GroupMessageData{
			VersionNumber: dto.VersionNumber{
				MemberVer:   forwardCreateDTO.MemberVer,
				GenkeyVer:   forwardCreateDTO.GenkeyVer,
				MetadataVer: forwardCreateDTO.MetadataVer,
			},
			GroupID:   groupID,
			Owner:     forwardCreateDTO.FounderPubkey,
			AdminList: forwardCreateDTO.AdminList,
			Genkey:    nil, // set separately for each member when pushing
			Metadata: dto.GroupMetadata{
				EncryptedMetadata: [][]string{
					{constants.MetadataFieldName, forwardMetadata.NameEnc},
					{constants.MetadataFieldPicture, forwardMetadata.PictureEnc},
					{constants.MetadataFieldNotice, forwardMetadata.NoticeEnc},
				},
				RequireReview:         forwardMetadata.RequireReview,
				Disbanded:             forwardMetadata.Disbanded,
				Version:               forwardMetadata.MinAppVersion,
				MetadataEncryptPubkey: forwardMetadata.EncryptPubkeyForMetadata,
				CreatedAt:             forwardMetadata.InsertedAt / 1000,
				BurnAfterRead:         burnAfterReadDTO,
			},
		}

		// Build the message
		message := dto.Message[dto.GroupMessageData]{
			Action: constants.ActionMemberInviteNoReview,
			Data:   messageData,
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)
	}

	if len(forwardOtherMembers) > 0 {
		// Build the targetPubkeys map (sent to the other existing members)
		targetPubkeys := make(map[string]*MemberWithKey)
		for _, member := range forwardOtherMembers {
			// Find the genkey of this member
			var encryptedKey string
			var encryptPubkey string
			if genkey, ok := forwardOtherMemberGenkeyMap[member.MemberPubkey]; ok {
				encryptedKey = genkey.EncryptedKey
				encryptPubkey = genkey.EncryptPubkey
			}

			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   encryptedKey,
				OperatorPubkey: encryptPubkey,
			}
		}

		var burnAfterReadDTO *dto.BurnAfterReadDTO
		if len(forwardMetadata.BurnAfterRead) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(forwardMetadata.BurnAfterRead, &bar); err == nil {
				burnAfterReadDTO = &dto.BurnAfterReadDTO{Type: bar.Type, TTL: bar.TTL}
			}
		}

		// Build the message data (using the incremental member list)
		messageData := dto.GroupMessageData{
			VersionNumber: dto.VersionNumber{
				MemberVer:   forwardCreateDTO.MemberVer,
				GenkeyVer:   forwardCreateDTO.GenkeyVer,
				MetadataVer: forwardCreateDTO.MetadataVer,
			},
			GroupID:   groupID,
			Owner:     forwardCreateDTO.FounderPubkey,
			AdminList: forwardCreateDTO.AdminList,
			Genkey:    nil, // set separately for each member when pushing
			Metadata: dto.GroupMetadata{
				EncryptedMetadata: [][]string{
					{constants.MetadataFieldName, forwardMetadata.NameEnc},
					{constants.MetadataFieldPicture, forwardMetadata.PictureEnc},
					{constants.MetadataFieldNotice, forwardMetadata.NoticeEnc},
				},
				RequireReview:         forwardMetadata.RequireReview,
				Disbanded:             forwardMetadata.Disbanded,
				Version:               forwardMetadata.MinAppVersion,
				MetadataEncryptPubkey: forwardMetadata.EncryptPubkeyForMetadata,
				CreatedAt:             forwardMetadata.InsertedAt / 1000,
				BurnAfterRead:         burnAfterReadDTO,
			},
		}

		// Build the message
		message := dto.Message[dto.GroupMessageData]{
			Action: constants.ActionMemberInviteNoReview,
			Data:   messageData,
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)
	}

	response = res.PostMemberInviteNoReviewResponseData{
		GroupID:       groupID,
		VersionNumber: versionNumber,
		MemberList:    memberList,
	}

	logger.Debugf("%s InviteMemberNoReview - members invited, GroupID: %s, MemberVer: %d", constants.LogPrefixService, groupID, versionNumber.MemberVer)
	return response, nil
}

// isOwnerOrAdmin reports whether pubkey is the group owner or a current admin (by groups.owner_pubkey / groups.admin_list)
func isOwnerOrAdmin(group *modelGorm.Group, pubkey string) bool {
	if group == nil || pubkey == "" {
		return false
	}
	if group.OwnerPubkey == pubkey {
		return true
	}
	var adminList []string
	if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
		return false
	}
	for _, a := range adminList {
		if a == pubkey {
			return true
		}
	}
	return false
}

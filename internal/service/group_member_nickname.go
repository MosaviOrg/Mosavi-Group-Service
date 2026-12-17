package service

import (
	"gorm.io/datatypes"
	"gorm.io/gorm"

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

// UpdateNickname changes own nickname
// Description: change a member's nickname in the group
// Permission requirement: the operator must be an active member of the group
// Main flow:
//  1. Verify that the group exists and is not disbanded
//  2. Verify that the operator is an active member
//  3. Verify that the version numbers are valid
//  4. Verify that the nickname is not empty
//  5. Update the member nickname
//  6. Send the updateAlias message
//  7. Return the updated versionName, nickname, memberList and groupId
func (s *GroupService) UpdateNickname(
	apiCtx *apicontext.ApiContext,
	groupID string,
	params req.PostUpdateNicknameParams,
) (res.PostUpdateNicknameResponseData, error) {
	var response res.PostUpdateNicknameResponseData
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s UpdateNickname - start, GroupID: %s", constants.LogPrefixService, groupID)

	// Get the operator public key
	operatorPubkey := apiCtx.GetPubkey()
	logger.Debugf("%s UpdateNickname - operator: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))

	// 1. Verify that the group exists
	group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s UpdateNickname - failed to query group: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WrapDatabase(err)
	}
	if group == nil {
		logger.Debugf("%s UpdateNickname - group does not exist: %s", constants.LogPrefixService, groupID)
		return response, xerror.GroupNotFound
	}

	// 2. Verify that the group is not disbanded
	if group.Disbanded {
		logger.Debugf("%s UpdateNickname - group is disbanded: %s", constants.LogPrefixService, groupID)
		return response, xerror.GroupAlreadyDisbanded
	}

	// 3. Verify that the operator is an active member
	member, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, operatorPubkey)
	if err != nil {
		logger.Debugf("%s UpdateNickname - failed to query member: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WrapDatabase(err)
	}
	if member == nil {
		logger.Debugf("%s UpdateNickname - operator is not an active member: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
		return response, xerror.MemberNotFound
	}

	// 4. Check the alias length
	if len(params.Alias) > constants.GroupMemberAliasMaxLength {
		logger.Debugf("%s UpdateNickname - alias length exceeds the limit, Length: %d, Limit: %d",
			constants.LogPrefixService, len(params.Alias), constants.GroupMemberAliasMaxLength)
		return response, xerror.GroupMemberAliasTooLong
	}

	// 5. Calculate the new version numbers
	newMemberVer, newGenKeyVer, newMetadataVer := CalculateAllVersions(constants.ActionUpdateNickname, group)

	// 6. The active member list used to send messages
	var activeMembers []*modelGorm.GroupMember

	// 6. Update the member nickname and version numbers (using a transaction)
	err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 6.1 Update the member nickname
		if err := s.groupMemberRepo.UpdateNicknameWithTx(apiCtx, tx, groupID, operatorPubkey, params.Alias); err != nil {
			logger.Debugf("%s UpdateNickname - failed to update nickname: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 6.2 Update the version numbers of the groups table
		if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, newGenKeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s UpdateNickname - failed to update version numbers: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 6.3 Write change_log
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		changeInfos := GetChangedVersions(constants.ActionUpdateNickname, group)
		traceID := apiCtx.GetTraceId()

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionUpdateNickname}))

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
			logger.Debugf("%s UpdateNickname - failed to write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 6.4 Get the active member list (used to send messages)
		var membersErr error
		activeMembers, membersErr = s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if membersErr != nil {
			logger.Warnf("%s UpdateNickname - failed to get active members: %v", constants.LogPrefixService, log.SafeErr(membersErr))
		}

		return nil
	})
	if err != nil {
		logger.Debugf("%s UpdateNickname - transaction failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WrapDatabase(err)
	}

	// 7. Build memberList
	memberList := []res.MemberAliasItem{
		{
			SortID: member.InsertedAt,
			Pubkey: operatorPubkey,
			Alias:  params.Alias,
		},
	}

	// 8. Build the response
	response = res.PostUpdateNicknameResponseData{
		GroupID: groupID,
		VersionNumber: res.VersionNumber{
			MemberVer:   newMemberVer,
			GenkeyVer:   newGenKeyVer,
			MetadataVer: newMetadataVer,
		},
		Alias:      params.Alias,
		MemberList: memberList,
	}

	// 9. Send Switchboard pushes (including the operator themselves)
	// Build the targetPubkeys map (UpdateNickname needs no genkey)
	targetPubkeys := make(map[string]*MemberWithKey)
	for _, activeMember := range activeMembers {
		if activeMember.MemberPubkey == operatorPubkey {
			continue // exclude the operator themselves
		}
		targetPubkeys[activeMember.MemberPubkey] = &MemberWithKey{
			Member:         activeMember,
			EncryptedKey:   "", // UpdateNickname needs no genkey
			OperatorPubkey: operatorPubkey,
		}
	}

	// Build the message
	message := dto.Message[dto.UpdateAliasOperationData]{
		Action: constants.ActionUpdateNickname,
		Data: dto.UpdateAliasOperationData{
			GroupID: groupID,
			VersionNumber: dto.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenKeyVer,
				MetadataVer: newMetadataVer,
			},
			MemberList: []dto.MemberAliasItem{
				{
					SortID: member.InsertedAt,
					Pubkey: operatorPubkey,
					Alias:  params.Alias,
				},
			},
		},
	}

	// Send the pushes concurrently
	s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)

	logger.Debugf("%s UpdateNickname - nickname updated, GroupID: %s, MemberVer: %d->%d",
		constants.LogPrefixService, groupID, group.MemberVer, newMemberVer)
	return response, nil
}

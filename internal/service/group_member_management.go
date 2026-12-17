package service

import (
	"encoding/json"
	"errors"
	"fmt"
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

// extractMetadataFields extracts the field values from the EncryptedMetadata two-dimensional array
// Parameter: encryptedMetadata, a two-dimensional array in the [[key, value], ...] format
// Returns: nameEnc, pictureEnc, noticeEnc
func extractMetadataFields(encryptedMetadata [][]string) (string, string, string) {
	var nameEnc, pictureEnc, noticeEnc string

	for _, pair := range encryptedMetadata {
		if len(pair) != 2 {
			continue
		}
		key, value := pair[0], pair[1]
		switch key {
		case constants.MetadataFieldName:
			nameEnc = value
		case constants.MetadataFieldPicture:
			pictureEnc = value
		case constants.MetadataFieldNotice:
			noticeEnc = value
		}
	}

	return nameEnc, pictureEnc, noticeEnc
}

// inheritBurnAfterRead handles the inheritance and override logic of the BurnAfterRead field
// Parameters:
//   - latestMetadata: the latest metadata history (may be nil)
//   - paramsBurnAfterRead: the BurnAfterRead passed in the parameters (may be nil)
//
// Returns:
//   - burnAfterReadJSON: the inherited or overridden value
//   - error: serialization error
func inheritBurnAfterRead(latestMetadata *modelGorm.GroupMetadataHistory, paramsBurnAfterRead *req.BurnAfterRead) (datatypes.JSON, error) {
	var burnAfterReadJSON datatypes.JSON

	// 1. Inherit the previous value first
	if latestMetadata != nil && latestMetadata.BurnAfterRead != nil && len(latestMetadata.BurnAfterRead) > 0 {
		burnAfterReadJSON = latestMetadata.BurnAfterRead
	}

	// 2. If the parameters pass a new value, override it
	if paramsBurnAfterRead != nil {
		jsonBytes, err := json.Marshal(paramsBurnAfterRead)
		if err != nil {
			return nil, err
		}
		burnAfterReadJSON = datatypes.JSON(jsonBytes)
	}

	return burnAfterReadJSON, nil
}

// ==================== Member management ====================

// AddMember adds members
//
// Description:
//
//	Adds new members to the group, updates the related tables and sends notifications
//
// Permission requirements:
//   - the operator must be the group owner or an admin
//
// Main flow:
//  1. Verify the operator permissions (group owner or admin)
//  2. Verify the version numbers (consistency check of versionNumber against the database)
//  3. In the transaction:
//     a) diff check and automatic repair (checkAndFixMemberDiff)
//     b) insert the new members into the group_members table (join_ver = groups.member_ver)
//     c) batch update / insert the group_gen_keys table (encrypted keys of all members)
//     d) insert into the group_metadata_history table
//     e) update the group_client_gen_keys table
//     f) update member_ver, genkey_ver and metadata_ver of the groups table
//     g) record the change log (group_change_log table)
//     h) send Nostr events asynchronously
//     i) send Switchboard notifications concurrently (a customized message is built for each member)
//  4. Build the response data
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - groupID: group ID
//   - params: add members request parameters, containing:
//   - VersionNumber: version number information (used for optimistic locking)
//   - MemberList: the list of member public keys to add
//   - GenPubkey: generated public key
//   - MemberGenkeyList: the encrypted key list of all members
//   - Metadata: metadata information (including the encrypted name, picture, notice)
//   - EventList: Nostr event list
//
// Returns:
//   - res.PostMemberOperationResponseData: response data, containing:
//   - VersionNumber: the updated version numbers (memberVer, genkeyVer, metadataVer)
//   - GroupID: group ID
//   - Seed: seed
//   - Owner: group owner public key
//   - Metadata: metadata information
//   - MemberList: the list of successfully added members (with ID and public key)
//   - AdminList: admin list
//   - Genkey: encrypted key information
//   - error: error information
func (s *GroupService) AddMember(apiCtx *apicontext.ApiContext, groupID string, params req.PostMemberOperationParams) (res.PostMemberOperationResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s AddMember - start adding members, GroupID: %s, MemberGenkeyCount: %d", constants.LogPrefixService, groupID, len(params.MemberGenkeyList))

	var response res.PostMemberOperationResponseData

	// Get the operator public key
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s AddMember - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	// Check whether the number of members meets the requirements (quick validation of params)
	memberCount := len(params.MemberGenkeyList)
	if memberCount > constants.GroupMemberLimit {
		logger.Debugf("%s AddMember - group member count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, memberCount, constants.GroupMemberLimit)
		return response, xerror.GroupMemberLimitExceeded
	}

	// Validate the limit on the number added in batch
	addCount := 0
	for _, m := range params.MemberGenkeyList {
		if m.Action == constants.MemberActionAdd {
			addCount++
		}
	}
	if addCount > constants.GroupBatchAddMemberLimit {
		logger.Debugf("%s AddMember - batch add members count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, addCount, constants.GroupBatchAddMemberLimit)
		return response, xerror.BatchSizeLimitExceeded
	}

	// 2. Version numbers are validated and computed inside the transaction
	var newMemberVer, newGenkeyVer, newMetadataVer int64
	currentTime := time.Now().UnixMilli()

	// Used to record the number of newly inserted members and the member list
	var insertedCount int
	var insertedMembers []*modelGorm.GroupMember // member records actually inserted successfully
	var memberEncryptPubkey *string              // keeps the MemberEncryptPubkey in changeLogs

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey
	var message dto.Message[res.PostMemberOperationResponseData]

	// 3. Run all database operations in the transaction
	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 3.1 Lock the group and query it
		lockedGroup, err := s.groupRepo.GetByGroupIDWithLock(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddMember - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		group := lockedGroup

		// 3.2 Version number validation
		mismatchVersions := ValidateVersionNumbers(
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   params.VersionNumber.MemberVer,
				GenkeyVer:   params.VersionNumber.GenkeyVer,
				MetadataVer: params.VersionNumber.MetadataVer,
			},
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   lockedGroup.MemberVer,
				GenkeyVer:   lockedGroup.GenkeyVer,
				MetadataVer: lockedGroup.MetadataVer,
			},
		)
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s AddMember - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		// Check whether the operator is the group owner
		isOwner := group.OwnerPubkey == operatorPubkey
		// Check whether the user is an admin
		isAdmin := false
		if !isOwner {
			groupRole, err := s.groupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey(apiCtx, groupID, operatorPubkey)
			if err != nil {
				logger.Debugf("%s AddMember - failed to query role: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			isAdmin = groupRole != nil && groupRole.RoleID == constants.RoleAdmin
		}

		if !isOwner && !isAdmin {
			logger.Debugf("%s AddMember - operator is neither the group owner nor an admin, OperatorPubkey: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
			return xerror.PermissionDenied
		}

		// 3.3 Calculate the new version numbers
		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionAddMember, lockedGroup)

		memberGenkeyList := params.MemberGenkeyList
		newMembersDto := make([]dto.Member, 0)
		targetPubkeys = make(map[string]*MemberWithKey)

		// Query the active member map (used to check whether members already exist)
		activeMembers, err := s.groupMemberRepo.GetActiveMembersMap(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddMember - failed to query active members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.2 First loop: diff check + build targetPubkeys (only members that have an encryptedKey)
		for _, member := range memberGenkeyList {
			if member.Action == constants.MemberActionAdd {
				// Check whether the member is already in the group (active state)
				if activeMembers[member.Pubkey] {
					logger.Debugf("%s AddMember - member is already in the group, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(member.Pubkey))
					return xerror.GroupMemberCountMismatch
				}

				newMembersDto = append(
					newMembersDto,
					dto.Member{
						Pubkey:       member.Pubkey,
						Action:       member.Action,
						EncryptedKey: member.EncryptedKey,
					},
				)
			}

			// Also build targetPubkeys (phase 1: only set EncryptedKey and OperatorPubkey)
			if member.EncryptedKey != "" {
				targetPubkeys[member.Pubkey] = &MemberWithKey{
					Member:         nil, // filled in later
					EncryptedKey:   member.EncryptedKey,
					OperatorPubkey: operatorPubkey,
				}
			}
		}

		newMembers := make([]*modelGorm.GroupMember, 0, len(newMembersDto))
		if len(newMembersDto) > 0 {
			// Collect the pubkeys of all new members
			pubkeys := make([]string, 0, len(newMembersDto))
			for _, newMemberDto := range newMembersDto {
				pubkeys = append(pubkeys, newMemberDto.Pubkey)
			}

			// Query the group counts of all new members in batch (one database query, avoiding O(N) nested queries)
			groupCounts, err := s.groupMemberRepo.BatchCountGroupsByMembersWithTx(apiCtx, tx, pubkeys)
			if err != nil {
				logger.Debugf("%s AddMember - failed to batch query the users' group counts: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			// Validate UserMaxGroupCount for each new member
			for _, newMemberDto := range newMembersDto {
				userGroupCount := groupCounts[newMemberDto.Pubkey]
				if userGroupCount >= int64(constants.UserMaxGroupCount) {
					logger.Debugf("%s AddMember - the number of groups the user has joined has reached the limit, Pubkey: %s, Count: %d, Limit: %d",
						constants.LogPrefixService, logmask.Pubkey(newMemberDto.Pubkey), userGroupCount, constants.UserMaxGroupCount)
					return xerror.UserGroupLimitExceeded
				}
			}

			// Build the new member objects (join_ver uses the value of groups.member_ver)
			for _, newMemberDto := range newMembersDto {
				member := &modelGorm.GroupMember{
					GroupID:      groupID,
					MemberPubkey: newMemberDto.Pubkey,
					JoinVer:      newMemberVer, // use the value of groups.member_ver
					LeftVer:      nil,
					JoinedAt:     currentTime,
					LeftAt:       nil,
					Alias:        nil,
					// InsertedAt and UpdatedAt are set automatically by the GORM Callback
				}
				newMembers = append(newMembers, member)
			}
			logger.Debugf("%s AddMember - built %d new members, join_ver: %d",
				constants.LogPrefixService, len(newMembers), newMemberVer)
		}

		// 3.4 Batch insert the new members (if any)
		if len(newMembers) > 0 {
			logger.Debugf("%s AddMember - inserting %d new members", constants.LogPrefixService, len(newMembers))
			if err := s.batchInsertMembers(apiCtx, tx, newMembers); err != nil {
				logger.Debugf("%s AddMember - failed to batch insert new members: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			insertedCount = len(newMembers)
			// Save the inserted member records (including ID)
			insertedMembers = newMembers

			// After the new members have joined successfully, clean up their historical join request records
			addedPubkeys := make([]string, 0, len(insertedMembers))
			for _, member := range insertedMembers {
				addedPubkeys = append(addedPubkeys, member.MemberPubkey)
			}
			if err := s.groupJoinRepo.DeleteByGroupIDAndPubkeysWithTx(apiCtx, tx, groupID, addedPubkeys); err != nil {
				logger.Debugf("%s AddMember - failed to delete join requests: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		} else {
			logger.Debugf("%s AddMember - no new members to insert (all members already exist)", constants.LogPrefixService)
		}

		// 3.4.1 Query all active members (for pushes)
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddMember - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.4.2 Fill in the Member field of targetPubkeys (phase 2: only fill in members that already exist)
		for _, member := range groupMembers {
			if memberWithKey, exists := targetPubkeys[member.MemberPubkey]; exists {
				memberWithKey.Member = member
			}
		}

		// 3.5 Update the version numbers of the groups table
		if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, newGenkeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s AddMember - failed to update the version numbers of the groups table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s AddMember - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.6 Batch process the group_gen_keys records (update the keys of all members in full)
		traceID := apiCtx.GetTraceId()
		genKeys := make([]*modelGorm.GroupGenKey, 0, len(params.MemberGenkeyList))
		for _, memberGenkey := range params.MemberGenkeyList {
			genKey := &modelGorm.GroupGenKey{
				TraceID:      traceID,
				GroupID:      groupID,
				Ver:          newGenkeyVer,
				MemberPubkey: memberGenkey.Pubkey,
				EncryptedKey: memberGenkey.EncryptedKey,
				// InsertedAt is set automatically by the GORM Callback
			}
			genKeys = append(genKeys, genKey)
		}

		// Batch insert all genkeys
		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s AddMember - failed to batch create genkeys: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s AddMember - batch created %d genkeys", constants.LogPrefixService, len(genKeys))

		// 3.6 Create the group_metadata_history record
		// First query the latest metadata history (inside the transaction to ensure consistency)
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddMember - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.WithCause(xerror.DatabaseError, fmt.Errorf("AddMember - failed to get the latest metadata: %w", err))
		}

		// Extract the field values from the EncryptedMetadata two-dimensional array
		nameEnc, pictureEnc, noticeEnc := extractMetadataFields(params.Metadata.EncryptedMetadata)

		// Handle the BurnAfterRead inheritance and override logic
		burnAfterReadJSON, err := inheritBurnAfterRead(latestMetadata, params.Metadata.BurnAfterRead)
		if err != nil {
			logger.Debugf("%s AddMember - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.RequestParamsError
		}

		// Use the existing values in the groups table (RequireReview, Disbanded, etc.)
		metadataHistory := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  nameEnc,
			PictureEnc:               pictureEnc,
			NoticeEnc:                noticeEnc,
			RequireReview:            group.RequireReview, // use the existing value instead of the default
			Disbanded:                group.Disbanded,     // use the existing value instead of the default
			MinAppVersion:            group.MinAppVersion, // use the existing value
			EncryptPubkeyForMetadata: params.Metadata.MetadataEncryptPubkey,
			BurnAfterRead:            burnAfterReadJSON, // inherited or overridden
			// InsertedAt is set automatically by the GORM Callback
		}

		_, err = s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory)
		if err != nil {
			logger.Debugf("%s AddMember - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.7 Update the group_client_gen_keys record (only when genPubkey changes)
		if s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) { // not saved when the switch is on
			// Only store the latest ClientGenKey
			clientGenKey := &modelGorm.GroupClientGenKey{
				GroupID:       groupID,
				Ver:           newGenkeyVer,
				EncryptPubkey: operatorPubkey,
				EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
				TraceID:       &traceID,
			}
			if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
				logger.Debugf("%s AddMember - failed to save client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.8 Validate gen_pubkey uniqueness
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, group.GenkeyVer+1); err != nil {
			return err
		}

		// 3.9 Batch write the group_change_log table (split into several records by version change)
		changeInfos := GetChangedVersions(constants.ActionAddMember, group)

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionAddMember}))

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
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s AddMember - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Save memberEncryptPubkey for use outside the transaction
		if len(changeLogs) > 0 {
			memberEncryptPubkey = changeLogs[0].MemberEncryptPubkey
		}

		// 3.9 Send Nostr events synchronously (inside the transaction)
		if err = s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s AddMember - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.10 Build the response data (inside the transaction, used later for pushes and the HTTP response)
		// Deserialize AdminList
		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
			logger.Errorf("%s AddMember - failed to deserialize AdminList: %v", constants.LogPrefixService, log.SafeErr(err))
			adminList = []string{}
		}

		// Build the member list response (with ID and pubkey)
		successMemberList := make([]dto.MemberItem, len(insertedMembers))
		for i, member := range insertedMembers {
			successMemberList[i] = dto.MemberItem{
				SortID: member.InsertedAt,
				Pubkey: member.MemberPubkey,
			}
		}

		// Save operatorGenkey for the HTTP response
		var operatorGenkeyResponse *res.GenkeyResponse
		for _, memberGenkey := range params.MemberGenkeyList {
			if memberGenkey.Pubkey == operatorPubkey {
				operatorGenkeyResponse = &res.GenkeyResponse{
					EncryptedKey:  memberGenkey.EncryptedKey,
					EncryptPubkey: *memberEncryptPubkey,
				}
				break
			}
		}

		// Build the response data (for the HTTP response and pushes)
		// Build the metadata response
		metadataResp := res.GroupMetadataResponse{
			EncryptedMetadata:     params.Metadata.EncryptedMetadata,
			RequireReview:         group.RequireReview,
			Disbanded:             group.Disbanded,
			Version:               group.MinAppVersion,
			MetadataEncryptPubkey: params.Metadata.MetadataEncryptPubkey,
			CreatedAt:             group.UpdatedAt / 1000,
		}

		// Deserialize the BurnAfterRead field
		if metadataHistory.BurnAfterRead != nil {
			var burnAfterRead res.BurnAfterReadResponse
			if err := json.Unmarshal(metadataHistory.BurnAfterRead, &burnAfterRead); err == nil {
				metadataResp.BurnAfterRead = &burnAfterRead
			}
		}

		responseData := res.PostMemberOperationResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID:    groupID,
			Owner:      group.OwnerPubkey,
			Metadata:   metadataResp,
			AdminList:  adminList,
			MemberList: successMemberList,
			Genkey:     operatorGenkeyResponse, // return operatorGenkeyResponse directly, for use by the HTTP response and pushes
		}

		// 3.11 Build the push messages (inside the transaction)
		message = dto.Message[res.PostMemberOperationResponseData]{
			Action: constants.ActionAddMember,
			Data:   responseData,
		}

		// Save responseData for use outside the transaction
		response = responseData
		response.Genkey = operatorGenkeyResponse

		return nil
	})
	if err != nil {
		logger.Debugf("%s AddMember - failed to add members: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	// After the transaction succeeds, send pushes asynchronously (without waiting for the result)
	if len(targetPubkeys) > 0 {
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message)
	}

	logger.Debugf("%s AddMember - members added, GroupID: %s, new members: %d",
		constants.LogPrefixService, groupID, insertedCount)
	return response, nil
}

// RemoveMember removes members
//
// Description:
//
//	Marks members as left (records are not deleted, history is kept), updates the related tables and sends notifications
//
// Permission requirements:
//   - the operator must be the group owner or an admin
//
// Main flow:
//  1. Verify the operator permissions (group owner or admin)
//  2. Verify the version numbers (consistency check of versionNumber against the database)
//  3. In the transaction:
//     a) diff check and filtering (checkAndFixMemberDiffForRemove)
//     b) batch update the leave status of the group_members table (left_ver = groups.member_ver, left_at = current time)
//     c) batch update / insert the group_gen_keys table (encrypted keys of the remaining members)
//     d) insert into the group_metadata_history table
//     e) update the group_client_gen_keys table
//     f) update member_ver, genkey_ver and metadata_ver of the groups table
//     g) record the change log (group_change_log table)
//     h) send Nostr events asynchronously
//     i) send Switchboard notifications concurrently (a customized message is built for each member)
//  4. Build the response data (including the IDs and public keys of the removed members)
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - groupID: group ID
//   - params: remove members request parameters, containing:
//   - VersionNumber: version number information (used for optimistic locking)
//   - MemberList: the list of member public keys to remove
//   - GenPubkey: generated public key
//   - MemberGenkeyList: the encrypted key list of the remaining members (excluding the removed members)
//   - Metadata: metadata information (including the encrypted name, picture, notice)
//   - EventList: Nostr event list
//
// Returns:
//   - res.PostMemberOperationResponseData: response data, containing:
//   - VersionNumber: the updated version numbers (memberVer, genkeyVer, metadataVer, adminVer)
//   - GroupID: group ID
//   - Seed: seed
//   - Owner: group owner public key
//   - Metadata: metadata information
//   - MemberList: the list of removed members (with ID and public key)
//   - AdminList: admin list
//   - Genkey: encrypted key information
//   - error: error information
func (s *GroupService) RemoveMember(apiCtx *apicontext.ApiContext, groupID string, params req.PostMemberOperationParams) (res.PostMemberOperationResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s RemoveMember - start removing members, GroupID: %s, MemberGenkeyCount: %d", constants.LogPrefixService, groupID, len(params.MemberGenkeyList))

	var response res.PostMemberOperationResponseData

	// Get the operator public key
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s RemoveMember - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	// 1. Query the group information and verify that the operator is the group owner or an admin
	// Check that the number of members meets the requirements
	memberCount := len(params.MemberGenkeyList)
	if memberCount < constants.GroupMinMemberCount {
		logger.Debugf("%s RemoveMember - insufficient group member count, Count: %d, MinRequired: %d",
			constants.LogPrefixService, memberCount, constants.GroupMinMemberCount)
		return response, xerror.GroupMemberTooFew
	}

	// Validate the limit on the number removed in batch
	removeCount := 0
	for _, m := range params.MemberGenkeyList {
		if m.Action == constants.MemberActionRemove {
			removeCount++
		}
	}
	if removeCount > constants.GroupBatchRemoveMemberLimit {
		logger.Debugf("%s RemoveMember - batch remove members count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, removeCount, constants.GroupBatchRemoveMemberLimit)
		return response, xerror.BatchSizeLimitExceeded
	}

	// 2. Version numbers are validated and computed inside the transaction
	var newMemberVer, newGenkeyVer, newMetadataVer int64
	currentTime := time.Now().UnixMilli()

	// Used to record the list of removed members (with ID)
	var removedMembers []*modelGorm.GroupMember
	var memberEncryptPubkey *string // keeps the MemberEncryptPubkey in changeLogs

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey  // existing members (pushed the full data)
	var removedPubkeys map[string]*MemberWithKey // removed members (pushed concise data)
	var message dto.Message[res.PostMemberOperationResponseData]
	var removedMessage dto.Message[res.RemovedMemberNotification] // concise push message for the removed members

	// 3. Run all database operations in the transaction
	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 3.1 Lock the group and query it
		lockedGroup, err := s.groupRepo.GetByGroupIDWithLock(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveMember - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.2 Version number validation
		mismatchVersions := ValidateVersionNumbers(
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   params.VersionNumber.MemberVer,
				GenkeyVer:   params.VersionNumber.GenkeyVer,
				MetadataVer: params.VersionNumber.MetadataVer,
			},
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   lockedGroup.MemberVer,
				GenkeyVer:   lockedGroup.GenkeyVer,
				MetadataVer: lockedGroup.MetadataVer,
			},
		)
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s RemoveMember - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		group := lockedGroup

		// Check whether the operator is the group owner
		isOwner := group.OwnerPubkey == operatorPubkey
		// Check whether the user is an admin
		isAdmin := false
		if !isOwner {
			groupRole, err := s.groupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey(apiCtx, groupID, operatorPubkey)
			if err != nil {
				logger.Debugf("%s RemoveMember - failed to query role: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			isAdmin = groupRole != nil && groupRole.RoleID == constants.RoleAdmin
		}

		if !isOwner && !isAdmin {
			logger.Debugf("%s RemoveMember - operator is neither the group owner nor an admin, OperatorPubkey: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
			return xerror.PermissionDenied
		}

		// 3.3 Calculate the new version numbers
		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionRemoveMember, lockedGroup)

		// 3.4 Parse the admin list (for permission validation)
		var adminList []string
		if err := json.Unmarshal(lockedGroup.AdminList, &adminList); err != nil {
			logger.Debugf("%s RemoveMember - failed to deserialize the admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		adminMap := make(map[string]bool)
		for _, admin := range adminList {
			adminMap[admin] = true
		}

		// Determine whether the operator is the group owner or an admin
		isOwnerOperator := lockedGroup.OwnerPubkey == operatorPubkey
		isAdminOperator := adminMap[operatorPubkey]

		memberGenkeyList := params.MemberGenkeyList
		removeMemberPubkeys := make([]string, 0)
		targetPubkeys = make(map[string]*MemberWithKey)
		removedPubkeys = make(map[string]*MemberWithKey)

		// Query the active member map (used to check whether members exist)
		activeMembers, err := s.groupMemberRepo.GetActiveMembersMap(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveMember - failed to query active members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.5 First loop: diff check + permission validation + build targetPubkeys and removedPubkeys
		for _, member := range memberGenkeyList {
			if member.Action == constants.MemberActionRemove {
				// Check whether the member is in the group (active state)
				if _, exists := activeMembers[member.Pubkey]; !exists {
					logger.Debugf("%s RemoveMember - member is not in the group, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(member.Pubkey))
					return xerror.GroupMemberCountMismatch
				}

				// Permission validation: nobody can remove the group owner
				if member.Pubkey == lockedGroup.OwnerPubkey {
					logger.Debugf("%s RemoveMember - the group owner cannot be removed, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(member.Pubkey))
					return xerror.Newf(xerror.PermissionDenied.Code, "cannot remove group owner")
				}

				// Permission validation: if the operator is an admin (not the group owner), they cannot remove other admins
				if isAdminOperator && !isOwnerOperator && adminMap[member.Pubkey] {
					logger.Debugf("%s RemoveMember - an admin cannot remove other admins, OperatorPubkey: %s, TargetPubkey: %s",
						constants.LogPrefixService, logmask.Pubkey(operatorPubkey), logmask.Pubkey(member.Pubkey))
					return xerror.Newf(xerror.PermissionDenied.Code, "admin cannot remove other admins, only owner can do that")
				}

				removeMemberPubkeys = append(removeMemberPubkeys, member.Pubkey)

				// Build removedPubkeys (removed members)
				removedPubkeys[member.Pubkey] = &MemberWithKey{
					Member:         nil,
					EncryptedKey:   member.EncryptedKey,
					OperatorPubkey: operatorPubkey,
				}
			} else {
				// Build targetPubkeys (existing members, not the removed ones)
				targetPubkeys[member.Pubkey] = &MemberWithKey{
					Member:         nil,
					EncryptedKey:   member.EncryptedKey,
					OperatorPubkey: operatorPubkey,
				}
			}
		}

		// 3.6 Batch update the leave status of members (records are not deleted, in line with the history design)
		// left_ver uses the value of groups.member_ver
		// Get the updated member records (for the response)

		// Build leftInfo (a snapshot of the group metadata before the removal)
		leftInfo := datatypes.JSON(mustMarshal(dto.MemberLeftInfo{
			GroupID:     groupID,
			MetadataVer: group.MetadataVer, // use the version number before the removal
			GenkeyVer:   group.GenkeyVer,   // use the version number before the removal
			MemberVer:   group.MemberVer,   // use the version number before the removal
		}))

		if len(removeMemberPubkeys) > 0 {
			updatedMembers, err := s.groupMemberRepo.UpdateLeftStatusBatch(
				apiCtx,
				tx,
				groupID,
				removeMemberPubkeys,
				newMemberVer,
				currentTime,
				leftInfo,
			)
			if err != nil {
				logger.Debugf("%s RemoveMember - failed to batch update leave status: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			removedMembers = updatedMembers
			logger.Debugf("%s RemoveMember - marked %d members as left, left_ver: %d", constants.LogPrefixService, len(removedMembers), newMemberVer)
		}

		// 3.6.1 Handle the removed admins (if any)
		// If the removed members include admins, the group_roles records must be deleted and the admin_list of the groups table updated
		removedAdminPubkeys := make([]string, 0)
		for _, pubkey := range removeMemberPubkeys {
			if adminMap[pubkey] {
				removedAdminPubkeys = append(removedAdminPubkeys, pubkey)
			}
		}

		if len(removedAdminPubkeys) > 0 {
			// Delete the admin records of the group_roles table
			if err := s.groupRoleRepo.DeleteByMemberPubkeysWithTx(apiCtx, tx, groupID, removedAdminPubkeys); err != nil {
				logger.Debugf("%s RemoveMember - failed to delete admin role: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			logger.Debugf("%s RemoveMember - deleted %d admin roles", constants.LogPrefixService, len(removedAdminPubkeys))

			// Update the admin_list of the groups table (remove the deleted admins)
			newAdminList := make([]string, 0)
			for _, admin := range adminList {
				isRemoved := false
				for _, removedAdmin := range removedAdminPubkeys {
					if admin == removedAdmin {
						isRemoved = true
						break
					}
				}
				if !isRemoved {
					newAdminList = append(newAdminList, admin)
				}
			}

			adminListJSON, err := json.Marshal(newAdminList)
			if err != nil {
				logger.Debugf("%s RemoveMember - failed to serialize admin list: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			// Update the admin_list of the groups table
			group.AdminList = adminListJSON
			if err := s.groupRepo.UpdateAdminListWithTx(apiCtx, tx, group); err != nil {
				logger.Debugf("%s RemoveMember - failed to update admin list: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			// Update the adminList variable (for the later response)
			adminList = newAdminList
			logger.Debugf("%s RemoveMember - admin list updated, remaining admins: %d", constants.LogPrefixService, len(newAdminList))
		}

		// 3.7 Update the version numbers of the groups table
		if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, newGenkeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s RemoveMember - failed to update the version numbers of the groups table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s RemoveMember - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.7.1 Query all active members (for pushes)
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveMember - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.7.2 Fill in the Member field of targetPubkeys (only for existing members)
		for _, member := range groupMembers {
			if memberWithKey, exists := targetPubkeys[member.MemberPubkey]; exists {
				memberWithKey.Member = member
			}
		}

		logger.Debugf("%s RemoveMember - push target statistics | existing members: %d | removed members: %d",
			constants.LogPrefixService, len(targetPubkeys), len(removedPubkeys))

		// 3.5 Batch process the group_gen_keys records (keys of the remaining members)
		traceID := apiCtx.GetTraceId()
		genKeys := make([]*modelGorm.GroupGenKey, 0, len(memberGenkeyList))
		for _, memberGenkey := range memberGenkeyList {
			if memberGenkey.EncryptedKey == "" {
				continue
			}
			genKey := &modelGorm.GroupGenKey{
				TraceID:      traceID,
				GroupID:      groupID,
				Ver:          newGenkeyVer,
				MemberPubkey: memberGenkey.Pubkey,
				EncryptedKey: memberGenkey.EncryptedKey,
				// InsertedAt is set automatically by the GORM Callback
			}
			genKeys = append(genKeys, genKey)
		}

		// Batch insert the new version of genkeys of all remaining members
		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s RemoveMember - failed to batch create genkeys: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s RemoveMember - batch created genkeys of %d remaining members", constants.LogPrefixService, len(genKeys))

		// 3.4 Create the group_metadata_history record
		// First query the latest metadata history (inside the transaction to ensure consistency)
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveMember - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.WithCause(xerror.DatabaseError, fmt.Errorf("RemoveMember - failed to get the latest metadata: %w", err))
		}

		// Extract the field values from the EncryptedMetadata two-dimensional array
		nameEnc, pictureEnc, noticeEnc := extractMetadataFields(params.Metadata.EncryptedMetadata)

		// Handle the BurnAfterRead inheritance and override logic
		burnAfterReadJSON, err := inheritBurnAfterRead(latestMetadata, params.Metadata.BurnAfterRead)
		if err != nil {
			logger.Debugf("%s RemoveMember - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.RequestParamsError
		}

		// Use the existing values in the groups table (RequireReview, Disbanded, etc.)
		metadataHistory := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  nameEnc,
			PictureEnc:               pictureEnc,
			NoticeEnc:                noticeEnc,
			RequireReview:            group.RequireReview, // use the existing value instead of the default
			Disbanded:                group.Disbanded,     // use the existing value instead of the default
			MinAppVersion:            group.MinAppVersion, // use the existing value
			EncryptPubkeyForMetadata: params.Metadata.MetadataEncryptPubkey,
			BurnAfterRead:            burnAfterReadJSON, // inherited or overridden
			// InsertedAt is set automatically by the GORM Callback
		}

		if _, err = s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory); err != nil {
			logger.Debugf("%s RemoveMember - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.5 Update the group_client_gen_keys record (only when genPubkey changes)
		if s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) { // not saved when the switch is on
			clientGenKey := &modelGorm.GroupClientGenKey{
				GroupID:       groupID,
				Ver:           newGenkeyVer,
				EncryptPubkey: operatorPubkey,
				EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
				TraceID:       &traceID,
			}
			if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
				logger.Debugf("%s RemoveMember - failed to save client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.6 Validate gen_pubkey uniqueness
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, group.GenkeyVer+1); err != nil {
			return err
		}

		// 3.7 Batch write the group_change_log table (split into several records by version change)
		changeInfos := GetChangedVersions(constants.ActionRemoveMember, group)

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionRemoveMember}))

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
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s RemoveMember - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Save memberEncryptPubkey for use outside the transaction
		if len(changeLogs) > 0 {
			memberEncryptPubkey = changeLogs[0].MemberEncryptPubkey
		}

		// 3.7 Send Nostr events (inside the transaction, synchronously)
		if err = s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s RemoveMember - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.8 Build the response data (inside the transaction, for pushes and the HTTP response)
		// adminList was already parsed during permission validation, use it directly

		// Build the member list response (the removed members, with ID and pubkey)
		removedMemberList := make([]dto.MemberItem, len(removedMembers))
		for i, member := range removedMembers {
			if memberWithKey, exists := targetPubkeys[member.MemberPubkey]; exists {
				memberWithKey.Member = member
			}
			removedMemberList[i] = dto.MemberItem{
				SortID: member.InsertedAt,
				Pubkey: member.MemberPubkey,
			}
		}

		// Save operatorGenkey for the HTTP response
		var operatorGenkeyResponse *res.GenkeyResponse
		for _, memberGenkey := range params.MemberGenkeyList {
			if memberGenkey.Pubkey == operatorPubkey {
				operatorGenkeyResponse = &res.GenkeyResponse{
					EncryptedKey:  memberGenkey.EncryptedKey,
					EncryptPubkey: *memberEncryptPubkey,
				}
				break
			}
		}

		// Build the response data (for the HTTP response and pushes)
		// Build the metadata response
		metadataResp := res.GroupMetadataResponse{
			EncryptedMetadata:     params.Metadata.EncryptedMetadata,
			RequireReview:         group.RequireReview,
			Disbanded:             group.Disbanded,
			Version:               group.MinAppVersion,
			MetadataEncryptPubkey: params.Metadata.MetadataEncryptPubkey,
			CreatedAt:             group.UpdatedAt / 1000,
		}

		// Deserialize the BurnAfterRead field
		if metadataHistory.BurnAfterRead != nil {
			var burnAfterRead res.BurnAfterReadResponse
			if err := json.Unmarshal(metadataHistory.BurnAfterRead, &burnAfterRead); err == nil {
				metadataResp.BurnAfterRead = &burnAfterRead
			}
		}

		responseData := res.PostMemberOperationResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID:    groupID,
			Owner:      group.OwnerPubkey,
			Metadata:   metadataResp,
			AdminList:  adminList,
			MemberList: removedMemberList,
			Genkey:     operatorGenkeyResponse, // set to operatorGenkeyResponse in the HTTP response
		}

		// 3.9 Build the push messages (inside the transaction)
		// Push 1: existing members get the full data
		message = dto.Message[res.PostMemberOperationResponseData]{
			Action: constants.ActionRemoveMember,
			Data:   responseData,
		}

		// Push 2: removed members get concise data (only versionNumber and groupId)
		removedMessage = dto.Message[res.RemovedMemberNotification]{
			Action: constants.ActionRemoveMember,
			Data: res.RemovedMemberNotification{
				VersionNumber: res.VersionNumber{
					MemberVer:   params.VersionNumber.MemberVer,
					GenkeyVer:   params.VersionNumber.GenkeyVer,
					MetadataVer: params.VersionNumber.MetadataVer,
				},
				GroupID: groupID,
			},
		}

		// Save responseData for use outside the transaction
		response = responseData
		response.Genkey = operatorGenkeyResponse

		return nil
	})
	if err != nil {
		logger.Debugf("%s RemoveMember - failed to remove members: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	// After the transaction succeeds, check whether a removed member is the transferee of a pending transfer, and if so cancel the transfer
	if len(removedPubkeys) > 0 {
		removedPubkeyList := make([]string, 0, len(removedPubkeys))
		for pk := range removedPubkeys {
			removedPubkeyList = append(removedPubkeyList, pk)
		}
		s.expirePendingTransferForMember(apiCtx, groupID, removedPubkeyList)
	}

	// After the transaction succeeds, send pushes asynchronously (without waiting for the result)
	// Push 1: existing members get the full data
	if len(targetPubkeys) > 0 && s.switchboardHelper != nil {
		logger.Debugf("%s RemoveMember - push 1: existing members (full data) | TargetCount: %d",
			constants.LogPrefixService, len(targetPubkeys))
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message)
	}

	// Push 2: removed members get concise data
	if len(removedPubkeys) > 0 && s.switchboardHelper != nil {
		logger.Debugf("%s RemoveMember - push 2: removed members (concise data) | TargetCount: %d",
			constants.LogPrefixService, len(removedPubkeys))
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, removedPubkeys, removedMessage)
	}

	logger.Debugf("%s RemoveMember - members removed, GroupID: %s, removed members: %d",
		constants.LogPrefixService, groupID, len(removedMembers))
	return response, nil
}

// ==================== Genkey update ====================

// ==================== Helper functions ====================

// batchInsertMembers inserts members in batch (serially inside the transaction, chunked by a fixed batch size)
//
// Description:
//
//	Inserts member records in batch inside a transaction, automatically chunked by constants.BatchInsertSize and executed serially
//
// Notes:
//   - no concurrency inside the transaction, because the transaction shares one database connection
//   - concurrency would cause "conn busy" errors
//   - constants.BatchInsertSize (default 200) is used uniformly as the batch size
//
// Parameters:
//   - apiCtx: API context
//   - tx: database transaction
//   - members: the list of members to insert
//
// Returns:
//   - error: error information (uses xerror.DatabaseInsertError)
func (s *GroupService) batchInsertMembers(apiCtx *apicontext.ApiContext, tx *gorm.DB, members []*modelGorm.GroupMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	totalMembers := len(members)

	if totalMembers == 0 {
		return nil
	}

	// Always use chunked batch insert (chunked by BatchInsertSize)
	batchSize := constants.BatchInsertSize
	batchCount := (totalMembers + batchSize - 1) / batchSize
	logger.Debugf("%s batchInsertMembers - start batch insert, total: %d, batch size: %d, batches: %d",
		constants.LogPrefixService, totalMembers, batchSize, batchCount)

	// Insert the batches serially
	for i := 0; i < batchCount; i++ {
		start := i * batchSize
		end := start + batchSize
		if end > totalMembers {
			end = totalMembers
		}

		batch := members[start:end]

		logger.Debugf("%s batchInsertMembers - start inserting batch %d/%d, count: %d",
			constants.LogPrefixService, i+1, batchCount, len(batch))

		if err := s.groupMemberRepo.BatchCreateWithTx(apiCtx, tx, batch); err != nil {
			logger.Debugf("%s batchInsertMembers - batch %d/%d insert failed: %v",
				constants.LogPrefixService, i+1, batchCount, log.SafeErr(err))
			return xerror.WithCause(xerror.DatabaseInsertError, fmt.Errorf("batchInsertMembers - batch %d/%d insert failed: %w", i+1, batchCount, err))
		}

		logger.Debugf("%s batchInsertMembers - batch %d/%d insert succeeded",
			constants.LogPrefixService, i+1, batchCount)
	}

	logger.Debugf("%s batchInsertMembers - all batches inserted, total: %d",
		constants.LogPrefixService, totalMembers)
	return nil
}

// ==================== Handle join requests ====================

// HandleJoinRequests handles join requests (approve / reject)
func (s *GroupService) HandleJoinRequests(apiCtx *apicontext.ApiContext, groupID string, params req.HandleJoinRequestsParams) (interface{}, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Extract the pubkeys with action="add" from memberGenkeyList as the approval list
	acceptList := params.GetAcceptList()

	logger.Debugf("%s HandleJoinRequests - start handling join requests, GroupID: %s, AcceptCount: %d, RejectCount: %d",
		constants.LogPrefixService, groupID, len(acceptList), len(params.RejectList))

	// Get the operator public key
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s HandleJoinRequests - operator public key is empty", constants.LogPrefixService)
		return nil, xerror.MissingPubkeyError
	}

	// 1. Validate that the lists are not both empty
	if len(acceptList) == 0 && len(params.RejectList) == 0 {
		logger.Debugf("%s HandleJoinRequests - acceptList and rejectList cannot both be empty", constants.LogPrefixService)
		return nil, xerror.JoinRequestListEmpty
	}

	// 2. Query the group information and verify that the operator is the group owner or an admin
	group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s HandleJoinRequests - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// Check whether the operator is the group owner
	isOwner := group.OwnerPubkey == operatorPubkey
	// Check whether the user is an admin
	isAdmin := false
	if !isOwner {
		groupRole, err := s.groupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey(apiCtx, groupID, operatorPubkey)
		if err != nil {
			logger.Debugf("%s HandleJoinRequests - failed to query role: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, err
		}
		isAdmin = groupRole != nil && groupRole.RoleID == constants.RoleAdmin
	}

	if !isOwner && !isAdmin {
		logger.Debugf("%s HandleJoinRequests - operator is neither the group owner nor an admin, OperatorPubkey: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
		return nil, xerror.PermissionDenied
	}

	// 3. Verify that the join requests exist
	allPubkeys := append(acceptList, params.RejectList...)
	existingRequests, err := s.groupJoinRepo.GetByGroupIDAndPubkeys(apiCtx, groupID, allPubkeys)
	if err != nil {
		logger.Debugf("%s HandleJoinRequests - failed to query join requests: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// Build the map of existing requests
	existingMap := make(map[string]bool)
	for _, r := range existingRequests {
		existingMap[r.ApplicantPubkey] = true
	}

	// Verify that every pubkey has a corresponding join request
	for _, pubkey := range allPubkeys {
		if !existingMap[pubkey] {
			logger.Debugf("%s HandleJoinRequests - join request does not exist, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(pubkey))
			return nil, xerror.JoinRequestNotFound
		}
	}

	// 4. Branch handling
	if len(acceptList) > 0 {
		// The required fields must be validated when approving
		if params.GenPubkey == "" || len(params.MemberGenkeyList) == 0 || params.Metadata == nil {
			return nil, xerror.AcceptJoinRequestMissing
		}

		return s.handleAcceptJoinRequests(apiCtx, groupID, group, operatorPubkey, params, acceptList)
	}

	// Reject only
	return s.handleRejectOnlyJoinRequests(apiCtx, groupID, params.RejectList, params.VersionNumber)
}

// handleAcceptJoinRequests handles approving join requests
func (s *GroupService) handleAcceptJoinRequests(
	apiCtx *apicontext.ApiContext,
	groupID string,
	group *modelGorm.Group,
	operatorPubkey string,
	params req.HandleJoinRequestsParams,
	acceptList []string,
) (res.PostMemberOperationResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	var response res.PostMemberOperationResponseData

	var newMemberVer, newGenkeyVer, newMetadataVer int64
	currentTime := time.Now().UnixMilli()

	// Used to record the new members actually inserted
	var insertedCount int
	var insertedMembers []*modelGorm.GroupMember

	// Merge the accept and reject lists
	allPubkeys := append(acceptList, params.RejectList...)

	// 2. Run all database operations in a transaction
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
			logger.Debugf("%s handleAcceptJoinRequests - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionAcceptJoinRequest, &lockedGroup)
		group = &lockedGroup
		// Sync the latest version numbers to the group, to avoid reading old values when group.*Ver is used later
		group.MemberVer = newMemberVer
		group.GenkeyVer = newGenkeyVer
		group.MetadataVer = newMetadataVer

		// 2.1 Delete all handled join requests (accept + reject)
		if err := s.groupJoinRepo.DeleteByGroupIDAndPubkeysWithTx(apiCtx, tx, groupID, allPubkeys); err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to delete join requests: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		memberGenkeyList := params.MemberGenkeyList
		newMembersDto := make([]dto.Member, 0)
		//  Diff check and automatic repair
		for _, member := range memberGenkeyList {
			if member.Action == constants.MemberActionAdd {
				newMembersDto = append(
					newMembersDto,
					dto.Member{
						Pubkey:       member.Pubkey,
						Action:       member.Action,
						EncryptedKey: member.EncryptedKey,
					},
				)
			}
		}

		// Validate GroupMemberLimit and UserMaxGroupCount
		if len(newMembersDto) > 0 {
			activeCount, err := s.groupMemberRepo.CountActiveMembersWithTx(apiCtx, tx, groupID)
			if err != nil {
				logger.Debugf("%s handleAcceptJoinRequests - failed to count active members: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if activeCount+int64(len(newMembersDto)) > int64(constants.GroupMemberLimit) {
				logger.Debugf("%s handleAcceptJoinRequests - DB active members + new members exceed the limit, Active: %d, New: %d, Limit: %d",
					constants.LogPrefixService, activeCount, len(newMembersDto), constants.GroupMemberLimit)
				return xerror.GroupMemberLimitExceeded
			}

			// Collect the pubkeys of all new members
			pubkeys := make([]string, 0, len(newMembersDto))
			for _, newMemberDto := range newMembersDto {
				pubkeys = append(pubkeys, newMemberDto.Pubkey)
			}

			// Query the group counts of all new members in batch (one database query, avoiding O(N) nested queries)
			groupCounts, err := s.groupMemberRepo.BatchCountGroupsByMembersWithTx(apiCtx, tx, pubkeys)
			if err != nil {
				logger.Debugf("%s handleAcceptJoinRequests - failed to batch count the users' groups: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}

			for _, newMemberDto := range newMembersDto {
				userGroupCount := groupCounts[newMemberDto.Pubkey]
				if userGroupCount >= int64(constants.UserMaxGroupCount) {
					logger.Debugf("%s handleAcceptJoinRequests - the added member's group count has reached the limit, Pubkey: %s, Count: %d, Limit: %d",
						constants.LogPrefixService, logmask.Pubkey(newMemberDto.Pubkey), userGroupCount, constants.UserMaxGroupCount)
					return xerror.UserGroupLimitExceeded
				}
			}
		}

		newMembers := make([]*modelGorm.GroupMember, 0, len(newMembersDto))
		if len(newMembersDto) > 0 {
			// Build the new member objects (join_ver uses the value of groups.member_ver)
			for _, newMemberDto := range newMembersDto {
				member := &modelGorm.GroupMember{
					GroupID:      groupID,
					MemberPubkey: newMemberDto.Pubkey,
					JoinVer:      newMemberVer, // use the value of groups.member_ver
					LeftVer:      nil,
					JoinedAt:     currentTime,
					LeftAt:       nil,
					Alias:        nil,
					// InsertedAt and UpdatedAt are set automatically by the GORM Callback
				}
				newMembers = append(newMembers, member)
			}
			logger.Debugf("%s handleAcceptJoinRequests - built %d new members, join_ver: %d",
				constants.LogPrefixService, len(newMembers), newMemberVer)
		}

		// Batch insert the new members (if any)
		if len(newMembers) > 0 {
			logger.Debugf("%s handleAcceptJoinRequests - inserting %d new members", constants.LogPrefixService, len(newMembers))
			if err := s.batchInsertMembers(apiCtx, tx, newMembers); err != nil {
				logger.Debugf("%s handleAcceptJoinRequests - failed to batch insert new members: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			insertedCount = len(newMembers)
			// Save the inserted member records (including ID)
			insertedMembers = newMembers
		} else {
			logger.Debugf("%s handleAcceptJoinRequests - no new members to insert (all members already exist)", constants.LogPrefixService)
		}

		// Get the group members
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.6 Update the version numbers of the groups table
		if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, newGenkeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to update the version numbers of the groups table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.7 Batch process the group_gen_keys records
		traceID := apiCtx.GetTraceId()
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
		}

		// Batch insert all genkeys
		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to batch create genkeys: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s handleAcceptJoinRequests - batch created %d genkeys", constants.LogPrefixService, len(genKeys))

		// 2.8 Create the group_metadata_history record
		nameEnc, pictureEnc, noticeEnc := extractMetadataFields(params.Metadata.EncryptedMetadata)

		// Get the latest metadata to inherit burnAfterRead
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Warnf("%s handleAcceptJoinRequests - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
		}

		// Handle the BurnAfterRead inheritance and override logic
		burnAfterReadJSON, err := inheritBurnAfterRead(latestMetadata, params.Metadata.BurnAfterRead)
		if err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.RequestParamsError
		}

		// Use the existing values in the groups table (RequireReview, Disbanded, etc.)
		metadataHistory := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  nameEnc,
			PictureEnc:               pictureEnc,
			NoticeEnc:                noticeEnc,
			RequireReview:            group.RequireReview, // use the existing value instead of the default
			Disbanded:                group.Disbanded,     // use the existing value instead of the default
			MinAppVersion:            group.MinAppVersion, // use the existing value
			EncryptPubkeyForMetadata: params.Metadata.MetadataEncryptPubkey,
			BurnAfterRead:            burnAfterReadJSON, // use the external variable
			// InsertedAt is set automatically by the GORM Callback
		}

		_, err = s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory)
		if err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.9 Update the group_client_gen_keys record
		if s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) { // not saved when the switch is on
			clientGenKey := &modelGorm.GroupClientGenKey{
				GroupID:       groupID,
				Ver:           newGenkeyVer,
				EncryptPubkey: operatorPubkey,
				EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
				TraceID:       &traceID,
			}
			if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
				logger.Debugf("%s handleAcceptJoinRequests - failed to save client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 2.10 Validate gen_pubkey uniqueness
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		// group.GenkeyVer has already been updated to newGenkeyVer at this point, no +1 needed
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, newGenkeyVer); err != nil {
			return err
		}

		// 2.11 Batch write the group_change_log table
		changeInfos := GetChangedVersions(constants.ActionAcceptJoinRequest, group)

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionAcceptJoinRequest}))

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
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s handleAcceptJoinRequests - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.11 Send Nostr events asynchronously
		if len(params.EventList) > 0 {
			if err = s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s handleAcceptJoinRequests - failed to send Nostr events asynchronously: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.10 Build the response data (inside the transaction, used later for pushes and the HTTP response)
		// Deserialize AdminList
		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
			logger.Errorf("%s handleAcceptJoinRequests - failed to deserialize AdminList: %v", constants.LogPrefixService, log.SafeErr(err))
			adminList = []string{}
		}

		// Build the member list response (with ID and pubkey)
		successMemberList := make([]dto.MemberItem, len(insertedMembers))
		for i, member := range insertedMembers {
			successMemberList[i] = dto.MemberItem{
				SortID: member.InsertedAt,
				Pubkey: member.MemberPubkey,
			}
		}

		// Save operatorGenkey for the HTTP response
		var operatorGenkeyResponse *res.GenkeyResponse
		for _, memberGenkey := range params.MemberGenkeyList {
			if memberGenkey.Pubkey == operatorPubkey {
				operatorGenkeyResponse = &res.GenkeyResponse{
					EncryptedKey:  memberGenkey.EncryptedKey,
					EncryptPubkey: operatorPubkey,
				}
				break
			}
		}

		// Parse burnAfterRead for pushes and the response
		var burnAfterReadResp *res.BurnAfterReadResponse
		if len(burnAfterReadJSON) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(burnAfterReadJSON, &bar); err == nil {
				burnAfterReadResp = &res.BurnAfterReadResponse{Type: bar.Type, TTL: bar.TTL}
			}
		}

		// Build the common response data
		responseData := res.PostMemberOperationResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID: groupID,
			Owner:   group.OwnerPubkey,
			Metadata: res.GroupMetadataResponse{
				EncryptedMetadata:     params.Metadata.EncryptedMetadata,
				RequireReview:         group.RequireReview,
				Disbanded:             group.Disbanded,
				Version:               group.MinAppVersion,
				MetadataEncryptPubkey: params.Metadata.MetadataEncryptPubkey,
				CreatedAt:             group.UpdatedAt / 1000,
				BurnAfterRead:         burnAfterReadResp,
			},
			AdminList:  adminList,
			MemberList: successMemberList,
			Genkey:     nil, // set separately for each member when pushing
		}

		// 3.11 Send Switchboard pushes concurrently (inside the transaction)
		// Build the targetPubkeys map
		targetPubkeys := make(map[string]*MemberWithKey)
		for _, member := range groupMembers {
			// Find the encryptedKey of this member
			encryptedKey := ""
			for _, memberGenkey := range params.MemberGenkeyList {
				if memberGenkey.Pubkey == member.MemberPubkey {
					encryptedKey = memberGenkey.EncryptedKey
					break
				}
			}

			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   encryptedKey,
				OperatorPubkey: operatorPubkey,
			}
		}

		// Build the message
		message := dto.Message[res.PostMemberOperationResponseData]{
			Action: constants.ActionAcceptJoinRequest,
			Data:   responseData,
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)

		// Save responseData and operatorGenkeyResponse for use outside the transaction
		response = responseData
		response.Genkey = operatorGenkeyResponse

		return nil
	})
	if err != nil {
		logger.Debugf("%s handleAcceptJoinRequests - failed to handle join requests: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	// Push the join request summary
	if err := s.sendJoinRequestSummaryToGroup(apiCtx, groupID); err != nil {
		logger.Warnf("%s handleAcceptJoinRequests - failed to push the join request summary: %v", constants.LogPrefixService, log.SafeErr(err))
	}

	logger.Debugf("%s handleAcceptJoinRequests - join requests handled, GroupID: %s, new members: %d, version numbers MemberVer: %d->%d, GenkeyVer: %d->%d, MetadataVer: %d->%d",
		constants.LogPrefixService, groupID, insertedCount, group.MemberVer, newMemberVer,
		group.GenkeyVer, newGenkeyVer, group.MetadataVer, newMetadataVer)
	return response, nil
}

// handleRejectOnlyJoinRequests handles join requests that are only rejected
func (s *GroupService) handleRejectOnlyJoinRequests(
	apiCtx *apicontext.ApiContext,
	groupID string,
	rejectList []string,
	versionNumber req.HandleJoinRequestsVersionNumber,
) (interface{}, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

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
		if versionNumber.MemberVer != group.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = group.MemberVer
		}
		if versionNumber.GenkeyVer != group.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = group.GenkeyVer
		}
		if versionNumber.MetadataVer != group.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = group.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s handleRejectOnlyJoinRequests - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		if err := s.groupJoinRepo.DeleteByGroupIDAndPubkeysWithTx(apiCtx, tx, groupID, rejectList); err != nil {
			logger.Debugf("%s handleRejectOnlyJoinRequests - failed to delete join requests: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		logger.Debugf("%s handleRejectOnlyJoinRequests - failed to handle rejected join requests: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	if err := s.sendJoinRequestSummaryToGroup(apiCtx, groupID); err != nil {
		logger.Warnf("%s handleRejectOnlyJoinRequests - failed to push the join request summary: %v", constants.LogPrefixService, log.SafeErr(err))
	}

	logger.Debugf("%s handleRejectOnlyJoinRequests - rejected join requests handled, GroupID: %s, rejected: %d",
		constants.LogPrefixService, groupID, len(rejectList))
	return nil, nil
}

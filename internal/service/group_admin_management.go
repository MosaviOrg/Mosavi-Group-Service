package service

import (
	"encoding/json"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// ==================== Admin management methods ====================
// This file contains the methods of GroupService related to admin management (add, remove)
// These methods can only be called by the group owner and manage the admin list of the group

// AddAdmin adds admins
//
// Description:
//
//	Promotes the specified members to admins, updates the related tables and sends notifications
//
// Permission requirements:
//   - the operator must be the group owner (group.owner_pubkey)
//   - the target member must be a group member (in the group_members table with left_at IS NULL)
//   - the target member must not be the group owner (cannot be both group owner and admin)
//
// Main flow:
//  1. Verify that the operator is the group owner
//  2. Verify that the target member is a group member and not the group owner
//  3. In the transaction:
//     a) add the admin role for the target member (group_roles table)
//     b) update admin_ver and admin_list of the groups table
//     c) record the change log (group_change_log table)
//     d) send Nostr events asynchronously
//     e) send Switchboard notifications concurrently (a customized message is built for each member)
//  4. Build the response data
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - groupID: group ID
//   - params: add admins request parameters, containing:
//   - AdminList: the list of admin public keys to add
//   - EventList: Nostr event list
//
// Returns:
//   - res.PostAdminOperationResponseData: response data, containing:
//   - GroupID: group ID
//   - AdminList: the complete updated admin list
//   - error: error information
func (s *GroupService) AddAdmin(apiCtx *apicontext.ApiContext, groupID string, params req.PostAdminOperationParams) (res.PostAdminOperationResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s AddAdmin - start adding admins, GroupID: %s, AdminCount: %d", constants.LogPrefixService, groupID, len(params.AdminList))

	var response res.PostAdminOperationResponseData

	// Get the operator public key from the ApiContext
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s AddAdmin - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	// Validate the limit on the number of admins added in batch
	if len(params.AdminList) > constants.GroupBatchAddAdminLimit {
		logger.Debugf("%s AddAdmin - batch add admins count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, len(params.AdminList), constants.GroupBatchAddAdminLimit)
		return response, xerror.BatchSizeLimitExceeded
	}

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey
	var message dto.Message[res.PostAdminOperationResponseData]

	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 1. Lock the group in the transaction and query it
		group, err := s.groupRepo.GetByGroupIDWithLock(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddAdmin - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2. Verify that the operator is the group owner
		if group.OwnerPubkey != operatorPubkey {
			logger.Debugf("%s AddAdmin - operator is not the group owner, OperatorPubkey: %s, OwnerPubkey: %s",
				constants.LogPrefixService, logmask.Pubkey(operatorPubkey), logmask.Pubkey(group.OwnerPubkey))
			return xerror.NotGroupOwner
		}

		// 3. Version number validation
		mismatchVersions := ValidateVersionNumbers(
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   params.VersionNumber.MemberVer,
				GenkeyVer:   params.VersionNumber.GenkeyVer,
				MetadataVer: params.VersionNumber.MetadataVer,
			},
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   group.MemberVer,
				GenkeyVer:   group.GenkeyVer,
				MetadataVer: group.MetadataVer,
			},
		)
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s AddAdmin - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		// 2. Parse the existing AdminList (parse first, no database query needed)
		var currentAdminList []string
		if err := json.Unmarshal(group.AdminList, &currentAdminList); err != nil {
			logger.Debugf("%s AddAdmin - failed to deserialize the existing admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3. Build a map of the existing admins for fast lookup
		currentAdminMap := make(map[string]bool)
		for _, admin := range currentAdminList {
			currentAdminMap[admin] = true
		}

		// 4. First round of validation: checks that need no database query
		for _, adminPubkey := range params.AdminList {
			// 4.1 Validate that the group owner cannot be set as an admin
			if adminPubkey == group.OwnerPubkey {
				logger.Debugf("%s AddAdmin - the group owner cannot be set as admin, OwnerPubkey: %s", constants.LogPrefixService, logmask.Pubkey(adminPubkey))
				mismatchVersions := make(map[string]int64)
				mismatchVersions["metadataVer"] = group.MetadataVer
				return xerror.NewVersionMismatchWithDataError(mismatchVersions)
			}

			// 4.2 Validate whether already an admin (fail early, avoiding unnecessary database queries)
			// If already an admin, return a version mismatch error; the client can call the data update endpoint based on this error
			if currentAdminMap[adminPubkey] {
				logger.Debugf("%s AddAdmin - member is already an admin, AdminPubkey: %s", constants.LogPrefixService, logmask.Pubkey(adminPubkey))
				mismatchVersions := make(map[string]int64)
				mismatchVersions["metadataVer"] = group.MetadataVer
				return xerror.NewVersionMismatchWithDataError(mismatchVersions)
			}
		}

		// 5. Get the active member map (queried only when needed)
		activeMembers, err := s.groupMemberRepo.GetActiveMembersMap(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddAdmin - failed to query active members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 6. Second round of validation: checks that need a database query
		for _, adminPubkey := range params.AdminList {
			// 6.1 Validate whether a group member
			if !activeMembers[adminPubkey] {
				logger.Debugf("%s AddAdmin - public key is not a group member, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(adminPubkey))
				return xerror.MemberNotFound
			}
		}

		// 7. Incremental update: merge the old and new admin lists (de-duplicated)
		adminMap := make(map[string]bool)
		for _, admin := range currentAdminList {
			adminMap[admin] = true
		}
		for _, admin := range params.AdminList {
			adminMap[admin] = true
		}

		// Build the final admin list
		finalAdminList := make([]string, 0, len(adminMap))
		for admin := range adminMap {
			finalAdminList = append(finalAdminList, admin)
		}

		// Check whether the number of admins exceeds the limit
		if len(finalAdminList) > constants.GroupAdminLimit {
			logger.Debugf("%s AddAdmin - admin count exceeds the limit, Count: %d, Limit: %d",
				constants.LogPrefixService, len(finalAdminList), constants.GroupAdminLimit)
			return xerror.GroupAdminLimitExceeded
		}

		// 8. Check the admin group count limit of the users of all newly added admins (check before updating data, fail early)
		// Note: all members in params.AdminList are newly added admins (already validated earlier as not existing admins)
		for _, adminPubkey := range params.AdminList {

			// Check whether the number of groups the user administers has reached the limit
			adminCount, err := s.groupRoleRepo.CountByMemberPubkeyAndRoleWithTx(apiCtx, tx, adminPubkey, constants.RoleAdmin)
			if err != nil {
				logger.Debugf("%s AddAdmin - failed to query the user's admin group count: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if adminCount >= int64(constants.UserMaxAdminGroupCount) {
				logger.Debugf("%s AddAdmin - the number of groups the user administers has reached the limit, Pubkey: %s, Count: %d, Limit: %d",
					constants.LogPrefixService, logmask.Pubkey(adminPubkey), adminCount, constants.UserMaxAdminGroupCount)
				return xerror.UserAdminGroupLimitExceeded
			}
		}

		finalAdminListJSON, err := json.Marshal(finalAdminList)
		if err != nil {
			logger.Debugf("%s AddAdmin - failed to serialize admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Calculate the new version number (based on the current version)
		newMemberVer, newGenkeyVer, newMetadataVer := CalculateAllVersions(constants.ActionAddAdmin, group)

		// Get the change information first (the group still has the old version at this point)
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		changeInfos := GetChangedVersions(constants.ActionAddAdmin, group)

		// Then update the version numbers and data of the group
		group.AdminList = finalAdminListJSON
		group.MetadataVer = newMetadataVer

		// 4.1 Update the Groups table
		if err := s.groupRepo.UpdateAdminListWithTx(apiCtx, tx, group); err != nil {
			logger.Debugf("%s AddAdmin - failed to update group admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		adminList := params.AdminList

		// 4.1.1 Query the latest metadata and insert a new version of metadata history
		// Because AddAdmin updated MetadataVer, the corresponding metadata history record must be created
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddAdmin - failed to query the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		if latestMetadata == nil {
			logger.Debugf("%s AddAdmin - latest metadata not found, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.WithCause(xerror.InternalServerError, fmt.Errorf("AddAdmin - latest metadata not found, GroupID: %s", groupID))
		}

		// Create a new version of metadata history (copy the latest metadata, using the new version number)
		newMetadata := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  latestMetadata.NameEnc,
			PictureEnc:               latestMetadata.PictureEnc,
			NoticeEnc:                latestMetadata.NoticeEnc,
			RequireReview:            latestMetadata.RequireReview,
			Disbanded:                latestMetadata.Disbanded,
			MinAppVersion:            latestMetadata.MinAppVersion,
			EncryptPubkeyForMetadata: latestMetadata.EncryptPubkeyForMetadata,
			BurnAfterRead:            latestMetadata.BurnAfterRead,
		}

		if _, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, newMetadata); err != nil {
			logger.Debugf("%s AddAdmin - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s AddAdmin - metadata history created, Ver: %d", constants.LogPrefixService, newMetadataVer)

		// 4.2 Create role records for all newly added admins
		// Note: all members in params.AdminList are newly added admins (already validated earlier)
		for _, adminPubkey := range params.AdminList {

			// Create roles for the newly added admins
			role := &modelGorm.GroupRole{
				GroupID:      groupID,
				RoleID:       constants.RoleAdmin,
				MemberPubkey: adminPubkey,
			}
			if err := s.groupRoleRepo.CreateWithTx(apiCtx, tx, role); err != nil {
				logger.Debugf("%s AddAdmin - failed to create admin role: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 5.3 Batch write the group_change_log table

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionAddAdmin}))

		for _, changeInfo := range changeInfos {
			changeLogs = append(changeLogs, modelGorm.GroupChangeLog{
				TraceID:             apiCtx.GetTraceId(),
				GroupID:             groupID,
				Ver:                 changeInfo.NewVer,
				ChangeType:          changeInfo.ChangeType,
				ActorPubkey:         operatorPubkey,
				MemberEncryptPubkey: &operatorPubkey,
				Payload:             payload,
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s AddAdmin - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.4 Store and send the Nostr events in the transaction
		if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s AddAdmin - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Get the group members
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s AddAdmin - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5.5 Prepare the Switchboard push data (inside the transaction)
		// Build the targetPubkeys map (AddAdmin needs no genkey)
		targetPubkeys = make(map[string]*MemberWithKey)
		for _, member := range groupMembers {
			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   "", // AddAdmin needs no genkey
				OperatorPubkey: operatorPubkey,
			}
		}

		// Build the response data (inside the transaction)
		response = res.PostAdminOperationResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID:   groupID,
			AdminList: adminList,
		}

		// Build the push message (inside the transaction)
		message = dto.Message[res.PostAdminOperationResponseData]{
			Action: constants.ActionAddAdmin,
			Data:   response,
		}

		return nil
	})
	if err != nil {
		logger.Debugf("%s AddAdmin - failed to add admins: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, send pushes asynchronously (without waiting for the result)
	if len(targetPubkeys) > 0 {
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message)
	}

	logger.Debugf("%s AddAdmin - admins added, GroupID: %s, new admins: %d",
		constants.LogPrefixService, groupID, len(params.AdminList))
	return response, nil
}

// RemoveAdmin removes admins
//
// Description:
//
//	Revokes the admin permission of the specified members, updates the related tables and sends notifications
//
// Permission requirements:
//   - the operator must be the group owner (group.owner_pubkey)
//   - the target member must be an existing admin (in group.admin_list)
//
// Main flow:
//  1. Verify that the operator is the group owner
//  2. Verify that the target member is an existing admin
//  3. In the transaction:
//     a) delete the admin role of the target member (group_roles table)
//     b) update admin_ver and admin_list of the groups table
//     c) record the change log (group_change_log table)
//     d) send Nostr events asynchronously
//     e) send Switchboard notifications concurrently (a customized message is built for each member)
//  4. Build the response data
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - groupID: group ID
//   - params: remove admins request parameters, containing:
//   - AdminList: the list of admin public keys to remove
//   - EventList: Nostr event list
//
// Returns:
//   - res.PostAdminOperationResponseData: response data, containing:
//   - GroupID: group ID
//   - AdminList: the complete updated admin list
//   - error: error information
func (s *GroupService) RemoveAdmin(apiCtx *apicontext.ApiContext, groupID string, params req.PostAdminOperationParams) (res.PostAdminOperationResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s RemoveAdmin - start removing admins, GroupID: %s, AdminCount: %d", constants.LogPrefixService, groupID, len(params.AdminList))

	var response res.PostAdminOperationResponseData

	// Get the operator public key from the ApiContext
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s RemoveAdmin - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	// Validate the limit on the number of admins removed in batch
	if len(params.AdminList) > constants.GroupBatchRemoveAdminLimit {
		logger.Debugf("%s RemoveAdmin - batch remove admins count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, len(params.AdminList), constants.GroupBatchRemoveAdminLimit)
		return response, xerror.BatchSizeLimitExceeded
	}

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey
	var message dto.Message[res.PostAdminOperationResponseData]

	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 1. Lock the group in the transaction and query it
		group, err := s.groupRepo.GetByGroupIDWithLock(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveAdmin - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2. Verify that the operator is the group owner
		if group.OwnerPubkey != operatorPubkey {
			logger.Debugf("%s RemoveAdmin - operator is not the group owner, OperatorPubkey: %s, OwnerPubkey: %s",
				constants.LogPrefixService, logmask.Pubkey(operatorPubkey), logmask.Pubkey(group.OwnerPubkey))
			return xerror.NotGroupOwner
		}

		// 3. Version number validation
		mismatchVersions := ValidateVersionNumbers(
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   params.VersionNumber.MemberVer,
				GenkeyVer:   params.VersionNumber.GenkeyVer,
				MetadataVer: params.VersionNumber.MetadataVer,
			},
			struct{ MemberVer, GenkeyVer, MetadataVer int64 }{
				MemberVer:   group.MemberVer,
				GenkeyVer:   group.GenkeyVer,
				MetadataVer: group.MetadataVer,
			},
		)
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s RemoveAdmin - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		// 4. Parse the existing AdminList
		var currentAdminList []string
		if err := json.Unmarshal(group.AdminList, &currentAdminList); err != nil {
			logger.Debugf("%s RemoveAdmin - failed to deserialize the existing admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 5. Build a map of the existing admins for fast lookup
		currentAdminMap := make(map[string]bool)
		for _, admin := range currentAdminList {
			currentAdminMap[admin] = true
		}

		// 6. First round of validation: checks that need no database query
		for _, adminPubkey := range params.AdminList {
			// 6.1 Validate that the group owner cannot be removed from the admin list
			if adminPubkey == group.OwnerPubkey {
				logger.Debugf("%s RemoveAdmin - the group owner cannot be removed from the admin list (the group owner should not be an admin), OwnerPubkey: %s",
					constants.LogPrefixService, logmask.Pubkey(adminPubkey))
				mismatchVersions := make(map[string]int64)
				mismatchVersions["metadataVer"] = group.MetadataVer
				return xerror.NewVersionMismatchWithDataError(mismatchVersions)
			}

			// 6.2 Validate that the admin to remove must be an existing admin (check the admin identity before confirming group membership)
			// If not an admin, return a version mismatch error; the client can call the data update endpoint based on this error
			if !currentAdminMap[adminPubkey] {
				logger.Debugf("%s RemoveAdmin - the admin to remove is not an existing admin, AdminPubkey: %s",
					constants.LogPrefixService, logmask.Pubkey(adminPubkey))
				mismatchVersions := make(map[string]int64)
				mismatchVersions["metadataVer"] = group.MetadataVer
				return xerror.NewVersionMismatchWithDataError(mismatchVersions)
			}
		}

		// 7. Get the active member map (queried only when needed)
		activeMembersMap, err := s.groupMemberRepo.GetActiveMembersMap(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveAdmin - failed to query active members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 8. Second round of validation: checks that need a database query
		for _, adminPubkey := range params.AdminList {
			// 8.1 Validate that the admin to remove is still a group member (if they have left the group, their admin status cannot be removed)
			if !activeMembersMap[adminPubkey] {
				logger.Debugf("%s RemoveAdmin - the admin to remove is not a group member, AdminPubkey: %s",
					constants.LogPrefixService, logmask.Pubkey(adminPubkey))
				return xerror.MemberNotFound
			}
		}

		// 3. Incremental update: remove the specified admins from the existing list
		removeMap := make(map[string]bool)
		for _, admin := range params.AdminList {
			removeMap[admin] = true
		}

		finalAdminList := make([]string, 0)
		for _, admin := range currentAdminList {
			if !removeMap[admin] {
				finalAdminList = append(finalAdminList, admin)
			}
		}

		adminListJSON, err := json.Marshal(finalAdminList)
		if err != nil {
			logger.Debugf("%s RemoveAdmin - failed to serialize admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Calculate the new version number (based on the current version)
		newMemberVer, newGenkeyVer, newMetadataVer := CalculateAllVersions(constants.ActionRemoveAdmin, group)

		// Get the change information first (the group still has the old version at this point)
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		changeInfos := GetChangedVersions(constants.ActionRemoveAdmin, group)

		// Then update the version numbers and data of the group
		group.AdminList = adminListJSON
		group.MetadataVer = newMetadataVer

		// 4.1 Update the Groups table
		if err := s.groupRepo.UpdateAdminListWithTx(apiCtx, tx, group); err != nil {
			logger.Debugf("%s RemoveAdmin - failed to update group admin list: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		adminList := params.AdminList

		// 4.1.1 Query the latest metadata and insert a new version of metadata history
		// Because RemoveAdmin updated MetadataVer, the corresponding metadata history record must be created
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveAdmin - failed to query the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		if latestMetadata == nil {
			logger.Debugf("%s RemoveAdmin - latest metadata not found, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.WithCause(xerror.InternalServerError, fmt.Errorf("RemoveAdmin - latest metadata not found, GroupID: %s", groupID))
		}

		// Create a new version of metadata history (copy the latest metadata, using the new version number)
		newMetadata := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  latestMetadata.NameEnc,
			PictureEnc:               latestMetadata.PictureEnc,
			NoticeEnc:                latestMetadata.NoticeEnc,
			RequireReview:            latestMetadata.RequireReview,
			Disbanded:                latestMetadata.Disbanded,
			MinAppVersion:            latestMetadata.MinAppVersion,
			EncryptPubkeyForMetadata: latestMetadata.EncryptPubkeyForMetadata,
			BurnAfterRead:            latestMetadata.BurnAfterRead,
		}

		if _, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, newMetadata); err != nil {
			logger.Debugf("%s RemoveAdmin - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s RemoveAdmin - metadata history created, Ver: %d", constants.LogPrefixService, newMetadataVer)

		// 4.2 Delete the role records of the specified admins from the group_role table
		if err := s.groupRoleRepo.DeleteByMemberPubkeysWithTx(apiCtx, tx, groupID, params.AdminList); err != nil {
			logger.Debugf("%s RemoveAdmin - failed to delete admin role: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 4.3 Batch write the group_change_log table

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionRemoveAdmin}))

		for _, changeInfo := range changeInfos {
			changeLogs = append(changeLogs, modelGorm.GroupChangeLog{
				TraceID:             apiCtx.GetTraceId(),
				GroupID:             groupID,
				Ver:                 changeInfo.NewVer,
				ChangeType:          changeInfo.ChangeType,
				ActorPubkey:         operatorPubkey,
				MemberEncryptPubkey: &operatorPubkey,
				Payload:             payload,
			})
		}

		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s RemoveAdmin - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 4.4 Store and send the Nostr events in the transaction
		if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s RemoveAdmin - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Get the group members (for push notifications)
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s RemoveAdmin - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 4.5 Prepare the Switchboard push data (inside the transaction)
		// Build the targetPubkeys map (RemoveAdmin needs no genkey)
		targetPubkeys = make(map[string]*MemberWithKey)
		for _, member := range groupMembers {
			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   "", // RemoveAdmin needs no genkey
				OperatorPubkey: operatorPubkey,
			}
		}

		// Build the response data (inside the transaction)
		response = res.PostAdminOperationResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   newMemberVer,
				GenkeyVer:   newGenkeyVer,
				MetadataVer: newMetadataVer,
			},
			GroupID:   groupID,
			AdminList: adminList,
		}

		// Build the push message (inside the transaction)
		message = dto.Message[res.PostAdminOperationResponseData]{
			Action: constants.ActionRemoveAdmin,
			Data:   response,
		}

		return nil
	})
	if err != nil {
		logger.Debugf("%s RemoveAdmin - failed to remove admins: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, send pushes asynchronously (without waiting for the result)
	if len(targetPubkeys) > 0 {
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message)
	}

	logger.Debugf("%s RemoveAdmin - admins removed, GroupID: %s, removed admins: %d",
		constants.LogPrefixService, groupID, len(params.AdminList))
	return response, nil
}

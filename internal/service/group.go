package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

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
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/encrypt"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/pushserver"
)

type GroupService struct {
	groupRepo          *repo.GroupRepo
	groupMemberRepo    *repo.GroupMemberRepo
	groupOwnerRepo     *repo.GroupOwnerRepo
	groupRoleRepo      *repo.GroupRoleRepo
	groupKeyRepo       *repo.GroupKeyRepo
	groupMetadataRepo  *repo.GroupMetadataRepo
	groupJoinRepo      *repo.GroupJoinRequestRepo
	changeLogRepo      *repo.GroupChangeLogRepo
	txManager          *infra.TransactionManager
	switchboardClient  *SwitchboardClient
	switchboardHelper  *SwitchboardHelperService // push helper service
	groupNoticeService *GroupNoticeService
	eventBroadcaster   *NostrEventBroadcaster
	eventStore         *NostrEventStore
	joinGuard          *JoinGuard // join ticket and join rate limit
	config             model.Env
}

func NewGroupService(
	config model.Env,
	groupRepo *repo.GroupRepo,
	groupMemberRepo *repo.GroupMemberRepo,
	groupOwnerRepo *repo.GroupOwnerRepo,
	groupRoleRepo *repo.GroupRoleRepo,
	groupKeyRepo *repo.GroupKeyRepo,
	groupMetadataRepo *repo.GroupMetadataRepo,
	groupJoinRepo *repo.GroupJoinRequestRepo,
	changeLogRepo *repo.GroupChangeLogRepo,
	txManager *infra.TransactionManager,
	switchboardClient *SwitchboardClient,
	switchboardHelper *SwitchboardHelperService,
	groupNoticeService *GroupNoticeService,
	eventBroadcaster *NostrEventBroadcaster,
	joinGuard *JoinGuard,
) *GroupService {
	// Initialize NostrEventStore
	eventStore := NewNostrEventStore(eventBroadcaster)

	return &GroupService{
		groupRepo:          groupRepo,
		groupMemberRepo:    groupMemberRepo,
		groupOwnerRepo:     groupOwnerRepo,
		groupRoleRepo:      groupRoleRepo,
		groupKeyRepo:       groupKeyRepo,
		groupMetadataRepo:  groupMetadataRepo,
		groupJoinRepo:      groupJoinRepo,
		changeLogRepo:      changeLogRepo,
		txManager:          txManager,
		switchboardClient:  switchboardClient,
		switchboardHelper:  switchboardHelper,
		groupNoticeService: groupNoticeService,
		eventBroadcaster:   eventBroadcaster,
		eventStore:         eventStore,
		joinGuard:          joinGuard,
		config:             config,
	}
}

func (s *GroupService) CreateGroup(apiCtx *apicontext.ApiContext, params req.PostCreateGroupParams) (res.PostCreateGroupResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s CreateGroup - validate group parameters", constants.LogPrefixService)

	var response res.PostCreateGroupResponseData

	// Get the creator public key from the ApiContext
	founderPubkey := apiCtx.GetPubkey()
	if founderPubkey == "" {
		logger.Debugf("%s CreateGroup - creator public key is empty", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}

	// a deployment that has disabled joining without review does not allow creating no-review groups (always nil when the switch is off)
	if err := s.checkNoReviewAllowed(params.Metadata.RequireReview); err != nil {
		logger.Debugf("%s CreateGroup - this deployment has disabled no-review groups, rejecting requireReview=false", constants.LogPrefixService)
		return response, err
	}

	// 1. Assemble the data - use the pubkey in the header as the creator
	groupID := ""
	if params.Seed != "" {
		groupID = encrypt.GenerateGroupID(founderPubkey, params.Seed)
	} else {
		return response, xerror.RequestParamsError
	}
	logger.Debugf("%s CreateGroup - using FounderPubkey: %s to generate GroupID: %s", constants.LogPrefixService, logmask.Pubkey(founderPubkey), groupID)

	// 1.1 Quick pre-check whether the group already exists (outside the transaction, optional optimization)
	// Note: this check runs outside the transaction, mainly to fail fast and reduce unnecessary transaction overhead
	// Under concurrency two requests may still pass this check at the same time, but the database unique constraint guarantees eventual consistency
	exists, err := s.groupRepo.ExistsByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s CreateGroup - failed to check whether the group exists: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if exists {
		logger.Debugf("%s CreateGroup - group already exists, GroupID: %s", constants.LogPrefixService, groupID)
		return response, xerror.GroupAlreadyExists
	}

	// Check that the number of members meets the requirements
	memberCount := len(params.MemberGenkeyList)
	if memberCount < constants.GroupMinMemberCount {
		logger.Debugf("%s CreateGroup - insufficient group member count, Count: %d, MinRequired: %d",
			constants.LogPrefixService, memberCount, constants.GroupMinMemberCount)
		return response, xerror.GroupMemberTooFew
	}
	if memberCount > constants.GroupMemberLimit {
		logger.Debugf("%s CreateGroup - group member count exceeds the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, memberCount, constants.GroupMemberLimit)
		return response, xerror.GroupMemberLimitExceeded
	}

	// Members one create may list (the rest are added later through member/add or invitations)
	if limit := s.config.Basic.GetCreateMaxInitialMembers(); limit > 0 && memberCount > limit {
		logger.Debugf("%s CreateGroup - too many initial members, Count: %d, Limit: %d",
			constants.LogPrefixService, memberCount, limit)
		return response, xerror.BatchSizeLimitExceeded
	}

	// Build the admin list, adding the creator to it
	adminList := make([]string, 0)
	adminListJson, err := json.Marshal(adminList)
	if err != nil {
		logger.Debugf("%s CreateGroup - failed to serialize AdminList: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.RequestParamsError
	}
	adminListJsonStr := string(adminListJson)

	// Build the DTO for creating the group
	createDTO := dto.CreateGroupDTO{
		GroupID:       groupID,
		FounderPubkey: founderPubkey,
		AdminListStr:  adminListJsonStr,
		AdminList:     adminList,
		MemberVer:     constants.InitialVersion,
		GenkeyVer:     constants.InitialVersion,
		MetadataVer:   constants.InitialVersion,
		MinAppVersion: model.EnvConfig.Basic.GetMinAppVersion(),
	}

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey
	var message dto.Message[res.PostCreateGroupResponseData]
	memberList := make([]dto.MemberItem, 0)

	// 2. Run all database operations in a transaction
	var createdGroup *modelGorm.Group
	err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 2.0 Owned-group cap of the creator (the same cap applies when accepting an owner transfer). Counted under the
		// creator's owner lock, held until the end of the transaction, so that concurrent creates (and owner transfer
		// acceptances) for the same pubkey cannot together exceed it
		if err := s.checkOwnedGroupCapWithTx(apiCtx, tx, founderPubkey); err != nil {
			return err
		}

		// 2.1 Store the Groups table
		group, err := s.createGroupWithTx(apiCtx, tx, createDTO, params)
		if err != nil {
			// Check for a unique constraint violation (the concurrent creation case)
			errMsg := strings.ToLower(err.Error())
			if strings.Contains(errMsg, "duplicate key") ||
				strings.Contains(errMsg, "unique constraint") ||
				strings.Contains(errMsg, "unique violation") {
				logger.Debugf("%s CreateGroup - concurrent creation detected that the group already exists, GroupID: %s", constants.LogPrefixService, groupID)
				return xerror.GroupAlreadyExists
			}
			logger.Debugf("%s CreateGroup - failed to store the Groups table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		createdGroup = group

		// 2.2 Store the GroupRoles table (now based on the member list)
		if err := s.createGroupRolesWithTx(apiCtx, tx, groupID, founderPubkey); err != nil {
			logger.Debugf("%s CreateGroup - failed to store the GroupRoles table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.3 Store the GroupMembers table
		targetPubkeys, memberList, err = s.createGroupMembersWithTx(apiCtx, tx, groupID, params, createDTO, founderPubkey)
		if err != nil {
			logger.Debugf("%s CreateGroup - failed to store the GroupMembers table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.4 Store the GroupOwnerHistory table
		if err := s.createGroupOwnerHistoryWithTx(apiCtx, tx, groupID, founderPubkey); err != nil {
			logger.Debugf("%s CreateGroup - failed to store the GroupOwnerHistory table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.6 Store the GroupGenKeys table
		if err := s.createGroupGenKeysWithTx(apiCtx, tx, groupID, params); err != nil {
			logger.Debugf("%s CreateGroup - failed to store the GroupGenKeys table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.7 Store the GroupMetadataHistory table
		createdMetadata, err := s.createGroupMetadataWithTx(apiCtx, tx, groupID, params)
		if err != nil {
			logger.Debugf("%s CreateGroup - failed to store the GroupMetadataHistory table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.8 Store the GroupClientGenKey table
		if err := s.createGroupClientGenKeyWithTx(apiCtx, tx, groupID, founderPubkey, params); err != nil {
			logger.Debugf("%s CreateGroup - failed to store the GroupClientGenKey table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.9 Validate gen_pubkey uniqueness
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, constants.InitialVersion); err != nil {
			return err
		}

		// 2.10 Batch store the GroupChangeLog table (split into several records by version change)
		// Use a temporary group object to compute the version changes (for the create operation all versions go from 0 -> 1)
		tempGroup := &modelGorm.Group{
			MemberVer:   createDTO.MemberVer,
			GenkeyVer:   createDTO.GenkeyVer,
			MetadataVer: createDTO.MetadataVer,
		}
		changeInfos := GetChangedVersions(
			constants.ActionCreate,
			tempGroup,
		)

		changeLogs := make([]modelGorm.GroupChangeLog, 0)
		// Set the Payload for each record (only the operation type is stored)
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionCreate}))
		for _, changeInfo := range changeInfos {
			changeLog := modelGorm.GroupChangeLog{
				TraceID:             apiCtx.GetTraceId(),
				GroupID:             groupID,
				Ver:                 changeInfo.NewVer,
				ChangeType:          changeInfo.ChangeType,
				ActorPubkey:         founderPubkey,
				GenPubkey:           &params.GenPubkey,
				MemberEncryptPubkey: &founderPubkey,
				Payload:             payload,
			}
			changeLogs = append(changeLogs, changeLog)
		}
		// Batch insert
		if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
			logger.Debugf("%s CreateGroup - failed to batch store the GroupChangeLog table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 2.10 Check the client events, then the per-creator rate limit (create_guard.go; after every other check so
		// that a rejected request counts nowhere), then store and send the Nostr events in the transaction
		if err := s.checkClientEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			return err
		}
		if err := s.joinGuard.CheckCreateRate(apiCtx, groupID, founderPubkey); err != nil {
			return err
		}
		if err := s.storeNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s CreateGroup - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3. Build the response data (assembled only once, used for both the HTTP response and the push messages)
		genkey := buildGenkeyForResponse(params.MemberGenkeyList, founderPubkey)

		// Build the metadata response
		metadataResp := res.GroupMetadataResponse{
			EncryptedMetadata: [][]string{
				{constants.MetadataFieldName, params.Metadata.Name},
				{constants.MetadataFieldPicture, params.Metadata.Picture},
				{constants.MetadataFieldNotice, params.Metadata.Notice},
			},
			RequireReview:         params.Metadata.RequireReview,
			Disbanded:             createdGroup.Disbanded,
			Version:               createdGroup.MinAppVersion,
			MetadataEncryptPubkey: params.Metadata.MetadataEncryptPubkey,
			CreatedAt:             createdGroup.InsertedAt / 1000,
		}

		// Deserialize the BurnAfterRead field
		if createdMetadata.BurnAfterRead != nil {
			var burnAfterRead res.BurnAfterReadResponse
			if err := json.Unmarshal(createdMetadata.BurnAfterRead, &burnAfterRead); err == nil {
				metadataResp.BurnAfterRead = &burnAfterRead
			}
		}

		response = res.PostCreateGroupResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   createDTO.MemberVer,
				GenkeyVer:   createDTO.GenkeyVer,
				MetadataVer: createDTO.MetadataVer,
			},
			GroupID:    groupID,
			Owner:      founderPubkey,
			MemberList: memberList,
			AdminList:  adminList,
			Genkey:     genkey, // the HTTP response uses the creator's genkey
			Metadata:   metadataResp,
		}

		// 4. Send Switchboard notifications concurrently (including the group owner, multi-device supported)
		// Build the message with the generic dto.Message structure
		message = dto.Message[res.PostCreateGroupResponseData]{
			Action: constants.ActionCreate,
			Data:   response,
		}

		return nil
	})
	if err != nil {
		logger.Debugf("%s CreateGroup - transaction failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group (defensive).
	// Creating a group generates a new GroupID, so in theory there is no earlier cache hit; but this stays consistent with the other write paths,
	// to prevent silent regressions caused by future refactors (such as pre-allocating GroupID).
	s.groupMemberRepo.InvalidateMembersCache(response.GroupID)

	// After the transaction succeeds, send pushes asynchronously (without waiting for the result)
	if len(targetPubkeys) > 0 {
		s.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message)
	}

	logger.Debugf("%s CreateGroup - group created, GroupID: %s", constants.LogPrefixService, response.GroupID)

	return response, nil
}

// buildGroupNotificationMessageWithGroup builds the group notification message (using real group data)
// Deprecated: prefer buildNotificationFromResponse, which reuses the response data
// Deprecated: kept for compatibility with old code; new code should use buildNotificationFromResponse

// createGroupWithTx creates the main group table record (using a transaction)
func (s *GroupService) createGroupWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, createDTO dto.CreateGroupDTO, params req.PostCreateGroupParams) (*modelGorm.Group, error) {
	// Serialize AdminList to JSON
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	adminListJSON, err := json.Marshal(createDTO.AdminList)
	if err != nil {
		logger.Debugf("%s createGroupWithTx - failed to serialize AdminList: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	group := &modelGorm.Group{
		GroupID:       createDTO.GroupID,
		Seed:          params.Seed,
		FounderPubkey: createDTO.FounderPubkey,
		OwnerPubkey:   createDTO.FounderPubkey,
		MemberVer:     createDTO.MemberVer,   // use the DTO field directly
		GenkeyVer:     createDTO.GenkeyVer,   // use the DTO field directly
		MetadataVer:   createDTO.MetadataVer, // use the DTO field directly
		RequireReview: params.Metadata.RequireReview,
		Disbanded:     false,
		MinAppVersion: createDTO.MinAppVersion,
		AdminList:     adminListJSON,
	}

	if err := s.groupRepo.CreateWithTx(apiCtx, tx, group); err != nil {
		return nil, err
	}

	return group, nil
}

// createGroupRolesWithTx creates the group role records (using a transaction)
func (s *GroupService) createGroupRolesWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, groupID string, founderPubkey string) error {
	groupRole := &modelGorm.GroupRole{
		GroupID:      groupID,
		RoleID:       constants.RoleOwner,
		MemberPubkey: founderPubkey,
	}

	return s.groupRoleRepo.CreateWithTx(apiCtx, tx, groupRole)
}

// createGroupMembersWithTx creates the group member records (using a transaction, batch insert supported)
// Returns: groupMemberMap (for pushes), memberList (for the response), error
// Note: no concurrency inside the transaction, because the transaction shares one database connection and concurrency would cause "conn busy" errors
func (s *GroupService) createGroupMembersWithTx(
	apiCtx *apicontext.ApiContext,
	tx *gorm.DB,
	groupID string,
	params req.PostCreateGroupParams,
	createDTO dto.CreateGroupDTO,
	founderPubkey string, // operator public key (the group owner when creating a group)
) (map[string]*MemberWithKey, []dto.MemberItem, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	now := time.Now().UnixMilli()
	totalMembers := len(params.MemberGenkeyList)

	// 1. Collect the pubkeys of all members
	pubkeys := make([]string, 0, totalMembers)
	for _, memberGenkey := range params.MemberGenkeyList {
		pubkeys = append(pubkeys, memberGenkey.Pubkey)
	}

	// 2. Query the group counts of all members in batch (one database query, avoiding O(N) nested queries)
	groupCounts, err := s.groupMemberRepo.BatchCountGroupsByMembersWithTx(apiCtx, tx, pubkeys)
	if err != nil {
		logger.Debugf("%s createGroupMembersWithTx - Failed to batch count member groups: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, nil, err
	}

	// 3. Validate and build all member objects (done in one loop)
	members := make([]*modelGorm.GroupMember, 0, totalMembers)
	for _, memberGenkey := range params.MemberGenkeyList {
		// Validate the group count limit of each member
		memberGroupCount := groupCounts[memberGenkey.Pubkey]
		if memberGroupCount >= int64(constants.UserMaxGroupCount) {
			logger.Debugf("%s createGroupMembersWithTx - Member has reached max group limit, Pubkey: %s, Count: %d, Limit: %d",
				constants.LogPrefixService, logmask.Pubkey(memberGenkey.Pubkey), memberGroupCount, constants.UserMaxGroupCount)
			return nil, nil, xerror.UserGroupLimitExceeded
		}

		member := &modelGorm.GroupMember{
			GroupID:      groupID,
			MemberPubkey: memberGenkey.Pubkey,
			JoinVer:      createDTO.MemberVer,
			LeftVer:      nil,
			JoinedAt:     now,
			LeftAt:       nil,
			Alias:        nil,
		}
		members = append(members, member)
	}

	// 4. Batch insert the members (fields such as InsertedAt are filled in after the insert)
	logger.Debugf("%s createGroupMembersWithTx - start batch inserting members, total: %d, batch size: %d, join_ver: %d",
		constants.LogPrefixService, totalMembers, constants.BatchInsertSize, constants.InitialVersion)

	insertedMembers, err := s.batchInsertMembersSerially(apiCtx, tx, members)
	if err != nil {
		logger.Debugf("%s createGroupMembersWithTx - Failed to batch insert members: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, nil, err
	}

	// 5. Build the returned data structures (the correct InsertedAt is available only after the insert)
	groupMemberMap := make(map[string]*MemberWithKey, totalMembers)
	memberList := make([]dto.MemberItem, 0, totalMembers)

	// Build the encryptedKey map (for fast lookup)
	encryptedKeyMap := make(map[string]string, totalMembers)
	for _, memberGenkey := range params.MemberGenkeyList {
		encryptedKeyMap[memberGenkey.Pubkey] = memberGenkey.EncryptedKey
	}

	// Build groupMemberMap and memberList in one loop
	for _, member := range insertedMembers {
		// Build MemberWithKey (for pushes)
		groupMemberMap[member.MemberPubkey] = &MemberWithKey{
			Member:         member,
			EncryptedKey:   encryptedKeyMap[member.MemberPubkey], // the member's own encryptedKey
			OperatorPubkey: founderPubkey,                        // pubkey of the operator (the group owner when creating a group)
		}

		// Build MemberItem (for the response)
		memberList = append(memberList, dto.MemberItem{
			SortID: member.InsertedAt,
			Pubkey: member.MemberPubkey,
		})
	}

	logger.Debugf("%s createGroupMembersWithTx - members created, groupMemberMap: %d, memberList: %d",
		constants.LogPrefixService, len(groupMemberMap), len(memberList))

	return groupMemberMap, memberList, nil
}

// batchInsertMembersSerially inserts members in batch serially by chunk (used inside a transaction)
// Note: it must run serially inside a transaction, because the transaction shares one database connection
func (s *GroupService) batchInsertMembersSerially(apiCtx *apicontext.ApiContext, tx *gorm.DB, members []*modelGorm.GroupMember) ([]*modelGorm.GroupMember, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	totalMembers := len(members)
	batchSize := constants.BatchInsertSize

	// Calculate the number of batches needed
	batchCount := (totalMembers + batchSize - 1) / batchSize
	logger.Debugf("%s batchInsertMembersSerially - total members: %d, batch size: %d, batches: %d",
		constants.LogPrefixService, totalMembers, batchSize, batchCount)

	// Insert the batches serially
	for i := 0; i < batchCount; i++ {
		start := i * batchSize
		end := start + batchSize
		if end > totalMembers {
			end = totalMembers
		}

		batch := members[start:end]

		logger.Debugf("%s batchInsertMembersSerially - start inserting batch %d/%d, count: %d",
			constants.LogPrefixService, i+1, batchCount, len(batch))

		if err := s.groupMemberRepo.BatchCreateWithTx(apiCtx, tx, batch); err != nil {
			logger.Debugf("%s batchInsertMembersSerially - batch %d/%d insert failed: %v",
				constants.LogPrefixService, i+1, batchCount, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.DatabaseInsertError, fmt.Errorf("batchInsertMembersSerially - batch %d/%d insert failed: %w", i+1, batchCount, err))
		}

		logger.Debugf("%s batchInsertMembersSerially - batch %d/%d insert succeeded",
			constants.LogPrefixService, i+1, batchCount)
	}

	logger.Debugf("%s batchInsertMembersSerially - all batches inserted, total: %d",
		constants.LogPrefixService, totalMembers)
	return members, nil
}

// createGroupOwnerHistoryWithTx creates the group owner history record (using a transaction)
func (s *GroupService) createGroupOwnerHistoryWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, groupID string, founderPubkey string) error {
	history := &modelGorm.GroupOwnerHistory{
		GroupID:           groupID,
		Ver:               constants.InitialVersion,
		OwnerPubkey:       founderPubkey,
		ChangedFromPubkey: founderPubkey,
		TraceID:           apiCtx.GetTraceId(), // always use the GetTraceId() method
	}

	return s.groupOwnerRepo.CreateHistoryWithTx(apiCtx, tx, history)
}

// createGroupGenKeysWithTx creates the group generated key records (using a transaction)
func (s *GroupService) createGroupGenKeysWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, groupID string, params req.PostCreateGroupParams) error {
	for _, memberGenkey := range params.MemberGenkeyList {
		genKey := &modelGorm.GroupGenKey{
			TraceID:      apiCtx.GetTraceId(), // always use the GetTraceId() method
			GroupID:      groupID,
			Ver:          constants.InitialVersion,
			MemberPubkey: memberGenkey.Pubkey,
			EncryptedKey: memberGenkey.EncryptedKey,
		}

		if err := s.groupKeyRepo.CreateGenKeyWithTx(apiCtx, tx, genKey); err != nil {
			return err
		}
	}
	return nil
}

// createGroupMetadataWithTx creates the group metadata history record (using a transaction)
func (s *GroupService) createGroupMetadataWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, groupID string, params req.PostCreateGroupParams) (*modelGorm.GroupMetadataHistory, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	metadata := &modelGorm.GroupMetadataHistory{
		GroupID:                  groupID,
		Ver:                      constants.InitialVersion,
		NameEnc:                  params.Metadata.Name,
		PictureEnc:               params.Metadata.Picture,
		NoticeEnc:                params.Metadata.Notice,
		RequireReview:            params.Metadata.RequireReview,
		Disbanded:                false,
		MinAppVersion:            model.EnvConfig.Basic.GetMinAppVersion(),
		EncryptPubkeyForMetadata: params.Metadata.MetadataEncryptPubkey,
	}

	// Handle the BurnAfterRead field (serialized and stored only when non-empty)
	if params.Metadata.BurnAfterRead != nil {
		jsonBytes, err := json.Marshal(params.Metadata.BurnAfterRead)
		if err != nil {
			logger.Debugf("%s createGroupMetadataWithTx - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.RequestParamsError
		}
		metadata.BurnAfterRead = jsonBytes
	}

	return s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadata)
}

// createGroupClientGenKeyWithTx creates the group client generated key record (using a transaction)
// The founderPubkey parameter is the public key of the client that initiated the group creation request, persisted as ClientPubkey;
// the value comes from the caller's authentication / upstream logic and is not derived from the member list or metadata in params,
// so that even if the member list lacks the creator or has been tampered with, the client generated key is still bound correctly to the real creator.
func (s *GroupService) createGroupClientGenKeyWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, groupID string, founderPubkey string, params req.PostCreateGroupParams) error {
	// A record is created only when encryptedGenkeyWithClientKey is non-empty (never saved when the switch is on)
	if !s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) {
		return nil
	}

	// Get trace_id (a local variable is needed because the TraceID field is a pointer type)
	traceID := apiCtx.GetTraceId()

	clientGenKey := &modelGorm.GroupClientGenKey{
		GroupID:       groupID,
		Ver:           constants.InitialVersion,
		EncryptPubkey: founderPubkey,
		EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
		TraceID:       &traceID,
	}

	// When creating a group a plain insert is enough
	if err := tx.Create(clientGenKey).Error; err != nil {
		return err
	}

	return nil
}

// UpdateMetadata updates the group metadata
func (s *GroupService) UpdateMetadata(apiCtx *apicontext.ApiContext, groupID string, params req.PostUpdateMetadataParams, actorPubkey string) (res.PostUpdateMetadataResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s UpdateMetadata - start updating group metadata, GroupID: %s", constants.LogPrefixService, groupID)

	var response res.PostUpdateMetadataResponseData

	now := time.Now().UnixMilli()
	var newMetadataVer int64
	var currentGroup *modelGorm.Group
	var newNameEnc, newPictureEnc, newNoticeEnc, newEncryptPubkey string
	var requireReview, disbanded bool
	minAppVersion := model.EnvConfig.Basic.GetMinAppVersion()
	var burnAfterReadJSON datatypes.JSON

	var encryptedGenKeyWithClientKey string
	if params.EncryptedGenKeyWithClientKey != nil {
		encryptedGenKeyWithClientKey = *params.EncryptedGenKeyWithClientKey
	}

	// a deployment that has disabled joining without review does not allow disabling review, and does not accept, save or echo encryptedGenkeyWithClientKey
	// (when the switch is off checkNoReviewAllowed is always nil; acceptClientGenKey(k) == (k != ""), and the assignment below changes no value)
	if params.RequireReview != nil {
		if err := s.checkNoReviewAllowed(*params.RequireReview); err != nil {
			logger.Debugf("%s UpdateMetadata - this deployment has disabled no-review groups, rejecting requireReview=false", constants.LogPrefixService)
			return response, err
		}
	}
	if !s.acceptClientGenKey(encryptedGenKeyWithClientKey) {
		encryptedGenKeyWithClientKey = ""
	}

	// Business logic validation: encryptedGenkeyWithClientKey is required when review is disabled (validated only when the user explicitly passes requireReview)
	if params.RequireReview != nil && !*params.RequireReview && encryptedGenKeyWithClientKey == "" {
		logger.Debugf("%s UpdateMetadata - encryptedGenkeyWithClientKey is required when review is disabled", constants.LogPrefixService)
		return response, xerror.NewWithField(xerror.RequestParamsError.Code, "encryptedGenkeyWithClientKey", "required when requireReview is false")
	}

	// Run all database operations and the Nostr event sending in a transaction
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

		if !s.isGroupOwnerOrAdmin(&lockedGroup, actorPubkey) {
			logger.Debugf("%s UpdateMetadata - insufficient permissions, GroupID: %s, ActorPubkey: %s", constants.LogPrefixService, groupID, logmask.Pubkey(actorPubkey))
			return xerror.PermissionDenied
		}

		mismatchVersions := map[string]int64{}
		if params.VersionNumber.MemberVer != lockedGroup.MemberVer {
			mismatchVersions[constants.VersionFieldMember] = lockedGroup.MemberVer
		}
		if params.VersionNumber.GenKeyVer != lockedGroup.GenkeyVer {
			mismatchVersions[constants.VersionFieldGenkey] = lockedGroup.GenkeyVer
		}
		if params.VersionNumber.MetadataVer != lockedGroup.MetadataVer {
			mismatchVersions[constants.VersionFieldMetadata] = lockedGroup.MetadataVer
		}
		if len(mismatchVersions) > 0 {
			logger.Debugf("%s UpdateMetadata - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		currentGroup = &lockedGroup
		newMetadataVer = currentGroup.MetadataVer + 1

		// Get the latest metadata (inside the transaction to ensure consistency and avoid data loss from concurrent writes)
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s UpdateMetadata - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.WithCause(xerror.DatabaseError, fmt.Errorf("UpdateMetadata - failed to get the latest metadata: %w", err))
		}

		// Inherit the field values from the latest metadata
		if latestMetadata != nil {
			newNameEnc = latestMetadata.NameEnc
			newPictureEnc = latestMetadata.PictureEnc
			newNoticeEnc = latestMetadata.NoticeEnc
			newEncryptPubkey = latestMetadata.EncryptPubkeyForMetadata
			requireReview = latestMetadata.RequireReview
			disbanded = latestMetadata.Disbanded
			minAppVersion = latestMetadata.MinAppVersion
			if latestMetadata.BurnAfterRead != nil {
				burnAfterReadJSON = latestMetadata.BurnAfterRead
			}
		}

		// Overwrite the fields passed by the user
		if params.Name != nil {
			newNameEnc = *params.Name
		}
		if params.Picture != nil {
			newPictureEnc = *params.Picture
		}
		if params.Notice != nil {
			newNoticeEnc = *params.Notice
		}
		if params.MetadataEncryptPubkey != nil {
			newEncryptPubkey = *params.MetadataEncryptPubkey
		}
		if params.BurnAfterRead != nil {
			jsonBytes, err := json.Marshal(params.BurnAfterRead)
			if err != nil {
				logger.Debugf("%s UpdateMetadata - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
				return xerror.RequestParamsError
			}
			burnAfterReadJSON = datatypes.JSON(jsonBytes)
		}
		if params.RequireReview != nil {
			requireReview = *params.RequireReview
		}

		// Update metadata_ver and require_review of the Groups table (updated_at is updated automatically by the GORM callback)
		if err := s.groupRepo.UpdateMetadataVerWithTx(apiCtx, tx, groupID, newMetadataVer); err != nil {
			logger.Debugf("%s UpdateMetadata - failed to update the groups table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.1.1 Update the require_review field of the Groups table (only when the user explicitly passes requireReview)
		if params.RequireReview != nil {
			if err := tx.Model(&modelGorm.Group{}).Where("group_id = ?", groupID).Update("require_review", requireReview).Error; err != nil {
				logger.Debugf("%s UpdateMetadata - failed to update require_review of the groups table: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 3.2 Insert a new record into the GroupMetadataHistory table
		newMetadata := &modelGorm.GroupMetadataHistory{
			GroupID:                  groupID,
			Ver:                      newMetadataVer,
			NameEnc:                  newNameEnc,
			PictureEnc:               newPictureEnc,
			NoticeEnc:                newNoticeEnc,
			RequireReview:            requireReview,
			Disbanded:                disbanded,
			MinAppVersion:            minAppVersion,
			EncryptPubkeyForMetadata: newEncryptPubkey,
			BurnAfterRead:            burnAfterReadJSON,
			InsertedAt:               now,
		}
		if _, err := s.groupMetadataRepo.CreateWithTx(apiCtx, tx, newMetadata); err != nil {
			logger.Debugf("%s UpdateMetadata - failed to insert metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.3 Handle the group_client_gen_keys table (only when the user explicitly passes requireReview)
		if params.RequireReview != nil {
			if !requireReview {
				// Disable review: save / update the group_client_gen_keys record
				traceID := apiCtx.GetTraceId()
				clientGenKey := &modelGorm.GroupClientGenKey{
					GroupID:       groupID,
					Ver:           currentGroup.GenkeyVer, // use the current genkey version
					EncryptPubkey: actorPubkey,
					EncryptedKey:  encryptedGenKeyWithClientKey,
					TraceID:       &traceID,
				}
				if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
					logger.Debugf("%s UpdateMetadata - failed to save ClientGenKey: %v", constants.LogPrefixService, log.SafeErr(err))
					return err
				}
				logger.Debugf("%s UpdateMetadata - ClientGenKey saved, GroupID: %s", constants.LogPrefixService, groupID)
			} else {
				// Enable review: delete all records of this group in the group_client_gen_keys table
				if err := s.groupKeyRepo.DeleteClientGenKeysByGroupIDWithTx(apiCtx, tx, groupID); err != nil {
					logger.Debugf("%s UpdateMetadata - failed to delete ClientGenKeys: %v", constants.LogPrefixService, log.SafeErr(err))
					return err
				}
				logger.Debugf("%s UpdateMetadata - ClientGenKeys deleted, GroupID: %s", constants.LogPrefixService, groupID)
			}
		}

		// 3.4 Insert a new record into the GroupChangeLog table (Ver increments automatically)
		if err := s.createMetadataChangeLogWithTx(apiCtx, tx, currentGroup, actorPubkey); err != nil {
			logger.Debugf("%s UpdateMetadata - failed to insert change log: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.5 Store and send the Nostr event in the transaction
		if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s UpdateMetadata - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.6 Send Switchboard push notifications (inside the transaction)
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s UpdateMetadata - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Parse burnAfterRead for the push
		var burnAfterReadDTO *dto.BurnAfterReadDTO
		if len(burnAfterReadJSON) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(burnAfterReadJSON, &bar); err == nil {
				burnAfterReadDTO = &dto.BurnAfterReadDTO{Type: bar.Type, TTL: bar.TTL}
			}
		}

		// Build the message (UpdateMetadata needs no genkey, so there is no need to prepare the MemberWithKey map)
		// Build the targetPubkeys map of all members (the UpdateMetadata notification contains no genkey)
		targetPubkeys := make(map[string]*MemberWithKey, len(groupMembers))
		for _, member := range groupMembers {
			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   "", // UpdateMetadata needs no genkey
				OperatorPubkey: actorPubkey,
			}
		}

		// Build the message
		message := dto.Message[dto.UpdateMetadataOperationData]{
			Action: constants.ActionUpdateMetadata,
			Data: dto.UpdateMetadataOperationData{
				GroupID: groupID,
				VersionNumber: dto.VersionNumber{
					MemberVer:   currentGroup.MemberVer,
					GenkeyVer:   currentGroup.GenkeyVer,
					MetadataVer: newMetadataVer,
				},
				Metadata: dto.GroupMetadata{
					EncryptedMetadata: [][]string{
						{constants.MetadataFieldName, newNameEnc},
						{constants.MetadataFieldPicture, newPictureEnc},
						{constants.MetadataFieldNotice, newNoticeEnc},
					},
					RequireReview:                requireReview,
					Disbanded:                    disbanded,
					Version:                      minAppVersion,
					MetadataEncryptPubkey:        newEncryptPubkey,
					CreatedAt:                    now / 1000,
					BurnAfterRead:                burnAfterReadDTO,
					EncryptedGenKeyWithClientKey: encryptedGenKeyWithClientKey,
				},
			},
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)

		return nil
	})
	if err != nil {
		logger.Debugf("%s UpdateMetadata - transaction failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// 4. Build the response
	// Parse burnAfterRead for the response
	var burnAfterReadResp *res.BurnAfterReadResponse
	if len(burnAfterReadJSON) > 0 {
		var bar req.BurnAfterRead
		if err := json.Unmarshal(burnAfterReadJSON, &bar); err == nil {
			burnAfterReadResp = &res.BurnAfterReadResponse{Type: bar.Type, TTL: bar.TTL}
		}
	}

	response = res.PostUpdateMetadataResponseData{
		GroupID: groupID,
		VersionNumber: res.UpdateMetadataVersionNumber{
			MemberVer:   currentGroup.MemberVer,
			GenkeyVer:   currentGroup.GenkeyVer,
			MetadataVer: newMetadataVer,
		},
		Metadata: res.GroupMetadataResponse{
			EncryptedMetadata: [][]string{
				{constants.MetadataFieldName, newNameEnc},
				{constants.MetadataFieldPicture, newPictureEnc},
				{constants.MetadataFieldNotice, newNoticeEnc},
			},
			RequireReview:                requireReview,
			Disbanded:                    disbanded,
			Version:                      minAppVersion,
			MetadataEncryptPubkey:        newEncryptPubkey,
			CreatedAt:                    now / 1000, // convert from milliseconds to a second timestamp
			BurnAfterRead:                burnAfterReadResp,
			EncryptedGenKeyWithClientKey: encryptedGenKeyWithClientKey,
		},
	}

	logger.Debugf("%s UpdateMetadata - group metadata updated, GroupID: %s, MetadataVer: %d, RequireReview: %v", constants.LogPrefixService, groupID, newMetadataVer, requireReview)

	return response, nil
}

// createMetadataChangeLogWithTx creates the metadata change log record (using a transaction)
// Creates only one record, for the metadata version change
func (s *GroupService) createMetadataChangeLogWithTx(apiCtx *apicontext.ApiContext, tx *gorm.DB, group *modelGorm.Group, actorPubkey string) error {
	subCtx := apiCtx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	tableName := s.changeLogRepo.GetChangeLogTableName(group.GroupID)

	// The UpdateMetadata operation changes only the metadata version
	changeInfos := GetChangedVersions(constants.ActionUpdateMetadata, group)

	changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
	payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionUpdateMetadata}))

	for _, changeInfo := range changeInfos {
		changeLogs = append(changeLogs, modelGorm.GroupChangeLog{
			TraceID:     apiCtx.GetTraceId(),
			GroupID:     group.GroupID,
			Ver:         changeInfo.NewVer,
			ChangeType:  changeInfo.ChangeType,
			ActorPubkey: actorPubkey,
			Payload:     payload,
		})
	}

	logger.Debugf("%s createMetadataChangeLogWithTx - GroupID: %s, create %d change logs",
		constants.LogPrefixService, group.GroupID, len(changeLogs))

	// Batch insert (usually only 1 metadata record)
	return s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs)
}

// sendNostrEventList stores the events in the Relay DB within the transaction and broadcasts them to Redis
func (s *GroupService) sendNostrEventList(apiCtx *apicontext.ApiContext, tx *gorm.DB, eventList []string, groupID string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Check whether there are events to send
	if len(eventList) == 0 {
		logger.Debugf("%s sendNostrEventList - no events to process, GroupID: %s", constants.LogPrefixService, groupID)
		return nil
	}

	logger.Debugf("%s sendNostrEventList - processing %d Nostr events in the transaction, GroupID: %s",
		constants.LogPrefixService, len(eventList), groupID)

	// 0. Check the client events (off: no check; report: log only; enforce: reject the whole list, the transaction is rolled back)
	if err := s.checkClientEventList(apiCtx, tx, eventList, groupID); err != nil {
		return err
	}
	return s.storeNostrEventList(apiCtx, tx, eventList, groupID)
}

// storeNostrEventList stores and broadcasts an eventList that checkClientEventList has already checked in this request
// (sendNostrEventList does both; create runs its rate check between the two steps).
func (s *GroupService) storeNostrEventList(apiCtx *apicontext.ApiContext, tx *gorm.DB, eventList []string, groupID string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	if len(eventList) == 0 {
		return nil
	}

	// 1. Store the events in the Relay DB first (if an event store is configured)
	if s.eventStore != nil {
		// Parse the event strings into event objects
		events, err := ParseNostrEventsFromStrings(eventList)
		if err != nil {
			logger.Debugf("%s sendNostrEventList - failed to parse event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Store the events in the database and broadcast within the transaction (one integrated operation)
		err = s.eventStore.StoreAndBroadcastEvents(apiCtx, tx, events)
		if err != nil {
			logger.Debugf("%s sendNostrEventList - failed to store and broadcast events: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		logger.Debugf("%s sendNostrEventList - stored and broadcast %d events, GroupID: %s",
			constants.LogPrefixService, len(events), groupID)
	} else {
		// If there is no event store, only broadcast to Redis
		if s.eventBroadcaster != nil {
			s.eventBroadcaster.ScheduleBroadcastEventList(apiCtx, eventList)
			logger.Debugf("%s sendNostrEventList - broadcast %d events to Redis only, GroupID: %s",
				constants.LogPrefixService, len(eventList), groupID)
		} else {
			logger.Warnf("%s sendNostrEventList - neither the event store nor the broadcaster is available, GroupID: %s", constants.LogPrefixService, groupID)
		}
	}

	return nil
}

// buildGenkeyForResponse builds the genkey used in the response (prefers the key of the creator / operator)
func buildGenkeyForResponse(memberGenkeyList []req.EncryptedKey, preferredPubkey string) *res.GenkeyResponse {
	// Prefer the key of the specified public key
	for _, member := range memberGenkeyList {
		if member.Pubkey == preferredPubkey {
			return &res.GenkeyResponse{
				EncryptedKey:  member.EncryptedKey,
				EncryptPubkey: preferredPubkey,
			}
		}
	}

	// If the specified public key is not in the list, use the first member
	if len(memberGenkeyList) > 0 {
		return &res.GenkeyResponse{
			EncryptedKey:  memberGenkeyList[0].EncryptedKey,
			EncryptPubkey: memberGenkeyList[0].Pubkey,
		}
	}

	return nil
}

// mustMarshal is a helper: serializes data to JSON and panics on failure (for scenarios that must succeed)
func mustMarshal(v interface{}) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("failed to marshal data: %v", err))
	}
	return data
}

// GetJoinRequests gets the join request list (group owner / admins)
func (s *GroupService) GetJoinRequests(apiCtx *apicontext.ApiContext, groupID string, params *req.GetJoinRequestsParams) (res.GetJoinRequestsResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Get the pubkey in the request header
	pubkey := apiCtx.GetPubkey()

	page := params.GetPage()
	pageSize := params.GetPageSize()

	logger.Debugf("%s GetJoinRequests - get join request list, GroupID: %s, Pubkey: %s, Page: %d, PageSize: %d",
		constants.LogPrefixService, groupID, logmask.Pubkey(pubkey), page, pageSize)

	var response res.GetJoinRequestsResponseData

	// 1. Check whether the group exists
	group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s GetJoinRequests - failed to query group: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.GroupNotFound
	}

	// 2. Check permissions: must be the group owner or an admin
	isOwner := group.OwnerPubkey == pubkey
	isAdmin := false
	if !isOwner {
		// Check whether the user is an admin
		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err == nil {
			for _, admin := range adminList {
				if admin == pubkey {
					isAdmin = true
					break
				}
			}
		}
	}

	if !isOwner && !isAdmin {
		logger.Debugf("%s GetJoinRequests - insufficient permissions, GroupID: %s, Pubkey: %s", constants.LogPrefixService, groupID, logmask.Pubkey(pubkey))
		return response, xerror.PermissionDenied
	}

	// 3. Query the join request list
	requests, err := s.groupJoinRepo.GetJoinRequestsByGroupID(apiCtx, groupID, page, pageSize)
	if err != nil {
		logger.Debugf("%s GetJoinRequests - failed to query join request list: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.WithCause(xerror.DatabaseQueryError, fmt.Errorf("GetJoinRequests - failed to query join request list: %w", err))
	}

	// 4. Determine whether there is more data
	hasMore := len(requests) > pageSize
	if hasMore {
		requests = requests[:pageSize] // cut to the specified number
	}

	// 5. Build the response
	list := make([]res.JoinRequestItem, len(requests))
	for i, r := range requests {
		list[i] = res.JoinRequestItem{
			GroupID:         r.GroupID,
			ApplicantPubkey: r.ApplicantPubkey,
			SharedPubkey:    r.SharedPubkey,
			ApplicationAt:   r.ApplicationAt,
		}
	}

	response = res.GetJoinRequestsResponseData{
		Page:     page,
		PageSize: pageSize,
		HasMore:  hasMore,
		List:     list,
	}

	logger.Debugf("%s GetJoinRequests - got join request list, GroupID: %s, Count: %d, HasMore: %v",
		constants.LogPrefixService, groupID, len(list), hasMore)

	return response, nil
}

func (s *GroupService) isGroupOwnerOrAdmin(group *modelGorm.Group, pubkey string) bool {
	if group == nil || pubkey == "" {
		return false
	}

	if group.OwnerPubkey == pubkey {
		return true
	}

	if len(group.AdminList) == 0 {
		return false
	}

	var adminList []string
	if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
		return false
	}

	for _, admin := range adminList {
		if admin == pubkey {
			return true
		}
	}

	return false
}

// expirePendingTransferForMember: when a member leaves the group, marks the pending transfer requests in this group whose transferee is this member as expired
func (s *GroupService) expirePendingTransferForMember(apiCtx *apicontext.ApiContext, groupID string, memberPubkeys []string) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	transfers, err := s.groupOwnerRepo.GetPendingTransfersByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Warnf("%s expirePendingTransferForMember - failed to query pending transfers: %v", constants.LogPrefixService, log.SafeErr(err))
		return
	}

	// Build the set of members who left the group
	leftSet := make(map[string]struct{}, len(memberPubkeys))
	for _, pk := range memberPubkeys {
		leftSet[pk] = struct{}{}
	}

	for _, transfer := range transfers {
		if _, ok := leftSet[transfer.ToOwnerPubkey]; !ok {
			continue
		}

		// Update to expired in the transaction
		updateTransfer := &modelGorm.GroupOwnerTransfer{
			TransferID: transfer.TransferID,
			Status:     constants.TransferStatusExpired,
		}
		var updated bool
		err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
			var txErr error
			updated, txErr = s.groupOwnerRepo.UpdatePendingTransferStatusWithTx(apiCtx, tx, updateTransfer)
			return txErr
		})
		if err != nil {
			logger.Warnf("%s expirePendingTransferForMember - failed to expire transfer | TransferID: %s | Error: %v",
				constants.LogPrefixService, transfer.TransferID, log.SafeErr(err))
			continue
		}
		if !updated {
			logger.Debugf("%s expirePendingTransferForMember - transfer already handled, skipping | TransferID: %s",
				constants.LogPrefixService, transfer.TransferID)
			continue
		}
		logger.Infof("%s expirePendingTransferForMember - transfer expired | GroupID: %s | TransferID: %s | ToOwner: %s",
			constants.LogPrefixService, groupID, transfer.TransferID, logmask.Pubkey(transfer.ToOwnerPubkey))

		var expiresAt int64
		var expiresAtStr string
		if transfer.ExpiresAt != nil {
			expiresAt = *transfer.ExpiresAt
			expiresAtStr = strconv.FormatInt(expiresAt, 10)
		}
		now := time.Now().UnixMilli()

		// 1. Update the group_notices status to expired
		if s.groupNoticeService != nil {
			if err := s.groupNoticeService.UpdateOwnerTransferNoticeStatus(apiCtx, transfer.TransferID, constants.GroupNoticeStatusExpired, now); err != nil {
				logger.Warnf("%s expirePendingTransferForMember - failed to update notice status | TransferID: %s | Error: %v",
					constants.LogPrefixService, transfer.TransferID, log.SafeErr(err))
			}
		}

		// 2. Push the expiry notification to both parties over WebSocket
		notificationData := dto.OwnerTransferApplyMessage{
			Action: constants.ActionApplyOwner,
			Data: []dto.OwnerTransferApplyItem{
				{
					GroupID:      groupID,
					ApplyID:      transfer.TransferID,
					TargetPubkey: transfer.ToOwnerPubkey,
					ExpiredAt:    expiresAt,
					Status:       constants.TransferStatusExpired,
				},
			},
		}
		jsonData, err := json.Marshal(notificationData)
		if err != nil {
			logger.Warnf("%s expirePendingTransferForMember - failed to serialize notification: %v", constants.LogPrefixService, log.SafeErr(err))
			continue
		}
		if s.switchboardClient != nil {
			targets := []string{transfer.FromOwnerPubkey, transfer.ToOwnerPubkey}
			if err := s.switchboardClient.SendForward(apiCtx, targets, jsonData); err != nil {
				logger.Warnf("%s expirePendingTransferForMember - WebSocket push failed | TargetCount: %d | Error: %v",
					constants.LogPrefixService, len(targets), log.SafeErr(err))
			}
		}

		// 3. Push to the original group owner through the push server
		if err := pushserver.PushGroupMessage(s.config, pushserver.PushGroupMessageParams{
			RecipientPubkey: transfer.FromOwnerPubkey,
			SenderPubkey:    "",
			NotificationKey: constants.GroupTransferExpiredKey,
			GroupInfo: pushserver.GroupInfo{
				GroupID:      groupID,
				ApplyID:      transfer.TransferID,
				ExpiredAt:    expiresAtStr,
				Status:       constants.TransferStatusExpired,
				TargetPubkey: transfer.ToOwnerPubkey,
			},
		}); err != nil {
			logger.Warnf("%s expirePendingTransferForMember - push server request failed | TransferID: %s | Error: %v",
				constants.LogPrefixService, transfer.TransferID, log.SafeErr(err))
		}
	}
}

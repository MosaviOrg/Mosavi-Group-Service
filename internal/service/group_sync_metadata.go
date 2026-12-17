package service

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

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

// GroupSyncMetadataService is the group data synchronization service
// Responsible for paged pulling, differential updates and so on of group data
type GroupSyncMetadataService struct {
	groupKeyRepo      *repo.GroupKeyRepo
	groupMetadataRepo *repo.GroupMetadataRepo
	groupMemberRepo   *repo.GroupMemberRepo
	groupRepo         *repo.GroupRepo
	redis             *infra.Redis
	// When memberCheckDisabled is true, the caller is not validated as a group member (emergency fallback, default false)
	memberCheckDisabled bool
}

// NewGroupSyncMetadataService creates a group data synchronization service instance
func NewGroupSyncMetadataService(
	cfg model.Env,
	groupKeyRepo *repo.GroupKeyRepo,
	groupMetadataRepo *repo.GroupMetadataRepo,
	groupMemberRepo *repo.GroupMemberRepo,
	groupRepo *repo.GroupRepo,
	redis *infra.Redis,
) *GroupSyncMetadataService {
	return &GroupSyncMetadataService{
		groupKeyRepo:        groupKeyRepo,
		groupMetadataRepo:   groupMetadataRepo,
		groupMemberRepo:     groupMemberRepo,
		groupRepo:           groupRepo,
		redis:               redis,
		memberCheckDisabled: cfg.Basic.GroupSyncMemberCheckDisabled,
	}
}

// GetMetadataList gets the group metadata list (paging and differential updates supported)
func (s *GroupSyncMetadataService) GetMetadataList(apiCtx *apicontext.ApiContext, params req.PostMetadataListParams) (*res.MetadataListResponse, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s GetMetadataList - start querying group metadata, RequestID: %s", constants.LogPrefixService, params.RequestID)

	userPubkey := apiCtx.GetPubkey()
	if userPubkey == "" {
		logger.Debugf("%s GetMetadataList - user public key is empty", constants.LogPrefixService)
		return nil, xerror.RequestParamsError
	}

	// Get the batch snapshot from Redis (may not exist)
	batchesSnapshot, err := s.redis.GetMetadataBatches(params.RequestID)
	if err != nil {
		logger.Debugf("%s GetMetadataList - no cached data in Redis: %v", constants.LogPrefixService, log.SafeErr(err))
	}

	metadataList := make([]res.PostCreateGroupResponseData, 0)
	var nextIndex *string

	// Determine whether there is a cache and whether it is valid
	hasCachedBatches := batchesSnapshot != nil && len(batchesSnapshot.Batches) > 0
	// Determine whether it is a paged request (has an index and it is not empty)
	hasIndexParam := params.Index != nil && *params.Index != ""

	// Determine whether it is a first request or a paged request, or whether to use an existing cache
	if hasIndexParam || hasCachedBatches {
		// Paged request or using the existing cache
		if batchesSnapshot == nil {
			logger.Debugf("%s GetMetadataList - paged request but the cache has expired", constants.LogPrefixService)
			return nil, xerror.QuerySessionExpiredError
		}

		// Determine the batch index
		var batchIndex int
		if hasIndexParam {
			// Has an index: paged request
			parsedIndex, err := infra.ParseBatchIndex(*params.Index)
			if err != nil {
				logger.Debugf("%s GetMetadataList - failed to parse the batch index: %v", constants.LogPrefixService, log.SafeErr(err))
				return nil, xerror.RequestParamsError
			}
			batchIndex = parsedIndex
		} else {
			// No index but a cache exists: use the first batch of the cache
			batchIndex = 0
			logger.Debugf("%s GetMetadataList - found an existing cache (possibly from genkey/list), using it directly, total batches: %d",
				constants.LogPrefixService, len(batchesSnapshot.Batches))
		}

		// Validate the public key
		if batchesSnapshot.Pubkey != userPubkey {
			logger.Debugf("%s GetMetadataList - public key does not match, Expected: %s, Got: %s",
				constants.LogPrefixService, logmask.Pubkey(batchesSnapshot.Pubkey), logmask.Pubkey(userPubkey))
			return nil, xerror.RequestParamsError
		}

		// Validate the batch index
		if batchIndex >= len(batchesSnapshot.Batches) {
			logger.Debugf("%s GetMetadataList - batch index out of range, Index: %d, Total: %d",
				constants.LogPrefixService, batchIndex, len(batchesSnapshot.Batches))
			return nil, xerror.RequestParamsError
		}

		// Extend the TTL asynchronously
		go func() {
			ttl := time.Duration(constants.GenkeySnapshotTTL) * time.Second
			if err := s.redis.ExtendMetadataBatchesTTL(params.RequestID, ttl); err != nil {
				logger.Warnf("%s GetMetadataList - failed to extend the batch snapshot TTL: %v", constants.LogPrefixService, log.SafeErr(err))
			}
		}()

		// Run the batch query
		batchInfo := batchesSnapshot.Batches[batchIndex]
		metadataList, err = s.executeBatchQuery(apiCtx, batchInfo, userPubkey)
		if err != nil {
			logger.Debugf("%s GetMetadataList - batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetMetadataList - batch query failed: %w", err))
		}

		// Calculate the next batch index
		if batchIndex+1 < len(batchesSnapshot.Batches) {
			nextIndexStr := infra.CalculateBatchIndex(batchIndex + 1)
			nextIndex = &nextIndexStr
		}

		logger.Debugf("%s GetMetadataList - batch query finished, BatchIndex: %d, GroupCount: %d, ResultCount: %d",
			constants.LogPrefixService, batchIndex, len(batchInfo.GroupIDs), len(metadataList))
	} else {
		// First request: build the version ranges of the incremental query and generate the batch snapshot
		groupVersions := make([]infra.GroupVersionInfo, len(params.GroupList))
		clientGroupIDs := make([]string, len(params.GroupList))
		for i, group := range params.GroupList {
			groupVersions[i] = infra.GroupVersionInfo{
				GroupID: group.GroupID,
				VersionNumber: infra.VersionNumber{
					MemberVer:   group.VersionNumber.MemberVer,
					GenkeyVer:   group.VersionNumber.GenkeyVer,
					MetadataVer: group.VersionNumber.MetadataVer,
				},
			}
			clientGroupIDs[i] = group.GroupID
		}

		// If the user participates in no group, return an empty result directly
		if len(clientGroupIDs) == 0 {
			logger.Debugf("%s GetMetadataList - the user is in no group, returning an empty result", constants.LogPrefixService)
			return &res.MetadataListResponse{
				Index:        nil,
				MetadataList: []res.PostCreateGroupResponseData{},
			}, nil
		}

		// Get the latest version of each group and build the version ranges
		// Note: metadata/list only handles the groups sent by the client and does not look for new groups
		versionRanges, err := s.buildVersionRanges(apiCtx, groupVersions, []string{})
		if err != nil {
			logger.Debugf("%s GetMetadataList - failed to build version ranges: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetMetadataList - failed to build version ranges: %w", err))
		}

		// Generate the incremental batches and cache them
		batchesSnapshot, err = s.createAndCacheIncrementalBatches(
			apiCtx,
			params.RequestID,
			constants.RedisMetadataSnapshotPrefix,
			userPubkey,
			versionRanges,
		)
		if err != nil {
			logger.Debugf("%s GetMetadataList - failed to generate the incremental batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetMetadataList - failed to generate the incremental batch snapshot: %w", err))
		}

		// Run the query of the first batch (batchIndex = 0)
		if len(batchesSnapshot.Batches) > 0 {
			// Collect the groupIDs from all batches and de-duplicate them
			groupIDMap := make(map[string]bool)
			for _, batch := range batchesSnapshot.Batches {
				for _, groupID := range batch.GroupIDs {
					groupIDMap[groupID] = true
				}
			}

			// Convert to a slice and sort
			allGroupIDs := make([]string, 0, len(groupIDMap))
			for groupID := range groupIDMap {
				allGroupIDs = append(allGroupIDs, groupID)
			}
			sort.Strings(allGroupIDs) // sort to keep the processing order stable

			// If there are groupIDs, run the query
			if len(allGroupIDs) > 0 {
				// Create a temporary batch info containing all de-duplicated groupIDs
				tempBatch := infra.BatchInfo{
					BatchIndex:     0,
					BatchType:      constants.BatchTypeSmall,
					GroupIDs:       allGroupIDs,
					EstimatedCount: len(allGroupIDs),
					VersionRanges:  batchesSnapshot.Batches[0].VersionRanges, // use the version ranges of the first batch
				}

				metadataList, err = s.executeBatchQuery(apiCtx, tempBatch, userPubkey)
				if err != nil {
					logger.Debugf("%s GetMetadataList - batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
					return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetMetadataList - batch query failed: %w", err))
				}
			}
		} else {
			// No batches, return an empty result
			metadataList = []res.PostCreateGroupResponseData{}
		}

		logger.Debugf("%s GetMetadataList - first query finished, client groups: %d, batches: %d, current page: %d",
			constants.LogPrefixService, len(clientGroupIDs), len(batchesSnapshot.Batches), len(metadataList))
	}

	logger.Debugf("%s GetMetadataList - query succeeded, RequestID: %s, returned: %d",
		constants.LogPrefixService, params.RequestID, len(metadataList))

	return &res.MetadataListResponse{
		Index:        nextIndex,
		MetadataList: metadataList,
	}, nil
}

// buildVersionRanges builds the version range map
func (s *GroupSyncMetadataService) buildVersionRanges(apiCtx *apicontext.ApiContext, groupVersions []infra.GroupVersionInfo, newGroupIDs []string) (map[string]infra.VersionRange, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s buildVersionRanges - build version ranges, GroupVersions: %d, NewGroups: %d", constants.LogPrefixService, len(groupVersions), len(newGroupIDs))

	versionRanges := make(map[string]infra.VersionRange)

	// 1. Collect all group IDs that need to be queried
	allGroupIDs := make([]string, 0, len(groupVersions)+len(newGroupIDs))
	for _, gv := range groupVersions {
		allGroupIDs = append(allGroupIDs, gv.GroupID)
	}
	allGroupIDs = append(allGroupIDs, newGroupIDs...)

	if len(allGroupIDs) == 0 {
		logger.Debugf("%s buildVersionRanges - no groups to query", constants.LogPrefixService)
		return versionRanges, nil
	}

	// 2. Query the latest information of all groups in batch
	groupInfoMap, err := s.groupRepo.BatchGetByGroupIDs(apiCtx, allGroupIDs)
	if err != nil {
		logger.Debugf("%s buildVersionRanges - failed to batch query group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 3. Build version ranges for the groups the client knows
	for _, gv := range groupVersions {
		groupInfo := groupInfoMap[gv.GroupID]
		if groupInfo == nil {
			logger.Debugf("%s buildVersionRanges - group does not exist: %s", constants.LogPrefixService, gv.GroupID)
			continue
		}

		// FromVer = client version, ToVer = latest server version
		if int64(gv.VersionNumber.MetadataVer) < groupInfo.MetadataVer {
			versionRanges[gv.GroupID] = infra.VersionRange{
				GroupID: gv.GroupID,
				FromVer: int(gv.VersionNumber.MetadataVer), // client version
				ToVer:   int(groupInfo.MetadataVer),        // latest server version
			}
		}
	}

	// 4. Build version ranges for new groups (from 0 to the latest version)
	for _, groupID := range newGroupIDs {
		groupInfo := groupInfoMap[groupID]
		if groupInfo == nil {
			logger.Debugf("%s buildVersionRanges - new group does not exist: %s", constants.LogPrefixService, groupID)
			continue
		}

		if groupInfo.MetadataVer > 0 {
			versionRanges[groupID] = infra.VersionRange{
				GroupID: groupID,
				FromVer: 0,                          // new groups start from 0
				ToVer:   int(groupInfo.MetadataVer), // latest server version
			}
		}
	}

	logger.Debugf("%s buildVersionRanges - build finished, version ranges: %d", constants.LogPrefixService, len(versionRanges))
	return versionRanges, nil
}

// buildMetadataVersionRanges builds the Metadata version range map (based on metadataVer)
// Called by the genkey service, to cache the metadata batch snapshot in advance
func (s *GroupSyncMetadataService) buildMetadataVersionRanges(apiCtx *apicontext.ApiContext, groupVersions []infra.GroupVersionInfo, newGroupIDs []string) (map[string]infra.VersionRange, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s buildMetadataVersionRanges - build Metadata version ranges, client groups: %d, new groups: %d", constants.LogPrefixService, len(groupVersions), len(newGroupIDs))

	versionRanges := make(map[string]infra.VersionRange)

	// Collect all group IDs that need to be queried
	allGroupIDs := make([]string, 0, len(groupVersions)+len(newGroupIDs))
	for _, groupVersion := range groupVersions {
		allGroupIDs = append(allGroupIDs, groupVersion.GroupID)
	}
	allGroupIDs = append(allGroupIDs, newGroupIDs...)

	// Get the information of all groups in batch
	groupMap, err := s.groupRepo.BatchGetByGroupIDs(apiCtx, allGroupIDs)
	if err != nil {
		logger.Debugf("%s buildMetadataVersionRanges - failed to batch get group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 1. Handle the groups sent by the client (incremental query)
	for _, groupVersion := range groupVersions {
		group, exists := groupMap[groupVersion.GroupID]
		if !exists || group == nil {
			logger.Debugf("%s buildMetadataVersionRanges - group does not exist, GroupID: %s", constants.LogPrefixService, groupVersion.GroupID)
			continue
		}

		latestVersion := int(group.MetadataVer)

		// If the server has a newer version, add it to the version ranges
		if latestVersion > int(groupVersion.VersionNumber.MetadataVer) {
			versionRanges[groupVersion.GroupID] = infra.VersionRange{
				GroupID: groupVersion.GroupID,
				FromVer: int(groupVersion.VersionNumber.MetadataVer), // the client's current version
				ToVer:   latestVersion,                               // latest server version
			}
		}
	}

	// 2. Handle the new groups (full query: starting from 0)
	for _, groupID := range newGroupIDs {
		group, exists := groupMap[groupID]
		if !exists || group == nil {
			logger.Debugf("%s buildMetadataVersionRanges - new group does not exist, GroupID: %s", constants.LogPrefixService, groupID)
			continue
		}

		latestVersion := int(group.MetadataVer)

		// New group: from version 1 to the latest version (FromVer is an exclusive lower bound)
		if latestVersion > 0 {
			versionRanges[groupID] = infra.VersionRange{
				GroupID: groupID,
				FromVer: 0,             // the start version is set to 0 (exclusive), so the actual delivery starts from version 1
				ToVer:   latestVersion, // up to the latest version (inclusive)
			}
		}
	}

	logger.Debugf("%s buildMetadataVersionRanges - version ranges built, groups to update: %d", constants.LogPrefixService, len(versionRanges))
	return versionRanges, nil
}

// createAndCacheIncrementalBatches creates incremental batches based on version ranges and caches them in Redis
func (s *GroupSyncMetadataService) createAndCacheIncrementalBatches(
	apiCtx *apicontext.ApiContext,
	requestID, snapshotPrefix, userPubkey string,
	versionRanges map[string]infra.VersionRange,
) (*infra.BatchesSnapshot, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s createAndCacheIncrementalBatches - start generating the incremental batch snapshot, version range groups: %d", constants.LogPrefixService, len(versionRanges))

	if len(versionRanges) == 0 {
		// No data needs updating, return an empty snapshot
		snapshot := &infra.BatchesSnapshot{
			Pubkey:     userPubkey,
			RequestID:  requestID,
			Batches:    []infra.BatchInfo{},
			TotalCount: 0,
			Timestamp:  time.Now().Unix(),
		}

		if err := s.redis.CacheSnapshot(snapshotPrefix, requestID, *snapshot, time.Duration(constants.GenkeySnapshotTTL)*time.Second); err != nil {
			logger.Debugf("%s createAndCacheIncrementalBatches - failed to cache the empty snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, err
		}

		return snapshot, nil
	}

	// Creating metadata batches is simple: all groups can be put in one small batch
	batches := make([]infra.BatchInfo, 0)
	groupIDs := make([]string, 0, len(versionRanges))
	totalCount := 0

	for groupID, versionRange := range versionRanges {
		groupIDs = append(groupIDs, groupID)
		// Estimate the data volume (1 metadata record per group)
		totalCount += (versionRange.ToVer - versionRange.FromVer)
	}

	// Create the batch
	batches = append(batches, infra.BatchInfo{
		BatchIndex:     0,
		BatchType:      constants.BatchTypeSmall,
		GroupIDs:       groupIDs,
		EstimatedCount: totalCount,
		VersionRanges:  versionRanges,
	})

	// Build the batch snapshot
	snapshot := &infra.BatchesSnapshot{
		Pubkey:     userPubkey,
		RequestID:  requestID,
		Batches:    batches,
		TotalCount: totalCount,
		Timestamp:  time.Now().Unix(),
	}

	// Cache in Redis
	if err := s.redis.CacheSnapshot(snapshotPrefix, requestID, *snapshot, time.Duration(constants.GenkeySnapshotTTL)*time.Second); err != nil {
		logger.Debugf("%s createAndCacheIncrementalBatches - failed to cache the incremental batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s createAndCacheIncrementalBatches - incremental batch snapshot created, total batches: %d, estimated total: %d",
		constants.LogPrefixService, len(batches), totalCount)
	return snapshot, nil
}

// executeBatchQuery runs a batch query
func (s *GroupSyncMetadataService) executeBatchQuery(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]res.PostCreateGroupResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s executeBatchQuery - run batch query, BatchType: %s, Groups: %d", constants.LogPrefixService, batchInfo.BatchType, len(batchInfo.GroupIDs))

	// 1. Query the member status of the user in these groups
	memberStatusMap, leftInfoMap, err := s.getUserMemberStatus(apiCtx, batchInfo.GroupIDs, userPubkey)
	if err != nil {
		logger.Debugf("%s executeBatchQuery - failed to query member status: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 2. Query the group information in batch
	groupInfoMap, err := s.groupRepo.BatchGetByGroupIDs(apiCtx, batchInfo.GroupIDs)
	if err != nil {
		logger.Debugf("%s executeBatchQuery - failed to batch query group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 3. Build the response data
	metadataList := make([]res.PostCreateGroupResponseData, 0)
	failedGroups := 0 // groups left out of the answer because a query failed (one WARN after the loop)
	for _, groupID := range batchInfo.GroupIDs {
		groupInfo := groupInfoMap[groupID]
		if groupInfo == nil {
			logger.Debugf("%s executeBatchQuery - group does not exist: %s", constants.LogPrefixService, groupID)
			continue
		}

		isActive, known := memberStatusMap[groupID]
		if !known {
			// the caller never joined this group, silently skip (behaves like a non-existent group, without leaking existence)
			continue
		}

		if isActive {
			// In the group: query the latest metadata
			metadata, err := s.groupMetadataRepo.GetLatestMetadata(apiCtx, groupID)
			if err != nil {
				logger.Debugf("%s executeBatchQuery - failed to query the latest metadata, GroupID: %s, Error: %v",
					constants.LogPrefixService, groupID, log.SafeErr(err))
				failedGroups++
				continue
			}

			if metadata != nil {
				item := s.buildMetadataResponse(groupInfo, metadata)
				metadataList = append(metadataList, item)
			}
		} else {
			// Left: get the metadata version from left_info
			leftInfo, exists := leftInfoMap[groupID]
			if exists {
				// Check whether the client already holds the version at the time of leaving, to avoid redundant returns
				if vr, ok := batchInfo.VersionRanges[groupID]; ok {
					if leftInfo.MetadataVer <= int64(vr.FromVer) {
						logger.Debugf("%s executeBatchQuery - skip the group already left (the client already holds this version), GroupID: %s, LeftMetadataVer: %d, ClientVer: %d",
							constants.LogPrefixService, groupID, leftInfo.MetadataVer, vr.FromVer)
						continue
					}
				}

				metadata, err := s.groupMetadataRepo.GetMetadataHistoryByGroupIDAndVer(
					apiCtx,
					leftInfo.GroupID,
					leftInfo.MetadataVer,
				)
				if err != nil {
					logger.Debugf("%s executeBatchQuery - failed to query left metadata, GroupID: %s, Ver: %d, Error: %v",
						constants.LogPrefixService, leftInfo.GroupID, leftInfo.MetadataVer, log.SafeErr(err))
					failedGroups++
					continue
				}

				if metadata != nil {
					item := s.buildMetadataResponse(groupInfo, metadata)
					item.VersionNumber.GenkeyVer = leftInfo.GenkeyVer
					item.VersionNumber.MemberVer = leftInfo.MemberVer
					item.VersionNumber.MetadataVer = leftInfo.MetadataVer
					metadataList = append(metadataList, item)
				}
			}
		}
	}

	if failedGroups > 0 {
		logger.Warnf("%s executeBatchQuery - metadata query failed for %d of %d groups, left out of the answer (see DEBUG for the groups)",
			constants.LogPrefixService, failedGroups, len(batchInfo.GroupIDs))
	}
	logger.Debugf("%s executeBatchQuery - query finished, returned: %d", constants.LogPrefixService, len(metadataList))
	return metadataList, nil
}

// getUserMemberStatus queries the member status of the user in the groups
// Returns: memberStatusMap[groupID] = true (in the group) / false (left), leftInfoMap[groupID] = LeftInfo
//
// previously every group "not in the left list" was treated as in the group, so anyone passing a known groupId could get the latest
// group owner / admins / metadata. Now only groups the user is currently in (BatchGetUserMemberships.Active) are marked as in the group;
// groups never joined do not appear in memberStatusMap / leftInfoMap, and executeBatchQuery silently skips them (behaves like a non-existent group).
// Those who left still get the metadata snapshot at the time of leaving (left_info) with the original semantics. When memberCheckDisabled is true the previous behaviour is restored.
func (s *GroupSyncMetadataService) getUserMemberStatus(apiCtx *apicontext.ApiContext, groupIDs []string, userPubkey string) (map[string]bool, map[string]*dto.MemberLeftInfo, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	memberStatusMap := make(map[string]bool)
	leftInfoMap := make(map[string]*dto.MemberLeftInfo)

	// 1. Query in batch the groups the user has left (using the v_user_left_groups view)
	leftGroupsMap, err := s.groupMemberRepo.GetUserLeftGroupsWithInfo(apiCtx, userPubkey, groupIDs)
	if err != nil {
		logger.Debugf("%s getUserMemberStatus - failed to query left groups: %v",
			constants.LogPrefixService, log.SafeErr(err))
		return nil, nil, err
	}

	// 2. Build the map of the groups left
	for groupID, member := range leftGroupsMap {
		memberStatusMap[groupID] = false // left

		// Parse left_info
		if member.LeftInfo != nil {
			var leftInfo dto.MemberLeftInfo
			if err := json.Unmarshal(member.LeftInfo, &leftInfo); err != nil {
				logger.Warnf("%s getUserMemberStatus - failed to parse left_info, GroupID: %s, Error: %v",
					constants.LogPrefixService, groupID, log.SafeErr(err))
			} else {
				leftInfoMap[groupID] = &leftInfo
			}
		}
	}

	// 3. For groups not in the left list: set as in the group only if currently in the group
	var activeSet map[string]repo.UserGroupMembership
	if !s.memberCheckDisabled {
		activeSet, err = s.groupMemberRepo.BatchGetUserMemberships(apiCtx, userPubkey, groupIDs)
		if err != nil {
			logger.Debugf("%s getUserMemberStatus - failed to query membership: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, nil, err
		}
	}
	activeCount, skipped := 0, 0
	for _, groupID := range groupIDs {
		if _, exists := memberStatusMap[groupID]; exists {
			continue
		}
		if s.memberCheckDisabled || activeSet[groupID].Active {
			memberStatusMap[groupID] = true // in the group
			activeCount++
		} else {
			skipped++ // never joined: not put in any map, skipped by the caller
		}
	}

	logger.Debugf("%s getUserMemberStatus - status query finished, in group: %d, left: %d, non-members skipped: %d",
		constants.LogPrefixService,
		activeCount,
		len(leftGroupsMap),
		skipped)

	return memberStatusMap, leftInfoMap, nil
}

// buildMetadataResponse builds the metadata response data
func (s *GroupSyncMetadataService) buildMetadataResponse(groupInfo *modelGorm.Group, metadata *modelGorm.GroupMetadataHistory) res.PostCreateGroupResponseData {
	// Parse the admin list
	var adminList []string
	if err := json.Unmarshal(groupInfo.AdminList, &adminList); err != nil {
		adminList = []string{}
	}

	// Build the metadata response
	metadataResp := res.GroupMetadataResponse{
		EncryptedMetadata: [][]string{
			{constants.MetadataFieldName, metadata.NameEnc},
			{constants.MetadataFieldPicture, metadata.PictureEnc},
			{constants.MetadataFieldNotice, metadata.NoticeEnc},
		},
		RequireReview:         metadata.RequireReview,
		Disbanded:             metadata.Disbanded,
		Version:               metadata.MinAppVersion,
		MetadataEncryptPubkey: metadata.EncryptPubkeyForMetadata,
		CreatedAt:             metadata.InsertedAt / 1000, // convert from milliseconds to a second timestamp
	}

	// Deserialize the BurnAfterRead field
	if metadata.BurnAfterRead != nil {
		var burnAfterRead res.BurnAfterReadResponse
		if err := json.Unmarshal(metadata.BurnAfterRead, &burnAfterRead); err == nil {
			metadataResp.BurnAfterRead = &burnAfterRead
		}
	}

	return res.PostCreateGroupResponseData{
		GroupID: groupInfo.GroupID,
		VersionNumber: res.VersionNumber{
			MemberVer:   groupInfo.MemberVer,
			GenkeyVer:   groupInfo.GenkeyVer,
			MetadataVer: groupInfo.MetadataVer,
		},
		Owner:     groupInfo.OwnerPubkey,
		Metadata:  metadataResp,
		AdminList: adminList,
	}
}

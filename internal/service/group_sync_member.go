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
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
)

// GroupSyncMemberService is the group data synchronization service
// Responsible for paged pulling, differential updates and so on of group data
type GroupSyncMemberService struct {
	groupKeyRepo      *repo.GroupKeyRepo
	groupMetadataRepo *repo.GroupMetadataRepo
	groupMemberRepo   *repo.GroupMemberRepo
	groupRepo         *repo.GroupRepo
	redis             *infra.Redis
	// When memberCheckDisabled is true, the caller is not validated as a group member (emergency fallback, default false)
	memberCheckDisabled bool
}

// NewGroupSyncMemberService creates a group data synchronization service instance
func NewGroupSyncMemberService(
	cfg model.Env,
	groupKeyRepo *repo.GroupKeyRepo,
	groupMetadataRepo *repo.GroupMetadataRepo,
	groupMemberRepo *repo.GroupMemberRepo,
	groupRepo *repo.GroupRepo,
	redis *infra.Redis,
) *GroupSyncMemberService {
	return &GroupSyncMemberService{
		groupKeyRepo:      groupKeyRepo,
		groupMetadataRepo: groupMetadataRepo,
		groupMemberRepo:   groupMemberRepo,
		groupRepo:         groupRepo,
		redis:             redis,

		memberCheckDisabled: cfg.Basic.GroupSyncMemberCheckDisabled,
	}
}

// GetGroupMemberList gets the group member list (paging and differential updates supported)
func (s *GroupSyncMemberService) GetGroupMemberList(apiCtx *apicontext.ApiContext, params req.PostGroupMemberListParams) (*res.GroupMemberListResponse, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s GetGroupMemberList - start querying group members, RequestID: %s", constants.LogPrefixService, params.RequestID)

	userPubkey := apiCtx.GetPubkey()
	if userPubkey == "" {
		logger.Debugf("%s GetGroupMemberList - user public key is empty", constants.LogPrefixService)
		return nil, xerror.RequestParamsError
	}

	// Get the cached batch snapshot from Redis (may not exist)
	batchesSnapshot, err := s.redis.GetMemberBatches(params.RequestID)
	if err != nil {
		logger.Debugf("%s GetGroupMemberList - no cached data in Redis (normal for the first request, treated as an error for paged requests): %v", constants.LogPrefixService, log.SafeErr(err))
	}

	memberChangeList := make([]res.MemberGenkeyItem, 0)

	// Determine whether there is a cache and whether it is valid
	hasCachedBatches := batchesSnapshot != nil && len(batchesSnapshot.Batches) > 0
	// Determine whether it is a paged request (has an index and it is not empty)
	hasIndexParam := params.Index != nil && *params.Index != ""

	// If there is an index or a valid cache, use the cached data
	if hasIndexParam || hasCachedBatches {
		// Paged request or using the existing cache
		if batchesSnapshot == nil {
			logger.Debugf("%s GetGroupMemberList - paged request but the cache has expired", constants.LogPrefixService)
			return nil, xerror.QuerySessionExpiredError
		}

		// Determine the batch index
		var batchIndex int
		if hasIndexParam {
			// Has an index: paged request
			parsedIndex, err := infra.ParseBatchIndex(*params.Index)
			if err != nil {
				logger.Debugf("%s GetGroupMemberList - failed to parse the batch index: %v", constants.LogPrefixService, log.SafeErr(err))
				return nil, xerror.RequestParamsError
			}
			batchIndex = parsedIndex
		} else {
			// No index but a cache exists: use the first batch of the cache
			batchIndex = 0
			logger.Debugf("%s GetGroupMemberList - found an existing cache (possibly from genkey/list), using it directly, total batches: %d",
				constants.LogPrefixService, len(batchesSnapshot.Batches))
		}

		// Verify that the user public key matches
		if batchesSnapshot.Pubkey != userPubkey {
			logger.Debugf("%s GetGroupMemberList - user public key does not match, Cache: %s, Current: %s", constants.LogPrefixService, logmask.Pubkey(batchesSnapshot.Pubkey), logmask.Pubkey(userPubkey))
			return nil, xerror.PermissionDenied
		}

		// Verify that the batch index is valid
		if batchIndex >= len(batchesSnapshot.Batches) {
			logger.Debugf("%s GetGroupMemberList - batch index out of range: %d >= %d", constants.LogPrefixService, batchIndex, len(batchesSnapshot.Batches))
			return nil, xerror.RequestParamsError
		}

		// Extend the cache expiry asynchronously, to avoid blocking the query
		go func() {
			if err := s.redis.ExtendMemberBatchesTTL(params.RequestID, time.Duration(constants.GenkeySnapshotTTL)*time.Second); err != nil {
				logger.Warnf("%s GetGroupMemberList - failed to extend the cache expiry asynchronously: %v", constants.LogPrefixService, log.SafeErr(err))
			}
		}()

		// Get the current batch information and run the query
		batchInfo := batchesSnapshot.Batches[batchIndex]
		memberChangeList, err = s.executeBatchQuery(apiCtx, batchInfo, userPubkey)
		if err != nil {
			logger.Debugf("%s GetGroupMemberList - batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGroupMemberList - batch query failed: %w", err))
		}

		logger.Debugf("%s GetGroupMemberList - batch query finished, BatchIndex: %d, GroupCount: %d, ResultCount: %d",
			constants.LogPrefixService, batchIndex, len(batchInfo.GroupIDs), len(memberChangeList))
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

		// keep only the groups the caller is currently in or was in (has left); groupIds the caller never joined are silently skipped
		accessible, err := s.accessibleGroupSet(apiCtx, userPubkey, clientGroupIDs)
		if err != nil {
			logger.Debugf("%s GetGroupMemberList - failed to query membership: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGroupMemberList - failed to query membership: %w", err))
		}
		if accessible != nil {
			filtered := groupVersions[:0]
			for _, gv := range groupVersions {
				if accessible[gv.GroupID] {
					filtered = append(filtered, gv)
				}
			}
			groupVersions = filtered
		}

		// If the user participates in no group, return an empty result directly
		if len(groupVersions) == 0 {
			logger.Debugf("%s GetGroupMemberList - the user is in no group, returning an empty result", constants.LogPrefixService)
			return &res.GroupMemberListResponse{
				MemberList: []res.MemberGenkeyItem{},
			}, nil
		}

		// Get the latest version of each group and build the version ranges
		// Note: member/list only handles the groups sent by the client and does not look for new groups
		versionRanges, err := s.buildVersionRanges(apiCtx, groupVersions, []string{})
		if err != nil {
			logger.Debugf("%s GetGroupMemberList - failed to build version ranges: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGroupMemberList - failed to build version ranges: %w", err))
		}

		// Generate the incremental batches and cache them
		batchesSnapshot, err = s.createAndCacheIncrementalBatches(
			apiCtx,
			params.RequestID,
			constants.RedisMemberSnapshotPrefix,
			userPubkey,
			versionRanges,
		)
		if err != nil {
			logger.Debugf("%s GetGroupMemberList - failed to generate the incremental batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGroupMemberList - failed to generate the incremental batch snapshot: %w", err))
		}

		// Run the query of the first batch (batchIndex = 0)
		if len(batchesSnapshot.Batches) > 0 {
			firstBatch := batchesSnapshot.Batches[0]
			memberChangeList, err = s.executeBatchQuery(apiCtx, firstBatch, userPubkey)
			if err != nil {
				logger.Debugf("%s GetGroupMemberList - first batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
				return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGroupMemberList - first batch query failed: %w", err))
			}
		}

		logger.Debugf("%s GetGroupMemberList - first query finished, client groups: %d, batches: %d, current page: %d",
			constants.LogPrefixService, len(clientGroupIDs), len(batchesSnapshot.Batches), len(memberChangeList))
	}

	// Build the response
	response := &res.GroupMemberListResponse{
		MemberList: memberChangeList,
	}

	// Determine whether there is a next page: check whether there is a next batch
	var hasNextBatch bool
	// Re-extract hasIndexParam (because of scoping)
	hasIndexParam = params.Index != nil && *params.Index != ""

	if hasIndexParam {
		// Paged request: check whether there is a next batch
		batchIndex, _ := infra.ParseBatchIndex(*params.Index)
		hasNextBatch = batchIndex+1 < len(batchesSnapshot.Batches)
	} else {
		// First request: check whether there is a next batch (number of batches > 1)
		// Note: batchesSnapshot was already generated and is held in memory in the first half of handling this request, so it can simply be reused.
		// Previously a redundant second read of Redis was done here; once that read failed transiently it silently concluded "no next page",
		// so the following batches (and their groups) were never delivered again -- a second path of missing group chats independent of the snapshot TTL.
		if batchesSnapshot != nil && len(batchesSnapshot.Batches) > 1 {
			hasNextBatch = true
		}
	}

	if hasNextBatch {
		var nextBatchIndex int
		if hasIndexParam {
			currentBatchIndex, _ := infra.ParseBatchIndex(*params.Index)
			nextBatchIndex = currentBatchIndex + 1
		} else {
			nextBatchIndex = 1
		}
		nextIndex := infra.CalculateBatchIndex(nextBatchIndex)
		response.Index = &nextIndex
	}

	logger.Debugf("%s GetGroupMemberList - query succeeded, RequestID: %s, CurrentPage: %d, HasMore: %t",
		constants.LogPrefixService, params.RequestID, len(memberChangeList), response.Index != nil)

	return response, nil
}

// ==================== Helper functions ====================

// buildVersionRanges builds the version range map
func (s *GroupSyncMemberService) buildVersionRanges(apiCtx *apicontext.ApiContext, groupVersions []infra.GroupVersionInfo, newGroupIDs []string) (map[string]infra.VersionRange, error) {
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

		// FromVer = client version
		// ToVer = latest server version
		if gv.VersionNumber.MemberVer < groupInfo.MemberVer {
			versionRanges[gv.GroupID] = infra.VersionRange{
				GroupID: gv.GroupID,
				FromVer: int(gv.VersionNumber.MemberVer), // client version
				ToVer:   int(groupInfo.MemberVer),        // latest server version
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

		if groupInfo.MemberVer > 0 {
			versionRanges[groupID] = infra.VersionRange{
				GroupID: groupID,
				FromVer: 0,                        // new groups start from 0
				ToVer:   int(groupInfo.MemberVer), // latest server version
			}
		}
	}

	logger.Debugf("%s buildVersionRanges - build finished, version ranges: %d", constants.LogPrefixService, len(versionRanges))
	return versionRanges, nil
}

// buildMemberVersionRanges builds the Member version range map (based on memberVer)
// Called by the genkey service, to cache the member batch snapshot in advance
func (s *GroupSyncMemberService) buildMemberVersionRanges(apiCtx *apicontext.ApiContext, groupVersions []infra.GroupVersionInfo, newGroupIDs []string) (map[string]infra.VersionRange, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s buildMemberVersionRanges - build Member version ranges, client groups: %d, new groups: %d", constants.LogPrefixService, len(groupVersions), len(newGroupIDs))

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
		logger.Debugf("%s buildMemberVersionRanges - failed to batch get group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 1. Handle the groups sent by the client (incremental query)
	for _, groupVersion := range groupVersions {
		group, exists := groupMap[groupVersion.GroupID]
		if !exists || group == nil {
			logger.Debugf("%s buildMemberVersionRanges - group does not exist, GroupID: %s", constants.LogPrefixService, groupVersion.GroupID)
			continue
		}

		latestVersion := int(group.MemberVer)

		// If the server has a newer version, add it to the version ranges
		if latestVersion > int(groupVersion.VersionNumber.MemberVer) {
			versionRanges[groupVersion.GroupID] = infra.VersionRange{
				GroupID: groupVersion.GroupID,
				FromVer: int(groupVersion.VersionNumber.MemberVer), // the client's current version
				ToVer:   latestVersion,                             // the latest server version
			}
		}
	}

	// 2. Handle the new groups (full query: starting from 0)
	for _, groupID := range newGroupIDs {
		group, exists := groupMap[groupID]
		if !exists || group == nil {
			logger.Debugf("%s buildMemberVersionRanges - new group does not exist, GroupID: %s", constants.LogPrefixService, groupID)
			continue
		}

		latestVersion := int(group.MemberVer)

		// New group: from version 1 to the latest version (FromVer is an exclusive lower bound)
		if latestVersion > 0 {
			versionRanges[groupID] = infra.VersionRange{
				GroupID: groupID,
				FromVer: 0,             // the start version is set to 0 (exclusive), so the actual delivery starts from version 1
				ToVer:   latestVersion, // up to the latest version (inclusive)
			}
		}
	}

	logger.Debugf("%s buildMemberVersionRanges - version ranges built, groups to update: %d", constants.LogPrefixService, len(versionRanges))
	return versionRanges, nil
}

// createAndCacheIncrementalBatches creates incremental batches based on version ranges and caches them in Redis
func (s *GroupSyncMemberService) createAndCacheIncrementalBatches(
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

	// 1. Count, for each group within the given version range, the number of member changes really visible to this user
	groupStats, err := s.getIncrementalGroupMemberStats(apiCtx, versionRanges, userPubkey)
	if err != nil {
		logger.Debugf("%s createAndCacheIncrementalBatches - failed to count group members: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 2. Create smart batches based on the version ranges
	batches := s.createIncrementalBatches(groupStats, versionRanges)

	// 3. Calculate the total estimated count
	totalEstimatedCount := 0
	for _, batch := range batches {
		totalEstimatedCount += batch.EstimatedCount
	}

	// 4. Build the batch snapshot
	snapshot := &infra.BatchesSnapshot{
		Pubkey:     userPubkey,
		RequestID:  requestID,
		Batches:    batches,
		TotalCount: totalEstimatedCount,
		Timestamp:  time.Now().Unix(),
	}

	// 5. Cache in Redis (using the generic method, supporting different types of snapshots)
	if err := s.redis.CacheSnapshot(snapshotPrefix, requestID, *snapshot, time.Duration(constants.GenkeySnapshotTTL)*time.Second); err != nil {
		logger.Debugf("%s createAndCacheIncrementalBatches - failed to cache the incremental batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s createAndCacheIncrementalBatches - incremental batch snapshot created, total batches: %d, estimated total: %d",
		constants.LogPrefixService, len(batches), totalEstimatedCount)
	return snapshot, nil
}

// getIncrementalGroupMemberStats gets the incremental group member statistics (based on version ranges)
//
// versionDiff (ToVer-FromVer) was used as the estimate, but member_ver is a group-global increasing version number,
// one version may correspond to several DB rows or to 0 records visible to this user, so the estimate was far off the real hit count,
// and groups that should not be paged were wrongly judged to be large groups, producing fake large batches and empty pages in the middle. Here the real COUNT is used instead.
//
// The count goes through the batch interface: a real COUNT is much more expensive than the old pure arithmetic estimate, and going group by group serially would make a user who joined many groups
// run thousands of queries before the first page is returned (UserMaxGroupCount = 5000). See the
// batching notes of BatchCountMemberChangesByVersionRanges.
//
// On failure the whole call returns an error: under-counting one group is equivalent to not delivering that group, which shows up as groups missing after login,
// so it is better to let the client retry than to degrade partially.
func (s *GroupSyncMemberService) getIncrementalGroupMemberStats(apiCtx *apicontext.ApiContext, versionRanges map[string]infra.VersionRange, userPubkey string) ([]dto.GroupMemberStats, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	counts, err := s.groupMemberRepo.BatchCountMemberChangesByVersionRanges(apiCtx, versionRanges, userPubkey)
	if err != nil {
		logger.Debugf("%s getIncrementalGroupMemberStats - failed to batch count the real hit counts of the groups: %v",
			constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	stats := make([]dto.GroupMemberStats, 0, len(counts))
	for groupID, count := range counts {
		if count <= 0 {
			continue
		}
		stats = append(stats, dto.GroupMemberStats{
			GroupID: groupID,
			Count:   count,
		})
	}

	logger.Debugf("%s getIncrementalGroupMemberStats - incremental statistics finished, Groups: %d", constants.LogPrefixService, len(stats))
	return stats, nil
}

// createIncrementalBatches creates incremental batches based on version ranges
func (s *GroupSyncMemberService) createIncrementalBatches(groupStats []dto.GroupMemberStats, versionRanges map[string]infra.VersionRange) []infra.BatchInfo {
	var batches []infra.BatchInfo
	batchIndex := 0

	// Define the lower and upper bounds of the page size (member changes are usually fewer than genkeys, so larger batches can be used)
	const minPageSize = constants.MemberIncrementalMinBatchSize // minimum batch size
	const maxPageSize = constants.MemberIncrementalMaxBatchSize // maximum batch size

	// Sort by the number of group member changes (larger first); equal counts are ordered by groupID.
	// groupStats comes from a map iteration; without this secondary comparison key the order between groups with equal counts is undefined,
	// which makes the batch division (the boundaries of small group packing) differ for the same input, hindering reproduction and troubleshooting.
	sort.Slice(groupStats, func(i, j int) bool {
		if groupStats[i].Count != groupStats[j].Count {
			return groupStats[i].Count > groupStats[j].Count
		}
		return groupStats[i].GroupID < groupStats[j].GroupID
	})

	var smallGroups []dto.GroupMemberStats

	for _, stat := range groupStats {
		versionRange := versionRanges[stat.GroupID]

		if stat.Count > int64(maxPageSize) {
			// Large group: needs paged handling
			for offset := 0; offset < int(stat.Count); offset += maxPageSize {
				actualPageSize := maxPageSize
				if offset+maxPageSize > int(stat.Count) {
					actualPageSize = int(stat.Count) - offset // the last page may be smaller
				}

				// All pages use the complete version range, paged by the database limit
				pageVersionRanges := map[string]infra.VersionRange{
					stat.GroupID: versionRange, // keep the version range complete and unchanged
				}

				batches = append(batches, infra.BatchInfo{
					BatchIndex:     batchIndex,
					BatchType:      constants.BatchTypeLarge,
					GroupIDs:       []string{stat.GroupID},
					EstimatedCount: actualPageSize,
					SingleGroupID:  stat.GroupID,
					PageOffset:     offset,
					PageSize:       maxPageSize,
					VersionRanges:  pageVersionRanges,
				})
				batchIndex++
			}
		} else {
			// Small groups: not exceeding the limit, collected and combined into small batches
			smallGroups = append(smallGroups, stat)
		}
	}

	// Handle small groups: merge several small groups into batches
	if len(smallGroups) > 0 {
		var currentBatchGroups []string
		var currentBatchCount int64
		currentBatchVersionRanges := make(map[string]infra.VersionRange)

		for _, stat := range smallGroups {
			versionRange := versionRanges[stat.GroupID]

			// If adding this group to the current batch would exceed the upper limit and the current batch has reached the lower limit, start a new batch
			if currentBatchCount+stat.Count > int64(maxPageSize) && currentBatchCount >= int64(minPageSize) {
				// Save the current batch
				batches = append(batches, infra.BatchInfo{
					BatchIndex:     batchIndex,
					BatchType:      constants.BatchTypeSmall,
					GroupIDs:       currentBatchGroups,
					EstimatedCount: int(currentBatchCount),
					VersionRanges:  currentBatchVersionRanges,
				})
				batchIndex++

				// Start a new batch
				currentBatchGroups = []string{stat.GroupID}
				currentBatchCount = stat.Count
				currentBatchVersionRanges = map[string]infra.VersionRange{
					stat.GroupID: versionRange,
				}
			} else {
				// Add the group to the current batch
				currentBatchGroups = append(currentBatchGroups, stat.GroupID)
				currentBatchCount += stat.Count
				currentBatchVersionRanges[stat.GroupID] = versionRange
			}
		}

		// Add the last small batch (even if smaller than minPageSize)
		if len(currentBatchGroups) > 0 {
			batches = append(batches, infra.BatchInfo{
				BatchIndex:     batchIndex,
				BatchType:      constants.BatchTypeSmall,
				GroupIDs:       currentBatchGroups,
				EstimatedCount: int(currentBatchCount),
				VersionRanges:  currentBatchVersionRanges,
			})
		}
	}

	return batches
}

// executeBatchQuery runs a batch query
func (s *GroupSyncMemberService) executeBatchQuery(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]res.MemberGenkeyItem, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s executeBatchQuery - run batch query, BatchType: %s, Groups: %d", constants.LogPrefixService, batchInfo.BatchType, len(batchInfo.GroupIDs))

	// a batch may come from a snapshot cached in advance by genkey/list (whose groups were passed in by the client and not membership-checked),
	// so it is filtered by the caller once more before reading, to guarantee that no path delivers the member list of a group the caller is not in.
	accessible, err := s.accessibleGroupSet(apiCtx, userPubkey, batchInfo.GroupIDs)
	if err != nil {
		logger.Debugf("%s executeBatchQuery - failed to query membership: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}
	if accessible != nil {
		batchInfo = filterBatchByGroups(batchInfo, accessible)
		if len(batchInfo.GroupIDs) == 0 {
			return []res.MemberGenkeyItem{}, nil
		}
	}

	// Choose the query strategy by batch type
	switch batchInfo.BatchType {
	case constants.BatchTypeSmall:
		return s.executeSmallBatchQuery(apiCtx, batchInfo, userPubkey)
	case constants.BatchTypeLarge:
		// Large batch: paged query of a single group
		return s.executeLargeBatchQuery(apiCtx, batchInfo, userPubkey)
	}

	logger.Debugf("%s executeBatchQuery - unknown batch type: %s", constants.LogPrefixService, batchInfo.BatchType)
	return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("executeBatchQuery - unknown batch type: %s", batchInfo.BatchType))
}

// accessibleGroupSet returns the set of groups whose member changes the caller may read: currently in the group, or was in and has left
// (for those who left, the repo layer delivers only their own leave record with the original semantics). Groups never joined are not in the set.
// One batch query, not per group. When memberCheckDisabled is true it returns nil, meaning no filtering (the behaviour before the change).
func (s *GroupSyncMemberService) accessibleGroupSet(apiCtx *apicontext.ApiContext, userPubkey string, groupIDs []string) (map[string]bool, error) {
	if s.memberCheckDisabled {
		return nil, nil
	}
	memberships, err := s.groupMemberRepo.BatchGetUserMemberships(apiCtx, userPubkey, groupIDs)
	if err != nil {
		return nil, err
	}
	accessible := make(map[string]bool, len(memberships))
	for groupID, m := range memberships {
		if m.Active || m.HasLeft {
			accessible[groupID] = true
		}
	}
	return accessible, nil
}

// filterBatchByGroups returns a batch copy that contains only the groups in accessible (the slices / maps of the passed batch are not modified)
func filterBatchByGroups(batchInfo infra.BatchInfo, accessible map[string]bool) infra.BatchInfo {
	groupIDs := make([]string, 0, len(batchInfo.GroupIDs))
	for _, groupID := range batchInfo.GroupIDs {
		if accessible[groupID] {
			groupIDs = append(groupIDs, groupID)
		}
	}
	versionRanges := make(map[string]infra.VersionRange, len(batchInfo.VersionRanges))
	for groupID, vr := range batchInfo.VersionRanges {
		if accessible[groupID] {
			versionRanges[groupID] = vr
		}
	}
	batchInfo.GroupIDs = groupIDs
	batchInfo.VersionRanges = versionRanges
	return batchInfo
}

// executeSmallBatchQuery runs a small batch query (several groups)
func (s *GroupSyncMemberService) executeSmallBatchQuery(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]res.MemberGenkeyItem, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s executeSmallBatchQuery - query several groups, Groups: %d", constants.LogPrefixService, len(batchInfo.GroupIDs))

	// Query the member changes of all groups in batch
	allChanges, err := s.groupMemberRepo.BatchGetMemberChangesByVersionRanges(apiCtx, batchInfo.VersionRanges, userPubkey)
	if err != nil {
		logger.Debugf("%s executeSmallBatchQuery - batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// Convert to the response format
	return s.convertToMemberItems(apiCtx, allChanges)
}

// executeLargeBatchQuery runs a large batch query (a single group paged)
//
// Root cause: this used to be an empty TODO shell that fell back to the small batch logic and ignored PageOffset/PageSize,
// so several Large batches of the same large group all queried the complete version range and returned exactly the same result set (duplicates across pages).
//
// H5 (memory risk): an early fix version "first queried all results of the complete version range of the group, then sliced by
// PageOffset/PageSize in Go memory" -- for really large / high-churn groups this means every page request materializes the whole result
// (including per-member correlated subqueries) in memory, with a risk of memory spikes or even OOM when the size is uncontrolled. Now it calls
// GetMemberChangesByVersionRangePaged, pushing LIMIT/OFFSET down to the database layer, so a single query fetches only
// the rows the current page needs.
func (s *GroupSyncMemberService) executeLargeBatchQuery(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]res.MemberGenkeyItem, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s executeLargeBatchQuery - query a single group page, GroupID: %s, Offset: %d, Size: %d",
		constants.LogPrefixService, batchInfo.SingleGroupID, batchInfo.PageOffset, batchInfo.PageSize)

	versionRange, ok := batchInfo.VersionRanges[batchInfo.SingleGroupID]
	if !ok {
		logger.Debugf("%s executeLargeBatchQuery - batch is missing the version range, GroupID: %s", constants.LogPrefixService, batchInfo.SingleGroupID)
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("executeLargeBatchQuery - batch is missing the version range, GroupID: %s", batchInfo.SingleGroupID))
	}

	pageChanges, err := s.groupMemberRepo.GetMemberChangesByVersionRangePaged(
		apiCtx, batchInfo.SingleGroupID, int64(versionRange.FromVer), int64(versionRange.ToVer), userPubkey,
		batchInfo.PageOffset, batchInfo.PageSize,
	)
	if err != nil {
		logger.Debugf("%s executeLargeBatchQuery - paged query of group %s failed: %v", constants.LogPrefixService, batchInfo.SingleGroupID, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s executeLargeBatchQuery - query finished, GroupID: %s, this page: %d",
		constants.LogPrefixService, batchInfo.SingleGroupID, len(pageChanges))

	changesByGroup := map[string][]*repo.MemberChangeInfo{
		batchInfo.SingleGroupID: pageChanges,
	}
	return s.convertToMemberItems(apiCtx, changesByGroup)
}

// convertToMemberItems converts the member change information into the response format
func (s *GroupSyncMemberService) convertToMemberItems(
	apiCtx *apicontext.ApiContext,
	changesByGroup map[string][]*repo.MemberChangeInfo,
) ([]res.MemberGenkeyItem, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Collect all group IDs and sort them, so the processing order is the same each time
	groupIDs := make([]string, 0, len(changesByGroup))
	for groupID := range changesByGroup {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Strings(groupIDs)

	// Query the group information in batch
	groupInfoMap, err := s.groupRepo.BatchGetByGroupIDs(apiCtx, groupIDs)
	if err != nil {
		logger.Debugf("%s convertToMemberItems - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// Convert to response items
	items := make([]res.MemberGenkeyItem, 0)
	// Process in the sorted groupID order
	for _, groupID := range groupIDs {
		changes := changesByGroup[groupID]
		groupInfo := groupInfoMap[groupID]
		if groupInfo == nil {
			logger.Debugf("%s convertToMemberItems - group does not exist: %s", constants.LogPrefixService, groupID)
			continue
		}

		// Parse the admin list
		var adminList []string
		if groupInfo.AdminList != nil {
			if err := json.Unmarshal(groupInfo.AdminList, &adminList); err != nil {
				logger.Warnf("%s convertToMemberItems - failed to parse the admin list, GroupID: %s, Error: %v",
					constants.LogPrefixService, groupID, log.SafeErr(err))
				adminList = []string{}
			}
		}

		// Build the admin map for fast lookup
		adminMap := make(map[string]bool)
		for _, admin := range adminList {
			adminMap[admin] = true
		}

		// Convert each change
		for _, change := range changes {
			// Determine the role
			role := ""
			if change.MemberPubkey == groupInfo.OwnerPubkey {
				role = constants.RoleOwnerNameEn
			} else if adminMap[change.MemberPubkey] {
				role = constants.RoleAdminNameEn
			}

			// Determine the action
			var action string
			switch change.Action {
			case repo.MemberActionAdd:
				action = constants.MemberActionJoin
			case repo.MemberActionDelete:
				action = constants.MemberActionLeft
			case repo.MemberActionAliasRename:
				action = constants.MemberActionAliasRename
			}

			// Build the response item
			item := res.MemberGenkeyItem{
				GroupID:   groupID,
				Action:    action,
				SortID:    change.SortID, // use the inserted_at queried from the database
				MemberVer: groupInfo.MemberVer,
				Pubkey:    change.MemberPubkey,
				Role:      role,
				Status:    change.Status, // add the unhandled status
			}

			// If there is an alias, add the alias
			if change.Alias != nil && *change.Alias != "" {
				item.Alias = *change.Alias
			}

			items = append(items, item)
		}
	}

	// Final sort: make sure all results are sorted by a unified rule
	// Sort rule: action -> sortID -> pubkey -> groupID
	sort.Slice(items, func(i, j int) bool {
		// 1. Sort by action first
		if items[i].Action != items[j].Action {
			return items[i].Action < items[j].Action
		}
		// 2. Then by sortID (inserted_at timestamp)
		if items[i].SortID != items[j].SortID {
			return items[i].SortID < items[j].SortID
		}
		// 3. Then by pubkey
		if items[i].Pubkey != items[j].Pubkey {
			return items[i].Pubkey < items[j].Pubkey
		}
		// 4. Finally by groupID
		return items[i].GroupID < items[j].GroupID
	})

	logger.Debugf("%s convertToMemberItems - conversion finished, member changes: %d", constants.LogPrefixService, len(items))
	return items, nil
}

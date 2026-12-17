package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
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
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// GroupSyncGenkeyService is the group Genkey data synchronization service
// Responsible for paged pulling, differential updates, management and so on of group genkeys
type GroupSyncGenkeyService struct {
	groupKeyRepo           *repo.GroupKeyRepo
	groupMetadataRepo      *repo.GroupMetadataRepo
	groupMemberRepo        *repo.GroupMemberRepo
	groupRepo              *repo.GroupRepo
	groupRoleRepo          *repo.GroupRoleRepo
	changeLogRepo          *repo.GroupChangeLogRepo
	relayEventRepo         *repo.RelayEventRepo
	metadataEventIndexRepo *repo.GroupMetadataEventIndexRepo
	txManager              *infra.TransactionManager
	redis                  *infra.Redis
	groupService           *GroupService // used to access the notification features

	// Used to create the member and metadata batch snapshots
	memberService   *GroupSyncMemberService
	metadataService *GroupSyncMetadataService

	config model.Env // reads Basic.NoReviewJoinDisabled
}

// NewGroupSyncGenkeyService creates a group data synchronization service instance
func NewGroupSyncGenkeyService(
	groupKeyRepo *repo.GroupKeyRepo,
	groupMetadataRepo *repo.GroupMetadataRepo,
	groupMemberRepo *repo.GroupMemberRepo,
	groupRepo *repo.GroupRepo,
	groupRoleRepo *repo.GroupRoleRepo,
	changeLogRepo *repo.GroupChangeLogRepo,
	relayEventRepo *repo.RelayEventRepo,
	metadataEventIndexRepo *repo.GroupMetadataEventIndexRepo,
	txManager *infra.TransactionManager,
	redis *infra.Redis,
	groupService *GroupService,
	memberService *GroupSyncMemberService,
	metadataService *GroupSyncMetadataService,
	config model.Env,
) *GroupSyncGenkeyService {
	return &GroupSyncGenkeyService{
		groupKeyRepo:           groupKeyRepo,
		groupMetadataRepo:      groupMetadataRepo,
		groupMemberRepo:        groupMemberRepo,
		groupRepo:              groupRepo,
		groupRoleRepo:          groupRoleRepo,
		changeLogRepo:          changeLogRepo,
		relayEventRepo:         relayEventRepo,
		metadataEventIndexRepo: metadataEventIndexRepo,
		txManager:              txManager,
		redis:                  redis,
		groupService:           groupService,
		memberService:          memberService,
		metadataService:        metadataService,
		config:                 config,
	}
}

// GetGenkeyList gets the group key list (paging and differential updates supported)
func (s *GroupSyncGenkeyService) GetGenkeyList(apiCtx *apicontext.ApiContext, params req.PostGenkeyListParams) (*res.GenkeyListResponse, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s GetGenkeyList - start querying group keys, RequestID: %s", constants.LogPrefixService, params.RequestID)

	userPubkey := apiCtx.GetPubkey()
	if userPubkey == "" {
		logger.Debugf("%s GetGenkeyList - user public key is empty", constants.LogPrefixService)
		return nil, xerror.RequestParamsError
	}

	// Note: on the first request groupList may be empty (the new user scenario), which is normal
	// An error is needed only when there is an index but the cache has expired

	var genKeys []*repo.GenkeyWithEncryptPubkey
	var batchesSnapshot *infra.BatchesSnapshot

	// If there is an index, this is a paged request; get the batch snapshot from the cache
	if params.Index != nil {
		batchIndex, err := infra.ParseBatchIndex(*params.Index)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to parse the batch index: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.RequestParamsError
		}

		// Get the cached batch snapshot from Redis
		batchesSnapshot, err = s.redis.GetGenkeyBatches(params.RequestID)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to get the cached batch snapshot, the degraded strategy will be used: %v", constants.LogPrefixService, log.SafeErr(err))
			// Degraded strategy on cache failure: tell the client to start the query over
			return nil, xerror.QuerySessionExpiredError
		}

		// Verify that the user public key matches
		if batchesSnapshot.Pubkey != userPubkey {
			logger.Debugf("%s GetGenkeyList - user public key does not match, Cache: %s, Current: %s", constants.LogPrefixService, logmask.Pubkey(batchesSnapshot.Pubkey), logmask.Pubkey(userPubkey))
			return nil, xerror.PermissionDenied
		}

		// Verify that the batch index is valid
		if batchIndex >= len(batchesSnapshot.Batches) {
			logger.Debugf("%s GetGenkeyList - batch index out of range: %d >= %d", constants.LogPrefixService, batchIndex, len(batchesSnapshot.Batches))
			return nil, xerror.RequestParamsError
		}

		// Extend the cache expiry asynchronously, to avoid blocking the query
		go func() {
			if err := s.redis.ExtendGenkeyBatchesTTL(params.RequestID, time.Duration(constants.GenkeySnapshotTTL)*time.Second); err != nil {
				logger.Warnf("%s GetGenkeyList - failed to extend the cache expiry asynchronously: %v", constants.LogPrefixService, log.SafeErr(err))
			}
		}()

		// Get the current batch information and run the query
		batchInfo := batchesSnapshot.Batches[batchIndex]
		genKeys, err = s.executeBatchQuery(apiCtx, batchInfo, userPubkey)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - batch query failed: %w", err))
		}

		logger.Debugf("%s GetGenkeyList - batch query finished, BatchIndex: %d, GroupCount: %d, ResultCount: %d",
			constants.LogPrefixService, batchIndex, len(batchInfo.GroupIDs), len(genKeys))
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

		// Find the new group IDs the user participates in
		newGroupIDs, err := s.findNewGroupIDs(apiCtx, userPubkey, params.GroupList)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to find new groups: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to find new groups: %w", err))
		}

		// Merge all group IDs
		allGroupIDs := append(clientGroupIDs, newGroupIDs...)

		// If the user participates in no group, return an empty result directly
		if len(allGroupIDs) == 0 {
			logger.Debugf("%s GetGenkeyList - the user is in no group, returning an empty result", constants.LogPrefixService)
			return &res.GenkeyListResponse{
				GenkeyList: []res.GenkeyItem{},
			}, nil
		}

		// Get the latest version of each group and build the version ranges
		// Note: the version ranges must be built separately for genkey, member and metadata
		genkeyVersionRanges, err := s.buildVersionRanges(apiCtx, groupVersions, newGroupIDs)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to build the Genkey version ranges: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to build the Genkey version ranges: %w", err))
		}

		// Build the version ranges for Member (based on memberVer) - calls a method of memberService
		memberVersionRanges, err := s.memberService.buildMemberVersionRanges(apiCtx, groupVersions, newGroupIDs)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to build the Member version ranges: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to build the Member version ranges: %w", err))
		}

		// Build the version ranges for Metadata (based on metadataVer) - calls a method of metadataService
		metadataVersionRanges, err := s.metadataService.buildMetadataVersionRanges(apiCtx, groupVersions, newGroupIDs)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to build the Metadata version ranges: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to build the Metadata version ranges: %w", err))
		}

		// Generate the incremental batches and cache them (a separate batch snapshot for each of the three endpoints)
		batchesSnapshotMap := make(map[string]*infra.BatchesSnapshot)

		// 1. Create the Genkey batch snapshot (using the version ranges of genkeyVer)
		genkeySnapshot, err := s.createAndCacheIncrementalBatches(
			apiCtx,
			params.RequestID,
			constants.RedisGenkeySnapshotPrefix,
			userPubkey,
			genkeyVersionRanges,
		)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to generate the Genkey batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to generate the Genkey batch snapshot: %w", err))
		}
		batchesSnapshotMap[constants.RedisGenkeySnapshotPrefix] = genkeySnapshot

		// 2. Create the Member batch snapshot (using the version ranges of memberVer)
		memberSnapshot, err := s.memberService.createAndCacheIncrementalBatches(
			apiCtx,
			params.RequestID,
			constants.RedisMemberSnapshotPrefix,
			userPubkey,
			memberVersionRanges,
		)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to generate the Member batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to generate the Member batch snapshot: %w", err))
		}
		batchesSnapshotMap[constants.RedisMemberSnapshotPrefix] = memberSnapshot

		// 3. Create the Metadata batch snapshot (using the version ranges of metadataVer)
		metadataSnapshot, err := s.metadataService.createAndCacheIncrementalBatches(
			apiCtx,
			params.RequestID,
			constants.RedisMetadataSnapshotPrefix,
			userPubkey,
			metadataVersionRanges,
		)
		if err != nil {
			logger.Debugf("%s GetGenkeyList - failed to generate the Metadata batch snapshot: %v", constants.LogPrefixService, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - failed to generate the Metadata batch snapshot: %w", err))
		}
		batchesSnapshotMap[constants.RedisMetadataSnapshotPrefix] = metadataSnapshot

		// Run the query of the first batch (batchIndex = 0)
		genkeyBatches := batchesSnapshotMap[constants.RedisGenkeySnapshotPrefix].Batches
		if len(genkeyBatches) > 0 {
			firstBatch := genkeyBatches[0]
			genKeys, err = s.executeBatchQuery(apiCtx, firstBatch, userPubkey)
			if err != nil {
				logger.Debugf("%s GetGenkeyList - first batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
				return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("GetGenkeyList - first batch query failed: %w", err))
			}
		} else {
			// No batches, return an empty result
			genKeys = []*repo.GenkeyWithEncryptPubkey{}
		}

		logger.Debugf("%s GetGenkeyList - first query finished, client groups: %d, new groups: %d, batches: %d, current page: %d",
			constants.LogPrefixService, len(clientGroupIDs), len(newGroupIDs), len(genkeyBatches), len(genKeys))
	}

	// Build the response
	genkeyList := make([]res.GenkeyItem, len(genKeys))
	for i, key := range genKeys {
		genkeyList[i] = res.GenkeyItem{
			GroupID:       key.GroupID,
			EncryptedKey:  key.EncryptedKey,
			EncryptPubkey: key.EncryptPubkey, // use the member_encrypt_pubkey obtained from the change_log table
			GenkeyVer:     int(key.Ver),
		}
	}

	response := &res.GenkeyListResponse{
		GenkeyList: genkeyList,
	}

	// Determine whether there is a next page: check whether there is a next batch
	var hasNextBatch bool
	if params.Index != nil {
		// Paged request: check whether there is a next batch
		batchIndex, _ := infra.ParseBatchIndex(*params.Index)
		if batchesSnapshot != nil {
			hasNextBatch = batchIndex+1 < len(batchesSnapshot.Batches)
		}
	} else {
		// First request: check whether there is a next batch (number of batches > 1)
		if snapshot, err := s.redis.GetGenkeyBatches(params.RequestID); err == nil && len(snapshot.Batches) > 1 {
			hasNextBatch = true
		}
	}

	if hasNextBatch {
		var nextBatchIndex int
		if params.Index != nil {
			currentBatchIndex, _ := infra.ParseBatchIndex(*params.Index)
			nextBatchIndex = currentBatchIndex + 1
		} else {
			nextBatchIndex = 1
		}
		nextIndex := infra.CalculateBatchIndex(nextBatchIndex)
		response.Index = &nextIndex
	}

	logger.Debugf("%s GetGenkeyList - query succeeded, RequestID: %s, CurrentPage: %d, HasMore: %t",
		constants.LogPrefixService, params.RequestID, len(genkeyList), response.Index != nil)

	return response, nil
}

// GetLatestGenkeyList gets the latest GenKey of the user's non-upgraded groups
// Get all groups the user belongs to from the pubkey in the header, and get the encrypted_key data of the highest generation (ver) from group_gen_keys
// Whether a group has been upgraded is judged by whether this ver exists in group_metadata_history
// A transaction is used to guarantee data consistency
func (s *GroupSyncGenkeyService) GetLatestGenkeyList(apiCtx *apicontext.ApiContext) (*res.LatestGenkeyListResponse, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s GetLatestGenkeyList - start querying the user's latest GenKey", constants.LogPrefixService)

	// 1. Get the user pubkey from apiCtx
	userPubkey := apiCtx.GetPubkey()
	if userPubkey == "" {
		logger.Debugf("%s GetLatestGenkeyList - user public key is empty", constants.LogPrefixService)
		return nil, xerror.RequestParamsError
	}

	var latestGenkeys []*repo.GenkeyWithEncryptPubkey
	var result []*repo.GenkeyWithEncryptPubkey
	eventMap := make(map[string]*res.MetadataEvent)
	metadataKeyMap := make(map[string]*repo.GenkeyWithEncryptPubkey)

	// 2. Use a transaction to guarantee data consistency
	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		var err error
		latestGenkeys, err = s.groupKeyRepo.GetLatestGenkeysByMemberOptimizedWithTx(apiCtx, tx, userPubkey)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to query the latest genkey: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Collect in batch all (groupID, ver) that need to be queried
		metadataRequests := make([]repo.MetadataQueryRequest, 0, len(latestGenkeys))
		changeLogRequests := make([]repo.ChangeLogQueryRequest, 0, len(latestGenkeys))
		for _, genkey := range latestGenkeys {
			metadataRequests = append(metadataRequests, repo.MetadataQueryRequest{
				GroupID: genkey.GroupID,
				Ver:     genkey.Ver,
			})
			changeLogRequests = append(changeLogRequests, repo.ChangeLogQueryRequest{
				GroupID:    genkey.GroupID,
				ChangeType: constants.ChangeTypeMetadata,
				Ver:        genkey.Ver,
			})
		}

		logger.Debugf("%s GetLatestGenkeyList - batch query metadata and change logs, Count: %d", constants.LogPrefixService, len(latestGenkeys))

		// Batch query metadata: map[groupID][ver]metadata
		metadataMap, err := s.groupMetadataRepo.BatchGetMetadataByVersionsWithTx(apiCtx, tx, metadataRequests)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to batch query metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Batch query change logs: map[groupID][ver]changeLog
		changeLogMap, err := s.changeLogRepo.BatchGetChangeLogsByGroupVerAndTypeWithTx(apiCtx, tx, changeLogRequests)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to batch query change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Collect the non-upgraded groups that need processing
		type pendingGroupUpgrade struct {
			genkey     *repo.GenkeyWithEncryptPubkey
			genkeyList []*repo.GenkeyWithEncryptPubkey
		}
		pendingGroups := make([]*pendingGroupUpgrade, 0)
		failedGroups := 0 // groups skipped because their genkey query failed (one WARN after the loop)

		for _, genkey := range latestGenkeys {
			// Get the data from the batch query results
			// Note: if the data does not exist in the map, metadata and changeLog stay nil, which is expected behaviour
			var metadata *modelGorm.GroupMetadataHistory
			var changeLog *modelGorm.GroupChangeLog

			if metadataMap[genkey.GroupID] != nil {
				metadata = metadataMap[genkey.GroupID][genkey.Ver]
			}
			if changeLogMap[genkey.GroupID] != nil {
				changeLog = changeLogMap[genkey.GroupID][genkey.Ver]
			}

			// If the latest version already has metadata or a metadata change log, it counts as upgraded and is skipped
			if metadata != nil || changeLog != nil {
				continue
			}

			// Not upgraded: get all genkey records of this user in this group
			genkeyList, err := s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByGroupIDAndMemberWithTx(apiCtx, tx, genkey.GroupID, userPubkey)
			if err != nil {
				logger.Debugf("%s GetLatestGenkeyList - failed to query group genkeys: %v, GroupID: %s, MemberPubkey: %s", constants.LogPrefixService, log.SafeErr(err), genkey.GroupID, logmask.Pubkey(userPubkey))
				failedGroups++
				continue
			}

			pendingGroups = append(pendingGroups, &pendingGroupUpgrade{
				genkey:     genkey,
				genkeyList: genkeyList,
			})
		}

		if failedGroups > 0 {
			logger.Warnf("%s GetLatestGenkeyList - genkey query failed for %d groups, skipped (see DEBUG for the groups)",
				constants.LogPrefixService, failedGroups)
		}
		if len(pendingGroups) == 0 {
			return nil
		}

		// Collect in batch all (groupID, ver) that need to be queried, preallocating capacity for performance
		totalGenkeys := 0
		for _, pg := range pendingGroups {
			totalGenkeys += len(pg.genkeyList)
		}
		genPubkeyRequests := make([]repo.GenPubkeyResult, 0, totalGenkeys)
		for _, pg := range pendingGroups {
			for _, gk := range pg.genkeyList {
				genPubkeyRequests = append(genPubkeyRequests, repo.GenPubkeyResult{
					GroupID: gk.GroupID,
					Ver:     gk.Ver,
				})
			}
		}

		logger.Debugf("%s GetLatestGenkeyList - batch query gen_pubkey, Count: %d", constants.LogPrefixService, len(genPubkeyRequests))

		// Batch query gen_pubkey: map[groupID][ver]genPubkey
		genPubkeyMap, err := s.changeLogRepo.BatchGetGenPubkeysByGroupAndVersWithTx(apiCtx, tx, genPubkeyRequests)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to batch query gen_pubkey: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Collect all valid gen_pubkey
		allGenPubkeys := make([]string, 0)
		for _, verMap := range genPubkeyMap {
			for _, genPubkey := range verMap {
				if genPubkey != "" {
					allGenPubkeys = append(allGenPubkeys, genPubkey)
				}
			}
		}

		logger.Debugf("%s GetLatestGenkeyList - batch query relay events, GenPubkey Count: %d", constants.LogPrefixService, len(allGenPubkeys))

		// Batch query relay events: map[genPubkey]RelayEvent
		relayEventMap, err := s.relayEventRepo.BatchGetLatestMetadataEventsByGenPubkeysWithTx(apiCtx, tx, allGenPubkeys)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to batch query relay events: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Batch query the cache index
		cachePairs := make([]modelGorm.GroupMetadataEventIndex, 0, totalGenkeys)
		cacheSeen := make(map[string]bool, totalGenkeys)
		for _, pg := range pendingGroups {
			for _, gk := range pg.genkeyList {
				key := gk.GroupID + "#" + strconv.FormatInt(gk.Ver, 10)
				if cacheSeen[key] {
					continue
				}
				cacheSeen[key] = true
				cachePairs = append(cachePairs, modelGorm.GroupMetadataEventIndex{
					GroupID: gk.GroupID,
					Ver:     gk.Ver,
				})
			}
		}

		cacheMap, err := s.metadataEventIndexRepo.BatchGetByGroupVersWithTx(apiCtx, tx, cachePairs)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to batch query the metadata event cache: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// Batch query the event_id already in the cache
		eventIDs := make([]string, 0, len(cacheMap))
		for _, cache := range cacheMap {
			if cache != nil && cache.Has3040 && cache.EventID != "" {
				eventIDs = append(eventIDs, cache.EventID)
			}
		}
		eventByIDMap, err := s.relayEventRepo.BatchGetEventsByIDsWithTx(apiCtx, tx, eventIDs)
		if err != nil {
			logger.Debugf("%s GetLatestGenkeyList - failed to batch query event IDs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		cacheUpserts := make(map[string]*modelGorm.GroupMetadataEventIndex)

		// In-memory matching: for each non-upgraded group find the first version that has a relay event
		for _, pg := range pendingGroups {
			var picked *repo.GenkeyWithEncryptPubkey
			var pickedEvent *res.MetadataEvent

			for _, gk := range pg.genkeyList {
				cacheKey := gk.GroupID + "#" + strconv.FormatInt(gk.Ver, 10)
				cache := cacheMap[cacheKey]
				var evt *dto.RelayEvent
				cacheMiss := cache == nil

				if cache != nil {
					if !cache.Has3040 {
						continue
					}
					if cache.EventID != "" {
						evt = eventByIDMap[cache.EventID]
					}
					if evt == nil && cache.GenPubkey != "" {
						evt = relayEventMap[cache.GenPubkey]
					}
					if evt != nil {
						cacheMiss = false
					}
				}

				if cacheMiss {
					// Get gen_pubkey from the batch query results
					genPubkey := ""
					if cache != nil && cache.GenPubkey != "" {
						genPubkey = cache.GenPubkey
					} else if verMap, ok := genPubkeyMap[gk.GroupID]; ok {
						if pk, ok := verMap[gk.Ver]; ok {
							genPubkey = pk
						}
					}
					if genPubkey == "" {
						continue
					}

					// Get the relay event from the batch query results
					if evt == nil {
						evt = relayEventMap[genPubkey]
					}

					now := time.Now().UnixMilli()
					cacheRecord := &modelGorm.GroupMetadataEventIndex{
						GroupID:   gk.GroupID,
						Ver:       gk.Ver,
						GenPubkey: genPubkey,
						Has3040:   evt != nil,
						EventID:   "",
						CheckedAt: now,
						UpdatedAt: now,
					}
					if evt != nil {
						cacheRecord.EventID = evt.ID
					}
					cacheUpserts[cacheKey] = cacheRecord
				}

				if evt == nil {
					continue
				}

				picked = gk
				var tags [][]string
				if err := json.Unmarshal(evt.Tags, &tags); err != nil {
					logger.Warnf("%s GetLatestGenkeyList - failed to parse the tags of the relay event: %v, GroupID: %s, Ver: %d",
						constants.LogPrefixService, log.SafeErr(err), gk.GroupID, gk.Ver)
					continue
				}

				pickedEvent = &res.MetadataEvent{
					Kind:      evt.Kind,
					ID:        evt.ID,
					Pubkey:    evt.Pubkey,
					CreatedAt: evt.CreatedAt,
					Tags:      tags,
					Content:   evt.Content,
					Sig:       evt.Sig,
				}
				break
			}

			if picked != nil && pickedEvent != nil {
				// The top-level fields always use the highest ver of this member in this group (i.e. pg.genkey)
				result = append(result, pg.genkey)
				eventMap[pg.genkey.GroupID] = pickedEvent
				metadataKeyMap[pg.genkey.GroupID] = picked
				logger.Debugf("%s GetLatestGenkeyList - found the latest genkey, GroupID: %s, Ver: %d", constants.LogPrefixService, pg.genkey.GroupID, pg.genkey.Ver)
			}
		}

		if len(cacheUpserts) > 0 {
			batch := make([]*modelGorm.GroupMetadataEventIndex, 0, len(cacheUpserts))
			for _, v := range cacheUpserts {
				batch = append(batch, v)
			}
			if err := s.metadataEventIndexRepo.UpsertBatchWithTx(apiCtx, tx, batch); err != nil {
				logger.Warnf("%s GetLatestGenkeyList - failed to batch write the metadata event cache: %v", constants.LogPrefixService, log.SafeErr(err))
			}
		}

		return nil
	})
	if err != nil {
		return nil, xerror.InternalServerError
	}

	if len(latestGenkeys) == 0 {
		logger.Debugf("%s GetLatestGenkeyList - the user is in no group or has no genkey, returning an empty result", constants.LogPrefixService)
		return &res.LatestGenkeyListResponse{
			GenkeyList: []res.LatestGenkeyItem{},
		}, nil
	}

	logger.Debugf("%s GetLatestGenkeyList - found the number of groups the user participates in: %d", constants.LogPrefixService, len(latestGenkeys))

	// 3. Convert to the response structure
	genkeyList := make([]res.LatestGenkeyItem, 0, len(result))
	for _, genkey := range result {
		event := eventMap[genkey.GroupID]
		metadataKey := metadataKeyMap[genkey.GroupID]
		metadataEncryptedKey := ""
		metadataEncryptPubkey := ""
		if metadataKey != nil {
			metadataEncryptedKey = metadataKey.EncryptedKey
			metadataEncryptPubkey = metadataKey.EncryptPubkey
		}
		genkeyList = append(genkeyList, res.LatestGenkeyItem{
			GroupID:               genkey.GroupID,
			EncryptedKey:          genkey.EncryptedKey,
			EncryptPubkey:         genkey.EncryptPubkey,
			GenkeyVer:             genkey.Ver,
			MetadataEvent:         event,
			MetadataEncryptedKey:  metadataEncryptedKey,
			MetadataEncryptPubkey: metadataEncryptPubkey,
		})
	}

	// 4. Build the response (paging is not supported yet, all results are returned)
	response := &res.LatestGenkeyListResponse{
		GenkeyList: genkeyList,
	}

	logger.Debugf("%s GetLatestGenkeyList - query succeeded, GenkeyCount: %d", constants.LogPrefixService, len(genkeyList))
	return response, nil
}

// SyncGroupByVersion is the single-group version difference sync
// According to the version numbers passed by the client, returns the three kinds of difference data genkey / metadata / member on demand.
func (s *GroupSyncGenkeyService) SyncGroupByVersion(
	apiCtx *apicontext.ApiContext,
	groupID string,
	params req.PostGroupSyncParams,
) (*res.GroupSyncResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s SyncGroupByVersion - start syncing, GroupID: %s", constants.LogPrefixService, groupID)

	userPubkey := apiCtx.GetPubkey()
	if userPubkey == "" {
		logger.Debugf("%s SyncGroupByVersion - user public key is empty", constants.LogPrefixService)
		return nil, xerror.RequestParamsError
	}

	// ========== Check whether the user has left the group ==========
	// Queries with the v_user_left_groups view
	leftGroupInfo, err := s.groupMemberRepo.GetUserLeftGroupInfo(apiCtx, groupID, userPubkey)
	if err != nil {
		logger.Warnf("%s SyncGroupByVersion - failed to query the user's leave status: %v", constants.LogPrefixService, log.SafeErr(err))
		// Continue processing without interruption (for compatibility)
	} else if leftGroupInfo != nil {
		// The user has left the group, return the data at the time point of leaving
		logger.Debugf("%s SyncGroupByVersion - user has left the group, returning the data at the time of leaving, GroupID: %s, UserPubkey: %s, LeftVer: %d",
			constants.LogPrefixService, groupID, logmask.Pubkey(userPubkey), leftGroupInfo.LeftVer)

		// Parse left_info to get the version information at the time of leaving
		var leftInfo dto.MemberLeftInfo
		if len(leftGroupInfo.LeftInfo) > 0 {
			if err := json.Unmarshal(leftGroupInfo.LeftInfo, &leftInfo); err != nil {
				logger.Debugf("%s SyncGroupByVersion - failed to parse left_info: %v", constants.LogPrefixService, log.SafeErr(err))
				return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to parse left_info: %w", err))
			}
		}

		// Get the metadata of the corresponding version according to the metadataVer in left_info
		var metadata *modelGorm.GroupMetadataHistory
		if leftInfo.MetadataVer > 0 {
			// Query the historical metadata with a transaction
			err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
				var queryErr error
				metadata, queryErr = s.groupMetadataRepo.GetMetadataByVersionWithTx(apiCtx, tx, groupID, leftInfo.MetadataVer)
				return queryErr
			})
			if err != nil {
				logger.Debugf("%s SyncGroupByVersion - failed to query the metadata at the time of leaving, Ver: %d, Error: %v",
					constants.LogPrefixService, leftInfo.MetadataVer, log.SafeErr(err))
				return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query the metadata at the time of leaving, Ver: %d, Error: %w", leftInfo.MetadataVer, err))
			}
		} else {
			// Compatible with old data (no left_info or metadataVer is 0)
			metadata, err = s.groupMetadataRepo.GetLatestMetadata(apiCtx, groupID)
			if err != nil {
				logger.Debugf("%s SyncGroupByVersion - failed to query the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
				return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query the latest metadata: %w", err))
			}
		}

		if metadata == nil {
			logger.Debugf("%s SyncGroupByVersion - metadata is empty, GroupID: %s", constants.LogPrefixService, groupID)
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - metadata is empty, GroupID: %s", groupID))
		}

		// Build the response data (using the version numbers at the time of leaving)
		metadataResp := buildMetadataResponse(metadata)

		// Determine the version numbers to use (prefer the versions in left_info, compatible with old data)
		memberVer := leftGroupInfo.LeftVer
		var memberListPtr *[]res.MemberGenkeyItem
		if params.VersionNumber.GetMemberVer() > int64(0) {
			// memberVer > 0, query the user's leave data from the group_members table
			var userMember modelGorm.GroupMember
			err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
				return tx.Where("group_id = ? AND member_pubkey = ? AND left_ver = ?",
					groupID, userPubkey, memberVer).
					First(&userMember).Error
			})

			if err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					logger.Debugf("%s SyncGroupByVersion - failed to query the user's leave record: %v", constants.LogPrefixService, log.SafeErr(err))
					return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query the user's leave record: %w", err))
				}
				// Record not found, log a warning but continue
				logger.Warnf("%s SyncGroupByVersion - user's leave record not found, GroupID: %s, UserPubkey: %s, MemberVer: %d",
					constants.LogPrefixService, groupID, logmask.Pubkey(userPubkey), memberVer)
			} else {

				memberItem := res.MemberGenkeyItem{
					GroupID:   groupID,
					Action:    constants.MemberActionLeft, // leave action
					SortID:    userMember.InsertedAt,      // use the leave time as the sort ID
					MemberVer: memberVer,                  // use the memberVer in left_info
					Pubkey:    userPubkey,                 // the current user
				}

				// If there is an alias, add it to the item
				if userMember.Alias != nil && *userMember.Alias != "" {
					memberItem.Alias = *userMember.Alias
				}

				memberList := []res.MemberGenkeyItem{memberItem}
				memberListPtr = &memberList
				logger.Debugf("%s SyncGroupByVersion - returning the user's leave member item",
					constants.LogPrefixService)
			}
		}

		genkeyVer := leftInfo.GenkeyVer
		if genkeyVer == 0 {
			// Compatible with old data: use LeftVer when there is no GenkeyVer
			genkeyVer = leftGroupInfo.LeftVer
		}

		metadataVer := leftInfo.MetadataVer
		if metadataVer == 0 {
			// Compatible with old data: use the latest version when there is no MetadataVer
			metadataVer = metadata.Ver
		}

		resp := &res.GroupSyncResponseData{
			GroupID: groupID,
			VersionNumber: res.VersionNumber{
				MemberVer:   memberVer,
				GenkeyVer:   genkeyVer,
				MetadataVer: metadataVer,
			},
			Metadata:   &metadataResp,
			MemberList: memberListPtr, // a pointer, may be nil or contain the user's leave item
		}

		// Return the user's highest generation genkey (the version at the time of leaving)
		versionRanges := map[string]infra.VersionRange{
			groupID: {
				FromVer: int(genkeyVer - 1), // starting from the version before leaving
				ToVer:   int(genkeyVer),     // up to the version at the time of leaving
			},
		}
		genkeys, err := s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByVersionRanges(apiCtx, versionRanges, userPubkey, 0, -1)
		if err != nil {
			logger.Debugf("%s SyncGroupByVersion - failed to query the genkey at the time of leaving, GroupID: %s, Error: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query the genkey at the time of leaving, GroupID: %s, Error: %w", groupID, err))
		}

		if len(genkeys) > 0 {
			genkeyItems := make([]res.GenkeyItem, 0, len(genkeys))
			for _, key := range genkeys {
				genkeyItems = append(genkeyItems, res.GenkeyItem{
					GroupID:       groupID,
					EncryptedKey:  key.EncryptedKey,
					EncryptPubkey: metadata.EncryptPubkeyForMetadata,
					GenkeyVer:     int(key.Ver),
				})
			}
			resp.GenkeyList = &genkeyItems
			logger.Debugf("%s SyncGroupByVersion - returning the genkey count at the time of leaving: %d", constants.LogPrefixService, len(genkeyItems))
		}

		logger.Debugf("%s SyncGroupByVersion - data at the time of leaving returned, MemberVer: %d, GenkeyVer: %d, MetadataVer: %d, GenkeyCount: %d",
			constants.LogPrefixService, memberVer, genkeyVer, metadataVer, len(genkeys))
		return resp, nil
	}

	// The user is still in the group, continue with normal processing
	group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s SyncGroupByVersion - group does not exist, GroupID: %s", constants.LogPrefixService, groupID)
			return nil, xerror.GroupNotFound
		}
		logger.Debugf("%s SyncGroupByVersion - failed to query group, GroupID: %s, Error: %v", constants.LogPrefixService, groupID, log.SafeErr(err))
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query group, GroupID: %s, Error: %w", groupID, err))
	}

	activeMember, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, userPubkey)
	if err != nil {
		logger.Debugf("%s SyncGroupByVersion - failed to query member status, GroupID: %s, Pubkey: %s, Error: %v",
			constants.LogPrefixService, groupID, logmask.Pubkey(userPubkey), log.SafeErr(err))
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query member status, GroupID: %s, Pubkey: %s, Error: %w", groupID, logmask.Pubkey(userPubkey), err))
	}
	if activeMember == nil {
		logger.Debugf("%s SyncGroupByVersion - no permission to access, GroupID: %s, Pubkey: %s",
			constants.LogPrefixService, groupID, logmask.Pubkey(userPubkey))
		return nil, xerror.PermissionDenied
	}

	adminList := parseAdminList(group.AdminList)
	adminMap := make(map[string]bool, len(adminList))
	for _, admin := range adminList {
		adminMap[admin] = true
	}

	clientMemberVer := params.VersionNumber.GetMemberVer()
	clientGenkeyVer := params.VersionNumber.GetGenkeyVer()
	clientMetadataVer := params.VersionNumber.GetMetadataVer()

	resp := &res.GroupSyncResponseData{
		GroupID: groupID,
		VersionNumber: res.VersionNumber{
			MemberVer:   group.MemberVer,
			GenkeyVer:   group.GenkeyVer,
			MetadataVer: group.MetadataVer,
		},
	}

	// genkey difference: return the user's own genkey list by version range
	if clientGenkeyVer <= group.GenkeyVer {
		versionRanges := map[string]infra.VersionRange{
			groupID: {
				FromVer: int(clientGenkeyVer),
				ToVer:   int(group.GenkeyVer),
			},
		}

		genkeys, err := s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByVersionRanges(apiCtx, versionRanges, userPubkey, 0, -1)
		if err != nil {
			logger.Debugf("%s SyncGroupByVersion - failed to query the genkey difference, GroupID: %s, Error: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query the genkey difference, GroupID: %s, Error: %w", groupID, err))
		}

		genkeyItems := make([]res.GenkeyItem, 0, len(genkeys))
		for _, key := range genkeys {
			genkeyItems = append(genkeyItems, res.GenkeyItem{
				GroupID:       groupID,
				EncryptedKey:  key.EncryptedKey,
				EncryptPubkey: key.EncryptPubkey,
				GenkeyVer:     int(key.Ver),
			})
		}
		resp.GenkeyList = &genkeyItems
	}

	// metadata difference: return the latest generation metadata + owner + adminList
	if clientMetadataVer <= group.MetadataVer {
		metadata, err := s.groupMetadataRepo.GetLatestMetadata(apiCtx, groupID)
		if err != nil {
			logger.Debugf("%s SyncGroupByVersion - failed to query metadata, GroupID: %s, Error: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query metadata, GroupID: %s, Error: %w", groupID, err))
		}
		if metadata == nil {
			logger.Debugf("%s SyncGroupByVersion - metadata is empty, GroupID: %s", constants.LogPrefixService, groupID)
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - metadata is empty, GroupID: %s", groupID))
		}

		owner := group.OwnerPubkey
		metadataResp := buildMetadataResponse(metadata)
		adminListCopy := make([]string, len(adminList))
		copy(adminListCopy, adminList)
		if len(adminListCopy) == 0 {
			adminListCopy = []string{}
		}

		resp.Owner = &owner
		resp.Metadata = &metadataResp
		resp.AdminList = &adminListCopy
	}

	// member difference: member join / leave changes within the version range (memberVer=0 is treated as full)
	// Use GetMemberChangesByVersionRange to unify the member query logic (consistent with the Member List API)
	if clientMemberVer <= group.MemberVer {
		memberChanges, err := s.groupMemberRepo.GetMemberChangesByVersionRange(apiCtx, groupID, clientMemberVer, group.MemberVer, userPubkey)
		if err != nil {
			logger.Debugf("%s SyncGroupByVersion - failed to query the member difference, GroupID: %s, Error: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("SyncGroupByVersion - failed to query the member difference, GroupID: %s, Error: %w", groupID, err))
		}

		memberItems := convertMemberChanges(group, adminMap, memberChanges)
		resp.MemberList = &memberItems
	}

	logger.Debugf("%s SyncGroupByVersion - sync succeeded, GroupID: %s, ReturnGenkey=%t, ReturnMetadata=%t, ReturnMember=%t",
		constants.LogPrefixService, groupID, resp.GenkeyList != nil, resp.Metadata != nil, resp.MemberList != nil)

	return resp, nil
}

// ==================== Genkey management methods ====================

// GenkeyUpdate updates the group Genkey (operation by the group owner / admins)
//
// Description:
//
//	Updates the group's genkey; similar to AddMember but without adding or removing members, only the genkey of all members is updated
//
// Permission requirements:
//   - the operator must be the group owner or an admin
//
// Main flow:
//  1. Verify the operator permissions (group owner or admin)
//  2. Calculate the new version numbers with the version number strategy
//  3. In the transaction:
//     a) batch insert the group_gen_keys table (the new genkeys of all members)
//     b) insert into the group_metadata_history table
//     c) update the group_client_gen_keys table
//     d) update the version numbers of the groups table
//     e) record the change log (group_change_log table)
//     f) send Nostr events asynchronously
//     g) send Switchboard notifications concurrently
//  4. Build the response data
//
// Parameters:
//   - apiCtx: API context (contains the operator pubkey)
//   - groupID: group ID
//   - params: Genkey update request parameters
//
// Returns:
//   - res.PostGenkeyUpdateResponseData: response data
//   - error: error information
func (s *GroupSyncGenkeyService) GenkeyUpdate(apiCtx *apicontext.ApiContext, groupID string, params req.PostGenkeyUpdateParams) (res.PostGenkeyUpdateResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	var response res.PostGenkeyUpdateResponseData

	// Get the operator public key
	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s GenkeyUpdate - operator public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	logger.Debugf("%s GenkeyUpdate - start updating genkey | GroupID: %s | Operator: %s | GenkeyCount: %d",
		constants.LogPrefixService, groupID, logmask.Pubkey(operatorPubkey), len(params.MemberGenkeyList))

	// Validate the limit on the number of genkeys updated in batch
	if len(params.MemberGenkeyList) > constants.GroupMemberLimit {
		logger.Debugf("%s GenkeyUpdate - batch update genkey count exceeds the limit | Count: %d | Limit: %d",
			constants.LogPrefixService, len(params.MemberGenkeyList), constants.GroupMemberLimit)
		return response, xerror.BatchSizeLimitExceeded
	}

	var newMemberVer, newGenkeyVer, newMetadataVer int64
	var group *modelGorm.Group

	// Used to send pushes asynchronously outside the transaction
	var targetPubkeys map[string]*MemberWithKey
	var message dto.Message[res.PostGenkeyUpdateResponseData]

	// 1. Run all database operations in the transaction
	err := s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 1.1 Lock the group and query it (moved inside the transaction)
		lockedGroup, err := s.groupRepo.GetByGroupIDWithLock(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		group = lockedGroup

		// 1.2 Permission validation: check whether the group owner or an admin
		isOwner := group.OwnerPubkey == operatorPubkey
		isAdmin := false
		if !isOwner {
			groupRole, err := s.groupRoleRepo.GetGroupRoleByGroupIDAndMemberPubkey(apiCtx, groupID, operatorPubkey)
			if err != nil {
				logger.Debugf("%s GenkeyUpdate - failed to query role: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			isAdmin = groupRole != nil && groupRole.RoleID == constants.RoleAdmin
		}

		if !isOwner && !isAdmin {
			logger.Debugf("%s GenkeyUpdate - operator is neither the group owner nor an admin, OperatorPubkey: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
			return xerror.PermissionDenied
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
			logger.Debugf("%s GenkeyUpdate - version mismatch, GroupID: %s, Mismatch: %+v",
				constants.LogPrefixService, groupID, mismatchVersions)
			return xerror.NewVersionMismatchWithDataError(mismatchVersions)
		}

		// 1.4 Calculate the new version numbers
		newMemberVer, newGenkeyVer, newMetadataVer = CalculateAllVersions(constants.ActionGenkeyUpdate, group)

		// 1.5 Batch process the group_gen_keys records (update the keys of all members in full)
		traceID := apiCtx.GetTraceId()
		genKeys := make([]*modelGorm.GroupGenKey, 0, len(params.MemberGenkeyList))

		// Save operatorGenkey for the HTTP response
		var operatorGenkeyResponse *res.GenkeyResponse

		// Build the targetPubkeys map in advance (several tasks done in one loop)
		targetPubkeys = make(map[string]*MemberWithKey, len(params.MemberGenkeyList))

		for _, memberGenkey := range params.MemberGenkeyList {
			// 1. Build genKey
			genKey := &modelGorm.GroupGenKey{
				TraceID:      traceID,
				GroupID:      groupID,
				Ver:          newGenkeyVer,
				MemberPubkey: memberGenkey.Pubkey,
				EncryptedKey: memberGenkey.EncryptedKey,
			}
			genKeys = append(genKeys, genKey)

			// 2. Find the operator genkey
			if memberGenkey.Pubkey == operatorPubkey {
				operatorGenkeyResponse = &res.GenkeyResponse{
					EncryptedKey:  memberGenkey.EncryptedKey,
					EncryptPubkey: operatorPubkey,
				}
			}

			// 3. Build targetPubkeys in advance (the Member field is nil at first)
			targetPubkeys[memberGenkey.Pubkey] = &MemberWithKey{
				Member:         nil, // filled in later
				EncryptedKey:   memberGenkey.EncryptedKey,
				OperatorPubkey: operatorPubkey,
			}
		}

		// Batch insert all genkeys
		if err := s.groupKeyRepo.BatchCreateGenKeysWithTx(apiCtx, tx, genKeys); err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to batch create genkeys | GroupID: %s | Count: %d | Error: %v",
				constants.LogPrefixService, groupID, len(genKeys), log.SafeErr(err))
			return err
		}
		logger.Debugf("%s GenkeyUpdate - genkeys batch created | GroupID: %s | Count: %d | NewVer: %d",
			constants.LogPrefixService, groupID, len(genKeys), newGenkeyVer)

		// 1.6 Create / query the group_metadata_history record (handles duplicate inserts)
		// First query the latest metadata history (inside the transaction to ensure consistency)
		latestMetadata, err := s.groupMetadataRepo.GetLatestMetadataWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to get the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return xerror.WithCause(xerror.DatabaseError, fmt.Errorf("GenkeyUpdate - failed to get the latest metadata: %w", err))
		}

		nameEnc, pictureEnc, noticeEnc := extractMetadataFields(params.Metadata.EncryptedMetadata)

		// Handle the BurnAfterRead inheritance and override logic
		burnAfterReadJSON, err := inheritBurnAfterRead(latestMetadata, params.Metadata.BurnAfterRead)
		if err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to serialize BurnAfterRead: %v", constants.LogPrefixService, log.SafeErr(err))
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

		// Query the existing metadata
		existingMetadata, err := s.groupMetadataRepo.GetMetadataByVersionWithTx(apiCtx, tx, groupID, newMetadataVer)
		if err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to query the existing metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}
		if existingMetadata == nil {
			// Try to insert; if it already exists use the record in the database
			_, err = s.groupMetadataRepo.CreateWithTx(apiCtx, tx, metadataHistory)
			if err != nil {
				// Return other errors directly
				logger.Debugf("%s GenkeyUpdate - failed to create metadata history: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 1.7 Update the group_client_gen_keys record
		if s.acceptClientGenKey(params.Metadata.EncryptedGenkeyWithClientKey) { // not saved when the switch is on
			clientGenKey := &modelGorm.GroupClientGenKey{
				GroupID:       groupID,
				Ver:           newGenkeyVer,
				EncryptPubkey: operatorPubkey,
				EncryptedKey:  params.Metadata.EncryptedGenkeyWithClientKey,
				TraceID:       &traceID,
			}
			if err := s.groupKeyRepo.SaveClientGenKeyWithTx(apiCtx, tx, clientGenKey); err != nil {
				logger.Debugf("%s GenkeyUpdate - failed to save client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		// 1.8 Update the version numbers of the groups table
		if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, newGenkeyVer, newMetadataVer); err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to update the version numbers of the groups table: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, false); err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to update unhandled status: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 1.9 Validate gen_pubkey uniqueness
		tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
		if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, group.GenkeyVer+1); err != nil {
			return err
		}

		// 1.10 Batch write the group_change_log table
		changeInfos := GetChangedVersions(constants.ActionGenkeyUpdate, group)

		changeLogs := make([]modelGorm.GroupChangeLog, 0, len(changeInfos))
		payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionGenkeyUpdate}))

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
			logger.Debugf("%s GenkeyUpdate - failed to batch write change logs: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.6 Store and send the Nostr events in the transaction (delegated to GroupService)
		if err := s.groupService.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		// 3.7 Get the group members
		groupMembers, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
		if err != nil {
			logger.Debugf("%s GenkeyUpdate - failed to query group members | GroupID: %s | Error: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s GenkeyUpdate - active members queried | GroupID: %s | ActiveMemberCount: %d",
			constants.LogPrefixService, groupID, len(groupMembers))

		// 3.8 Fill in the Member field of targetPubkeys (using the O(1) lookup of the map)
		for _, member := range groupMembers {
			if memberWithKey, exists := targetPubkeys[member.MemberPubkey]; exists {
				memberWithKey.Member = member
			}
		}
		logger.Debugf("%s GenkeyUpdate - targetPubkeys populated | GroupID: %s | TargetCount: %d",
			constants.LogPrefixService, groupID, len(targetPubkeys))

		// 3.9 Build the response data (inside the transaction, used later for pushes and the HTTP response)
		responseData := res.PostGenkeyUpdateResponseData{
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
			},
			Genkey: operatorGenkeyResponse, // operator genkey for the HTTP response, overwritten per member's needs when pushing
		}

		// 3.10 Build the push messages (prepared inside the transaction, sent later outside the transaction)
		message = dto.Message[res.PostGenkeyUpdateResponseData]{
			Action: constants.ActionGenkeyUpdate,
			Data:   responseData,
		}

		// Save responseData for use outside the transaction
		response = responseData
		response.Genkey = operatorGenkeyResponse

		return nil
	})
	if err != nil {
		logger.Debugf("%s GenkeyUpdate - failed to update genkey | GroupID: %s | Operator: %s | Error: %v",
			constants.LogPrefixService, groupID, logmask.Pubkey(operatorPubkey), log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, send pushes asynchronously (without waiting for the result)
	if len(targetPubkeys) > 0 {
		logger.Debugf("%s GenkeyUpdate - preparing to send Switchboard notifications asynchronously | GroupID: %s | target members: %d | Action: %s | Operator: %s",
			constants.LogPrefixService, groupID, len(targetPubkeys), constants.ActionGenkeyUpdate, logmask.Pubkey(operatorPubkey))

		// When the number of target members is small, print the detailed member list (convenient for investigation)
		if len(targetPubkeys) <= 10 {
			logger.Debugf("%s GenkeyUpdate - target member details (TargetCount: %d):", constants.LogPrefixService, len(targetPubkeys))
			idx := 1
			for pubkey, mwk := range targetPubkeys {
				hasKey := "yes"
				if mwk.EncryptedKey == "" {
					hasKey = "no"
				}
				hasMember := "yes"
				if mwk.Member == nil {
					hasMember = "no"
				}
				logger.Debugf("%s GenkeyUpdate -   [%d] Pubkey: %s | EncryptedKey: %s | Member: %s | Operator: %s",
					constants.LogPrefixService, idx, logmask.Pubkey(pubkey), hasKey, hasMember, logmask.Pubkey(mwk.OperatorPubkey))
				idx++
			}
		}

		s.groupService.switchboardHelper.SendSwitchboardNotificationAsync(apiCtx, targetPubkeys, message)
	} else {
		logger.Debugf("%s GenkeyUpdate - no target members, skipping the Switchboard notification | GroupID: %s",
			constants.LogPrefixService, groupID)
	}

	logger.Debugf("%s GenkeyUpdate - genkey updated | GroupID: %s | Owner: %s | version change [Member: %d->%d, Genkey: %d->%d, Metadata: %d->%d]",
		constants.LogPrefixService, groupID, logmask.Pubkey(group.OwnerPubkey),
		group.MemberVer, newMemberVer, group.GenkeyVer, newGenkeyVer, group.MetadataVer, newMetadataVer)
	return response, nil
}

func parseAdminList(adminListJSON datatypes.JSON) []string {
	if len(adminListJSON) == 0 {
		return []string{}
	}

	var adminList []string
	if err := json.Unmarshal(adminListJSON, &adminList); err != nil {
		return []string{}
	}
	if adminList == nil {
		return []string{}
	}

	return adminList
}

func buildMetadataResponse(metadata *modelGorm.GroupMetadataHistory) res.GroupMetadataResponse {
	resp := res.GroupMetadataResponse{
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
	}

	// Deserialize the BurnAfterRead field
	if metadata.BurnAfterRead != nil {
		var burnAfterRead res.BurnAfterReadResponse
		if err := json.Unmarshal(metadata.BurnAfterRead, &burnAfterRead); err == nil {
			resp.BurnAfterRead = &burnAfterRead
		}
	}

	return resp
}

func convertMemberChanges(
	group *modelGorm.Group,
	adminMap map[string]bool,
	changes []*repo.MemberChangeInfo,
) []res.MemberGenkeyItem {
	items := make([]res.MemberGenkeyItem, 0, len(changes))
	for _, change := range changes {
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

		// Determine the role
		role := ""
		if change.MemberPubkey == group.OwnerPubkey {
			role = constants.RoleOwnerNameEn
		} else if adminMap[change.MemberPubkey] {
			role = constants.RoleAdminNameEn
		}

		item := res.MemberGenkeyItem{
			GroupID:   group.GroupID,
			Action:    action,
			SortID:    change.SortID,
			MemberVer: group.MemberVer,
			Pubkey:    change.MemberPubkey,
			Status:    change.Status,
			Role:      role,
		}
		if change.Alias != nil && *change.Alias != "" {
			item.Alias = *change.Alias
		}

		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Action != items[j].Action {
			return items[i].Action < items[j].Action
		}
		if items[i].SortID != items[j].SortID {
			return items[i].SortID < items[j].SortID
		}
		return items[i].Pubkey < items[j].Pubkey
	})

	return items
}

// ==================== Helper functions ====================

// findNewGroupIDs finds the list of new group IDs that the client did not send
// Logic: query all groups the user actually participates in and find the group IDs the client did not send
func (s *GroupSyncGenkeyService) findNewGroupIDs(apiCtx *apicontext.ApiContext, userPubkey string, clientGroupList []req.GroupGenkey) ([]string, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s findNewGroupIDs - start finding new groups, UserPubkey: %s, ClientGroups: %d",
		constants.LogPrefixService, logmask.Pubkey(userPubkey), len(clientGroupList))

	// 1. Query all groups the user actually participates in (including groups already left)
	userGroups, err := s.groupMemberRepo.GetActiveGroupsByMember(apiCtx, userPubkey)
	if err != nil {
		logger.Debugf("%s findNewGroupIDs - failed to query the user's groups: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	leftGroups, err := s.groupMemberRepo.GetUserLeftGroups(apiCtx, userPubkey)
	if err != nil {
		logger.Debugf("%s findNewGroupIDs - failed to query the groups the user has left: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 2. Build the set of the client's group IDs
	clientGroupMap := make(map[string]bool)
	for _, group := range clientGroupList {
		clientGroupMap[group.GroupID] = true
	}

	// 3. Find the group IDs the client did not send
	var newGroupIDs []string
	seen := make(map[string]struct{})
	for _, userGroup := range userGroups {
		if !clientGroupMap[userGroup.GroupID] {
			if _, exists := seen[userGroup.GroupID]; !exists {
				newGroupIDs = append(newGroupIDs, userGroup.GroupID)
				seen[userGroup.GroupID] = struct{}{}
			}
		}
	}
	for _, leftGroup := range leftGroups {
		if !clientGroupMap[leftGroup.GroupID] {
			if _, exists := seen[leftGroup.GroupID]; !exists {
				newGroupIDs = append(newGroupIDs, leftGroup.GroupID)
				seen[leftGroup.GroupID] = struct{}{}
			}
		}
	}

	logger.Debugf("%s findNewGroupIDs - found new groups: %d", constants.LogPrefixService, len(newGroupIDs))
	return newGroupIDs, nil
}

// sortGenKeysWithEncryptPubkeyByInsertTime sorts the genkey list with EncryptPubkey in descending insertion time
func sortGenKeysWithEncryptPubkeyByInsertTime(genKeys []*repo.GenkeyWithEncryptPubkey) {
	sort.Slice(genKeys, func(i, j int) bool {
		a, b := genKeys[i].GroupGenKey, genKeys[j].GroupGenKey
		// In descending inserted_at, and in descending id when the time is the same
		if a.InsertedAt != b.InsertedAt {
			return a.InsertedAt > b.InsertedAt // later insertion time comes first
		}
		return a.ID > b.ID // when the time is the same, the larger ID comes first
	})
}

// GroupGenkeyStats is the group genkey statistics
type GroupGenkeyStats struct {
	GroupID string
	Count   int64
}

// executeBatchQuery runs a batch query
func (s *GroupSyncGenkeyService) executeBatchQuery(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]*repo.GenkeyWithEncryptPubkey, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s executeBatchQuery - run batch query, BatchIndex: %d, BatchType: %s, Groups: %d",
		constants.LogPrefixService, batchInfo.BatchIndex, batchInfo.BatchType, len(batchInfo.GroupIDs))

	var genKeys []*repo.GenkeyWithEncryptPubkey
	var err error

	// Check whether there are version ranges (incremental query)
	if len(batchInfo.VersionRanges) > 0 {
		// Use the version ranges for the incremental query
		if batchInfo.BatchType == constants.BatchTypeLarge {
			// Large batch: paged version range query of a single group
			genKeys, err = s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByVersionRanges(
				apiCtx,
				batchInfo.VersionRanges,
				userPubkey,
				batchInfo.PageOffset,
				batchInfo.PageSize,
			)
		} else {
			// Small batch: version range query of several groups
			genKeys, err = s.executeSmallBatchQueryWithVersionRanges(apiCtx, batchInfo, userPubkey)
		}
	} else {
		// The old full query logic (backward compatible)
		if batchInfo.BatchType == constants.BatchTypeLarge {
			// Large batch: paged query of a single group
			genKeys, err = s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByGroupIDsAndMember(
				apiCtx,
				[]string{batchInfo.SingleGroupID},
				userPubkey,
				batchInfo.PageOffset,
				batchInfo.PageSize,
			)
		} else {
			// Small batch: query of several groups, with a limit per group
			genKeys, err = s.executeSmallBatchQuery(apiCtx, batchInfo, userPubkey)
		}
	}

	if err != nil {
		logger.Debugf("%s executeBatchQuery - batch query failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s executeBatchQuery - batch query succeeded, actually returned: %d", constants.LogPrefixService, len(genKeys))
	return genKeys, nil
}

// executeSmallBatchQuery runs a small batch query (several groups)
func (s *GroupSyncGenkeyService) executeSmallBatchQuery(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]*repo.GenkeyWithEncryptPubkey, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Small batch: query all keys of all groups directly (no need to limit the number per group)
	genKeys, err := s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByGroupIDsAndMember(
		apiCtx,
		batchInfo.GroupIDs,
		userPubkey,
		0,  // from the start
		-1, // get all data (because a small batch itself never exceeds the paging limit)
	)
	if err != nil {
		logger.Debugf("%s executeSmallBatchQuery - small batch query failed, GroupCount: %d, Error: %v",
			constants.LogPrefixService, len(batchInfo.GroupIDs), log.SafeErr(err))
		return nil, err
	}

	// Sort by insertion time to ensure consistency
	sortGenKeysWithEncryptPubkeyByInsertTime(genKeys)
	logger.Debugf("%s executeSmallBatchQuery - small batch query finished, Groups: %d, TotalResults: %d",
		constants.LogPrefixService, len(batchInfo.GroupIDs), len(genKeys))

	return genKeys, nil
}

// executeSmallBatchQueryWithVersionRanges runs a small batch query (several groups, using version ranges)
func (s *GroupSyncGenkeyService) executeSmallBatchQueryWithVersionRanges(apiCtx *apicontext.ApiContext, batchInfo infra.BatchInfo, userPubkey string) ([]*repo.GenkeyWithEncryptPubkey, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Version range query of a small batch: filter directly by the version ranges
	genKeys, err := s.groupKeyRepo.GetGenkeysWithEncryptPubkeyByVersionRanges(
		apiCtx,
		batchInfo.VersionRanges,
		userPubkey,
		0,  // from the start
		-1, // get all data (because a small batch itself never exceeds the paging limit)
	)
	if err != nil {
		logger.Debugf("%s executeSmallBatchQueryWithVersionRanges - small batch version range query failed, GroupCount: %d, Error: %v",
			constants.LogPrefixService, len(batchInfo.GroupIDs), log.SafeErr(err))
		return nil, err
	}

	// Sort by insertion time to ensure consistency
	sortGenKeysWithEncryptPubkeyByInsertTime(genKeys)
	logger.Debugf("%s executeSmallBatchQueryWithVersionRanges - small batch version range query finished, Groups: %d, TotalResults: %d",
		constants.LogPrefixService, len(batchInfo.GroupIDs), len(genKeys))

	return genKeys, nil
}

// buildVersionRanges builds the version range map (for incremental queries)
func (s *GroupSyncGenkeyService) buildVersionRanges(apiCtx *apicontext.ApiContext, groupVersions []infra.GroupVersionInfo, newGroupIDs []string) (map[string]infra.VersionRange, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s buildVersionRanges - build version ranges, client groups: %d, new groups: %d", constants.LogPrefixService, len(groupVersions), len(newGroupIDs))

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
		logger.Debugf("%s buildVersionRanges - failed to batch get group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return nil, err
	}

	// 1. Handle the groups sent by the client (incremental query)
	for _, groupVersion := range groupVersions {
		group, exists := groupMap[groupVersion.GroupID]
		if !exists || group == nil {
			// The group does not exist, skip
			logger.Debugf("%s buildVersionRanges - group does not exist, GroupID: %s", constants.LogPrefixService, groupVersion.GroupID)
			continue
		}

		latestVersion := int(group.GenkeyVer)

		// If the server has a newer version, add it to the version ranges
		if latestVersion > int(groupVersion.VersionNumber.GenkeyVer) {
			versionRanges[groupVersion.GroupID] = infra.VersionRange{
				GroupID: groupVersion.GroupID,
				FromVer: int(groupVersion.VersionNumber.GenkeyVer), // the client's current version
				ToVer:   latestVersion,                             // the latest server version
			}
		}
	}

	// 2. Handle the new groups (full query: starting from 0)
	for _, groupID := range newGroupIDs {
		group, exists := groupMap[groupID]
		if !exists || group == nil {
			// The group does not exist, skip
			logger.Debugf("%s buildVersionRanges - new group does not exist, GroupID: %s", constants.LogPrefixService, groupID)
			continue
		}

		latestVersion := int(group.GenkeyVer)

		// New group: from version 1 to the latest version (FromVer is an exclusive lower bound)
		if latestVersion > 0 {
			versionRanges[groupID] = infra.VersionRange{
				GroupID: groupID,
				FromVer: 0,             // the start version is set to 0 (exclusive), so the actual delivery starts from version 1
				ToVer:   latestVersion, // up to the latest version (inclusive)
			}
		}
	}

	logger.Debugf("%s buildVersionRanges - version ranges built, groups to update: %d", constants.LogPrefixService, len(versionRanges))
	return versionRanges, nil
}

// createAndCacheIncrementalBatches creates incremental batches based on version ranges and caches them in Redis
func (s *GroupSyncGenkeyService) createAndCacheIncrementalBatches(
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

	// 1. Estimate the number of genkeys of each group within the given version range
	groupStats, err := s.getIncrementalGroupGenkeyStats(apiCtx, versionRanges)
	if err != nil {
		logger.Debugf("%s createAndCacheIncrementalBatches - failed to estimate the group genkey statistics: %v", constants.LogPrefixService, log.SafeErr(err))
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

// getIncrementalGroupGenkeyStats gets the incremental group genkey statistics (based on version ranges)
func (s *GroupSyncGenkeyService) getIncrementalGroupGenkeyStats(apiCtx *apicontext.ApiContext, versionRanges map[string]infra.VersionRange) ([]GroupGenkeyStats, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Estimate the incremental genkey count of each group based on the version ranges
	// Business rule: for each genkeyVer of each group, each user has exactly one genkey
	// Note: ToVer - FromVer is the upper bound of the genkey difference of this user in this group
	//      if the user leaves the group in the middle of the version range, the actual number is less than this estimate

	stats := make([]GroupGenkeyStats, 0, len(versionRanges))
	for groupID, versionRange := range versionRanges {
		// Calculate the upper-bound estimate of the version range: there can be at most this many genkeys
		versionDiff := versionRange.ToVer - versionRange.FromVer
		if versionDiff <= 0 {
			continue
		}

		// Use the version difference as the upper-bound estimate (the actual query may return fewer)
		estimatedCount := int64(versionDiff)

		stats = append(stats, GroupGenkeyStats{
			GroupID: groupID,
			Count:   estimatedCount,
		})
	}

	logger.Debugf("%s getIncrementalGroupGenkeyStats - incremental statistics finished, Groups: %d", constants.LogPrefixService, len(stats))
	return stats, nil
}

// createIncrementalBatches creates incremental batches based on version ranges
func (s *GroupSyncGenkeyService) createIncrementalBatches(groupStats []GroupGenkeyStats, versionRanges map[string]infra.VersionRange) []infra.BatchInfo {
	var batches []infra.BatchInfo
	batchIndex := 0

	// Define the lower and upper bounds of the page size
	const minPageSize = constants.GenkeyIncrementalMinBatchSize // minimum batch size
	const maxPageSize = constants.GenkeyIncrementalMaxBatchSize // maximum batch size

	// Sort by the number of group genkeys (larger first)
	sort.Slice(groupStats, func(i, j int) bool {
		return groupStats[i].Count > groupStats[j].Count
	})

	var smallGroups []GroupGenkeyStats

	for _, stat := range groupStats {
		versionRange := versionRanges[stat.GroupID]

		if stat.Count > int64(maxPageSize) {
			// Large group: exceeds the limit, needs paged queries (the version range stays complete, paging through offset+limit)
			pagesNeeded := int(stat.Count+int64(maxPageSize)-1) / maxPageSize // round up

			for page := 0; page < pagesNeeded; page++ {
				offset := page * maxPageSize
				actualPageSize := maxPageSize
				if offset+maxPageSize > int(stat.Count) {
					actualPageSize = int(stat.Count) - offset // the last page may be smaller
				}

				// All pages use the complete version range, paged by the database offset+limit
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

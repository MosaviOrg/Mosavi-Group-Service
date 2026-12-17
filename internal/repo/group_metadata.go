package repo

import (
	"errors"
	"strings"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"gorm.io/gorm"
)

type GroupMetadataRepo struct {
	db *infra.Client
}

func NewGroupMetadataRepo(db *infra.Client) *GroupMetadataRepo {
	return &GroupMetadataRepo{db: db}
}

// GetGroupByID gets the group information from the groups table by group ID
func (r *GroupMetadataRepo) GetGroupByID(ctx *apicontext.ApiContext, groupID string) (*modelGorm.Group, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataRepo.GetGroupByID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var group modelGorm.Group
	if err := r.db.DB.Where("group_id = ?", groupID).First(&group).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupMetadataRepo.GetGroupByID - group does not exist", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupMetadataRepo.GetGroupByID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupMetadataRepo.GetGroupByID - query succeeded", constants.LogPrefixRepo)
	return &group, nil
}

// CreateWithTx creates the metadata history using an external transaction
// Returns the complete metadata after insertion (including the database-generated ID and other fields)
func (r *GroupMetadataRepo) CreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, metadata *modelGorm.GroupMetadataHistory) (*modelGorm.GroupMetadataHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateWithTx - create metadata history, GroupID: %s, Ver: %d", constants.LogPrefixRepo, metadata.GroupID, metadata.Ver)

	// Store the TraceID
	traceID := subCtx.GetTraceId()
	metadata.TraceID = &traceID

	if err := tx.Create(metadata).Error; err != nil {
		logger.Debugf("%s CreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s CreateWithTx - create succeeded, ID: %d, InsertedAt: %d", constants.LogPrefixRepo, metadata.ID, metadata.InsertedAt)
	return metadata, nil
}

// GetMetadataHistoryByGroupIDAndVer gets the metadata history by GroupID and version number
func (r *GroupMetadataRepo) GetMetadataHistoryByGroupIDAndVer(ctx *apicontext.ApiContext, groupID string, ver int64) (*modelGorm.GroupMetadataHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataRepo.GetMetadataHistoryByGroupIDAndVer - query, GroupID: %s, Ver: %d", constants.LogPrefixRepo, groupID, ver)

	var metadata modelGorm.GroupMetadataHistory
	if err := r.db.DB.Where("group_id = ? AND ver = ?", groupID, ver).First(&metadata).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupMetadataRepo.GetMetadataHistoryByGroupIDAndVer - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupMetadataRepo.GetMetadataHistoryByGroupIDAndVer - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &metadata, nil
}

// GetLatestMetadata gets the latest metadata (the record with the highest version number)
func (r *GroupMetadataRepo) GetLatestMetadata(ctx *apicontext.ApiContext, groupID string) (*modelGorm.GroupMetadataHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataRepo.GetLatestMetadata - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var metadata modelGorm.GroupMetadataHistory
	if err := r.db.DB.Where("group_id = ?", groupID).Order("ver DESC").First(&metadata).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GroupMetadataRepo.GetLatestMetadata - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupMetadataRepo.GetLatestMetadata - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &metadata, nil
}

// GetLatestMetadataWithTx gets the latest metadata (highest version number, with transaction)
func (r *GroupMetadataRepo) GetLatestMetadataWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) (*modelGorm.GroupMetadataHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataRepo.GetLatestMetadataWithTx - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var metadata modelGorm.GroupMetadataHistory
	if err := tx.Where("group_id = ?", groupID).Order("ver DESC").First(&metadata).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GroupMetadataRepo.GetLatestMetadataWithTx - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupMetadataRepo.GetLatestMetadataWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &metadata, nil
}

// UpdateBurnAfterReadByGroupIDWithTx updates in batch the burn_after_read of all metadata records of a group using an external transaction
func (r *GroupMetadataRepo) UpdateBurnAfterReadByGroupIDWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	groupID string,
	burnAfterRead []byte,
) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s UpdateBurnAfterReadByGroupIDWithTx - update burn_after_read, GroupID: %s",
		constants.LogPrefixRepo, groupID)

	if err := tx.Model(&modelGorm.GroupMetadataHistory{}).
		Where("group_id = ?", groupID).
		Update("burn_after_read", burnAfterRead).Error; err != nil {
		logger.Debugf("%s UpdateBurnAfterReadByGroupIDWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// GetMetadataByVersionWithTx gets the metadata history by GroupID and version number within a transaction
func (r *GroupMetadataRepo) GetMetadataByVersionWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, ver int64) (*modelGorm.GroupMetadataHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataRepo.GetMetadataByVersionWithTx - query, GroupID: %s, Ver: %d", constants.LogPrefixRepo, groupID, ver)

	var metadata modelGorm.GroupMetadataHistory
	if err := tx.Where("group_id = ? AND ver = ?", groupID, ver).First(&metadata).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GroupMetadataRepo.GetMetadataByVersionWithTx - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupMetadataRepo.GetMetadataByVersionWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &metadata, nil
}

// MetadataQueryRequest are the request parameters of the batch metadata query
type MetadataQueryRequest struct {
	GroupID string
	Ver     int64
}

// BatchGetMetadataByVersionsWithTx queries the metadata history of several (groupID, ver) pairs in batch
func (r *GroupMetadataRepo) BatchGetMetadataByVersionsWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	requests []MetadataQueryRequest,
) (map[string]map[int64]*modelGorm.GroupMetadataHistory, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchGetMetadataByVersionsWithTx - batch query, Count: %d", constants.LogPrefixRepo, len(requests))

	if len(requests) == 0 {
		return make(map[string]map[int64]*modelGorm.GroupMetadataHistory), nil
	}

	// Build the query conditions
	conditions := make([]string, 0, len(requests))
	args := make([]interface{}, 0, len(requests)*2)

	for _, req := range requests {
		if req.GroupID == "" || req.Ver <= 0 {
			logger.Debugf("%s BatchGetMetadataByVersionsWithTx - skip invalid request, GroupID: %s, Ver: %d", constants.LogPrefixRepo, req.GroupID, req.Ver)
			continue
		}
		conditions = append(conditions, "(group_id = ? AND ver = ?)")
		args = append(args, req.GroupID, req.Ver)
	}

	if len(conditions) == 0 {
		return make(map[string]map[int64]*modelGorm.GroupMetadataHistory), nil
	}

	// Build the query string
	query := "(" + strings.Join(conditions, " OR ") + ")"

	var results []modelGorm.GroupMetadataHistory

	if err := tx.Where(query, args...).Find(&results).Error; err != nil {
		logger.Debugf("%s BatchGetMetadataByVersionsWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Result map: groupID -> ver -> metadata
	resultMap := make(map[string]map[int64]*modelGorm.GroupMetadataHistory)
	for i := range results {
		groupID := results[i].GroupID
		ver := results[i].Ver

		if resultMap[groupID] == nil {
			resultMap[groupID] = make(map[int64]*modelGorm.GroupMetadataHistory)
		}
		resultMap[groupID][ver] = &results[i]
	}

	logger.Debugf("%s BatchGetMetadataByVersionsWithTx - batch query finished, ResultCount: %d", constants.LogPrefixRepo, len(resultMap))
	return resultMap, nil
}

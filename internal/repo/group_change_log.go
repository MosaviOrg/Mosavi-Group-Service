package repo

import (
	"errors"
	"strings"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"gorm.io/gorm"
)

type GroupChangeLogRepo struct {
	db *infra.Client
}

func NewGroupChangeLogRepo(db *infra.Client) *GroupChangeLogRepo {
	return &GroupChangeLogRepo{db: db}
}

// CreateWithTx creates a change log record using an external transaction
func (r *GroupChangeLogRepo) CreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, tableName string, changeLog *modelGorm.GroupChangeLog) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateWithTx - create change log, GroupID: %s, ChangeType: %s",
		constants.LogPrefixRepo, changeLog.GroupID, changeLog.ChangeType)

	if err := tx.Table(tableName).Create(changeLog).Error; err != nil {
		logger.Debugf("%s CreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s CreateWithTx - create succeeded", constants.LogPrefixRepo)
	return nil
}

// BatchCreateWithTx creates change log records in batch using an external transaction
func (r *GroupChangeLogRepo) BatchCreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, tableName string, changeLogs []modelGorm.GroupChangeLog) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	if len(changeLogs) == 0 {
		logger.Debugf("%s BatchCreateWithTx - no change logs to create", constants.LogPrefixRepo)
		return nil
	}

	logger.Debugf("%s BatchCreateWithTx - batch create change logs, Count: %d", constants.LogPrefixRepo, len(changeLogs))

	if err := tx.Table(tableName).Create(changeLogs).Error; err != nil {
		logger.Debugf("%s BatchCreateWithTx - batch create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s BatchCreateWithTx - batch create succeeded", constants.LogPrefixRepo)
	return nil
}

// GetChangeLogTableName gets the sharded table name by groupID
// Delegates to the unified implementation in the model/gorm layer to avoid duplicated logic
func (r *GroupChangeLogRepo) GetChangeLogTableName(groupID string) string {
	return modelGorm.GetChangeLogTableName(groupID)
}

// GetGenPubkeyByGroupAndVer gets gen_pubkey by group and version number
func (r *GroupChangeLogRepo) GetGenPubkeyByGroupAndVer(ctx *apicontext.ApiContext, groupID string, ver int64) (string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenPubkeyByGroupAndVer - query, GroupID: %s, Ver: %d", constants.LogPrefixRepo, groupID, ver)

	if groupID == "" || ver <= 0 {
		return "", nil
	}

	tableName := r.GetChangeLogTableName(groupID)
	var changeLog modelGorm.GroupChangeLog
	if err := r.db.DB.Table(tableName).
		Select("gen_pubkey").
		Where("group_id = ? AND change_type = ? AND ver = ? AND gen_pubkey IS NOT NULL", groupID, constants.ChangeTypeGenkey, ver).
		First(&changeLog).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		logger.Debugf("%s GetGenPubkeyByGroupAndVer - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return "", err
	}

	if changeLog.GenPubkey == nil {
		return "", nil
	}
	return *changeLog.GenPubkey, nil
}

// GetGenPubkeyByGroupAndVerWithTx gets gen_pubkey by group and version number within a transaction
func (r *GroupChangeLogRepo) GetGenPubkeyByGroupAndVerWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, ver int64) (string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenPubkeyByGroupAndVerWithTx - query, GroupID: %s, Ver: %d", constants.LogPrefixRepo, groupID, ver)

	if groupID == "" || ver <= 0 {
		return "", nil
	}

	tableName := r.GetChangeLogTableName(groupID)
	var changeLog modelGorm.GroupChangeLog
	if err := tx.Table(tableName).
		Select("gen_pubkey").
		Where("group_id = ? AND change_type = ? AND ver = ? AND gen_pubkey IS NOT NULL", groupID, constants.ChangeTypeGenkey, ver).
		First(&changeLog).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		logger.Debugf("%s GetGenPubkeyByGroupAndVerWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return "", err
	}

	if changeLog.GenPubkey == nil {
		return "", nil
	}
	return *changeLog.GenPubkey, nil
}

// getByGroupIDChangeTypeAndVer is a private helper: queries a change log record using the given database connection
func (r *GroupChangeLogRepo) getByGroupIDChangeTypeAndVer(
	ctx *apicontext.ApiContext,
	db *gorm.DB,
	groupID string,
	changeType string,
	ver int64,
	methodName string,
) (*modelGorm.GroupChangeLog, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s %s - query, GroupID: %s, ChangeType: %s, Ver: %d",
		constants.LogPrefixRepo, methodName, groupID, changeType, ver)

	tableName := r.GetChangeLogTableName(groupID)
	var changeLog modelGorm.GroupChangeLog
	if err := db.Table(tableName).
		Where("group_id = ? AND change_type = ? AND ver = ?", groupID, changeType, ver).
		Order("id DESC").
		First(&changeLog).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s %s - record not found", constants.LogPrefixRepo, methodName)
			return nil, nil
		}
		logger.Debugf("%s %s - query failed: %v", constants.LogPrefixRepo, methodName, log.SafeErr(err))
		return nil, err
	}

	return &changeLog, nil
}

// GetByGroupIDChangeTypeAndVer gets a change log record by GroupID, ChangeType and Ver
func (r *GroupChangeLogRepo) GetByGroupIDChangeTypeAndVer(ctx *apicontext.ApiContext, groupID string, changeType string, ver int64) (*modelGorm.GroupChangeLog, error) {
	return r.getByGroupIDChangeTypeAndVer(ctx, r.db.DB, groupID, changeType, ver, "GetByGroupIDChangeTypeAndVer")
}

// GetByGroupIDChangeTypeAndVerWithTx gets a change log record by GroupID, ChangeType and Ver within a transaction
func (r *GroupChangeLogRepo) GetByGroupIDChangeTypeAndVerWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, changeType string, ver int64) (*modelGorm.GroupChangeLog, error) {
	return r.getByGroupIDChangeTypeAndVer(ctx, tx, groupID, changeType, ver, "GetByGroupIDChangeTypeAndVerWithTx")
}

// GetByGroupIDChangeTypeAndTraceID queries a change log by groupID, changeType and traceID
func (r *GroupChangeLogRepo) GetByGroupIDChangeTypeAndTraceID(ctx *apicontext.ApiContext, groupID string, changeType string, traceID string) (*modelGorm.GroupChangeLog, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetByGroupIDChangeTypeAndTraceID - query, GroupID: %s, ChangeType: %s, TraceID: %s",
		constants.LogPrefixRepo, groupID, changeType, traceID)

	tableName := r.GetChangeLogTableName(groupID)
	var changeLog modelGorm.GroupChangeLog
	if err := r.db.DB.Table(tableName).
		Where("group_id = ? AND change_type = ? AND trace_id = ?", groupID, changeType, traceID).
		Order("id DESC").
		First(&changeLog).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetByGroupIDChangeTypeAndTraceID - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GetByGroupIDChangeTypeAndTraceID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &changeLog, nil
}

// GenPubkeyResult is the result of the batch gen_pubkey query
type GenPubkeyResult struct {
	GroupID   string
	Ver       int64
	GenPubkey string
}

// BatchGetGenPubkeysByGroupAndVersWithTx queries the gen_pubkey of several (groupID, ver) pairs in batch
func (r *GroupChangeLogRepo) BatchGetGenPubkeysByGroupAndVersWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	requests []GenPubkeyResult,
) (map[string]map[int64]string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchGetGenPubkeysByGroupAndVersWithTx - batch query, Count: %d", constants.LogPrefixRepo, len(requests))

	if len(requests) == 0 {
		return make(map[string]map[int64]string), nil
	}

	// Group the requests by table name
	tableRequests := make(map[string][]GenPubkeyResult)
	for _, req := range requests {
		if req.GroupID == "" || req.Ver <= 0 {
			continue
		}
		tableName := r.GetChangeLogTableName(req.GroupID)
		tableRequests[tableName] = append(tableRequests[tableName], req)
	}

	// Result map: groupID -> ver -> genPubkey
	resultMap := make(map[string]map[int64]string)

	// Run the batch query for each table
	for tableName, reqs := range tableRequests {
		// Build the query conditions
		conditions := make([]string, 0, len(reqs))
		args := make([]interface{}, 0, len(reqs)*2)

		for _, req := range reqs {
			conditions = append(conditions, "(group_id = ? AND ver = ?)")
			args = append(args, req.GroupID, req.Ver)
		}

		if len(conditions) == 0 {
			continue
		}

		// Use strings.Join to optimize string concatenation
		var queryBuilder strings.Builder
		queryBuilder.WriteString("(")
		queryBuilder.WriteString(strings.Join(conditions, " OR "))
		queryBuilder.WriteString(")")
		query := queryBuilder.String()

		var results []struct {
			GroupID   string  `gorm:"column:group_id"`
			Ver       int64   `gorm:"column:ver"`
			GenPubkey *string `gorm:"column:gen_pubkey"`
		}

		if err := tx.Table(tableName).
			Select("group_id, ver, gen_pubkey").
			Where("change_type = ? AND gen_pubkey IS NOT NULL", constants.ChangeTypeGenkey).
			Where(query, args...).
			Scan(&results).Error; err != nil {
			logger.Debugf("%s BatchGetGenPubkeysByGroupAndVersWithTx - failed to query table %s: %v", constants.LogPrefixRepo, tableName, log.SafeErr(err))
			return nil, err
		}

		// Fill in the results
		for _, res := range results {
			if res.GenPubkey == nil || *res.GenPubkey == "" {
				continue
			}
			if resultMap[res.GroupID] == nil {
				resultMap[res.GroupID] = make(map[int64]string)
			}
			resultMap[res.GroupID][res.Ver] = *res.GenPubkey
		}
	}

	logger.Debugf("%s BatchGetGenPubkeysByGroupAndVersWithTx - batch query finished, ResultCount: %d", constants.LogPrefixRepo, len(resultMap))
	return resultMap, nil
}

// ChangeLogQueryRequest are the request parameters of the batch change log query
type ChangeLogQueryRequest struct {
	GroupID    string
	ChangeType string
	Ver        int64
}

// BatchGetChangeLogsByGroupVerAndTypeWithTx queries the change logs of several (groupID, changeType, ver) triples in batch
func (r *GroupChangeLogRepo) BatchGetChangeLogsByGroupVerAndTypeWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	requests []ChangeLogQueryRequest,
) (map[string]map[int64]*modelGorm.GroupChangeLog, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchGetChangeLogsByGroupVerAndTypeWithTx - batch query, Count: %d", constants.LogPrefixRepo, len(requests))

	if len(requests) == 0 {
		return make(map[string]map[int64]*modelGorm.GroupChangeLog), nil
	}

	// Group the requests by table name and change type
	type tableKey struct {
		tableName  string
		changeType string
	}
	tableRequests := make(map[tableKey][]ChangeLogQueryRequest)
	for _, req := range requests {
		if req.GroupID == "" || req.Ver <= 0 || req.ChangeType == "" {
			logger.Debugf("%s BatchGetChangeLogsByGroupVerAndTypeWithTx - skip invalid request, GroupID: %s, ChangeType: %s, Ver: %d", constants.LogPrefixRepo, req.GroupID, req.ChangeType, req.Ver)
			continue
		}
		tableName := r.GetChangeLogTableName(req.GroupID)
		key := tableKey{tableName: tableName, changeType: req.ChangeType}
		tableRequests[key] = append(tableRequests[key], req)
	}

	// Result map: groupID -> ver -> changeLog
	resultMap := make(map[string]map[int64]*modelGorm.GroupChangeLog)

	// Run the batch query for each table and change type
	for key, reqs := range tableRequests {
		// Build the query conditions
		conditions := make([]string, 0, len(reqs))
		args := make([]interface{}, 0, len(reqs)*2)

		for _, req := range reqs {
			conditions = append(conditions, "(group_id = ? AND ver = ?)")
			args = append(args, req.GroupID, req.Ver)
		}

		if len(conditions) == 0 {
			continue
		}

		// Use strings.Join to optimize string concatenation
		var queryBuilder strings.Builder
		queryBuilder.WriteString("(")
		queryBuilder.WriteString(strings.Join(conditions, " OR "))
		queryBuilder.WriteString(")")
		query := queryBuilder.String()

		var results []modelGorm.GroupChangeLog

		if err := tx.Table(key.tableName).
			Where("change_type = ?", key.changeType).
			Where(query, args...).
			Order("id DESC").
			Scan(&results).Error; err != nil {
			logger.Debugf("%s BatchGetChangeLogsByGroupVerAndTypeWithTx - failed to query table %s: %v", constants.LogPrefixRepo, key.tableName, log.SafeErr(err))
			return nil, err
		}

		// Fill in the results (keep only the first record of each groupID+ver)
		seen := make(map[string]map[int64]bool)
		for i := range results {
			groupID := results[i].GroupID
			ver := results[i].Ver

			if seen[groupID] == nil {
				seen[groupID] = make(map[int64]bool)
			}
			if seen[groupID][ver] {
				continue // skip duplicate records
			}
			seen[groupID][ver] = true

			if resultMap[groupID] == nil {
				resultMap[groupID] = make(map[int64]*modelGorm.GroupChangeLog)
			}
			resultMap[groupID][ver] = &results[i]
		}
	}

	logger.Debugf("%s BatchGetChangeLogsByGroupVerAndTypeWithTx - batch query finished, ResultCount: %d", constants.LogPrefixRepo, len(resultMap))
	return resultMap, nil
}

// ListGenPubkeysByGroupWithTx returns, within a transaction, every gen_pubkey (public key of a group key generation)
// recorded in the change log of the group, without duplicates. A new generation written earlier in the same transaction
// is included. Used to check the recipients of the client eventList.
func (r *GroupChangeLogRepo) ListGenPubkeysByGroupWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) ([]string, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var genPubkeys []string
	if err := tx.Table(r.GetChangeLogTableName(groupID)).
		Distinct("gen_pubkey").
		Where("group_id = ? AND change_type = ? AND gen_pubkey IS NOT NULL AND gen_pubkey <> ''", groupID, constants.ChangeTypeGenkey).
		Pluck("gen_pubkey", &genPubkeys).Error; err != nil {
		logger.Debugf("%s ListGenPubkeysByGroupWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}
	return genPubkeys, nil
}

// CheckGenPubkeyUniquenessWithTx checks within a transaction whether gen_pubkey already exists (in the same sharded table)
// Excludes the records of the same groupID + the same genkeyVer (allows idempotent retries)
func (r *GroupChangeLogRepo) CheckGenPubkeyUniquenessWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	tableName string,
	genPubkey string,
	excludeGroupID string,
	excludeGenkeyVer int64,
) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CheckGenPubkeyUniquenessWithTx - check gen_pubkey uniqueness, Table: %s, GenPubkey: %s, ExcludeGroupID: %s, ExcludeVer: %d",
		constants.LogPrefixRepo, tableName, logmask.Pubkey(genPubkey), excludeGroupID, excludeGenkeyVer)

	var dummy int64
	err := tx.Table(tableName).
		Select("1").
		Where("gen_pubkey = ? AND change_type = ? AND NOT (group_id = ? AND ver = ?)",
			genPubkey, constants.ChangeTypeGenkey, excludeGroupID, excludeGenkeyVer).
		Limit(1).
		Take(&dummy).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		logger.Debugf("%s CheckGenPubkeyUniquenessWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s CheckGenPubkeyUniquenessWithTx - gen_pubkey already exists, GenPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(genPubkey))
	return xerror.GenPubkeyDuplicate
}

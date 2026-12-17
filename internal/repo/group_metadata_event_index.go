package repo

import (
	"errors"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GroupMetadataEventIndexRepo struct {
	db *infra.Client
}

func NewGroupMetadataEventIndexRepo(db *infra.Client) *GroupMetadataEventIndexRepo {
	return &GroupMetadataEventIndexRepo{db: db}
}

// BatchGetByGroupVersWithTx gets index records in batch by group_id/ver within a transaction
func (r *GroupMetadataEventIndexRepo) BatchGetByGroupVersWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	pairs []modelGorm.GroupMetadataEventIndex,
) (map[string]*modelGorm.GroupMetadataEventIndex, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataEventIndexRepo.BatchGetByGroupVersWithTx - query, Count: %d",
		constants.LogPrefixRepo, len(pairs))

	if len(pairs) == 0 {
		return map[string]*modelGorm.GroupMetadataEventIndex{}, nil
	}

	// First filter out the valid group_id/ver pairs
	validPairs := make([]modelGorm.GroupMetadataEventIndex, 0, len(pairs))
	for _, p := range pairs {
		if p.GroupID == "" || p.Ver == 0 {
			continue
		}
		validPairs = append(validPairs, p)
	}

	if len(validPairs) == 0 {
		return map[string]*modelGorm.GroupMetadataEventIndex{}, nil
	}

	const batchSize = 500
	var records []modelGorm.GroupMetadataEventIndex

	for start := 0; start < len(validPairs); start += batchSize {
		end := start + batchSize
		if end > len(validPairs) {
			end = len(validPairs)
		}
		batch := validPairs[start:end]

		conditions := make([]string, 0, len(batch))
		args := make([]interface{}, 0, len(batch)*2)
		for _, p := range batch {
			conditions = append(conditions, "(group_id = ? AND ver = ?)")
			args = append(args, p.GroupID, p.Ver)
		}

		if len(conditions) == 0 {
			continue
		}

		conditionStr := conditions[0]
		for i := 1; i < len(conditions); i++ {
			conditionStr += " OR " + conditions[i]
		}

		var batchRecords []modelGorm.GroupMetadataEventIndex
		if err := tx.Where(conditionStr, args...).Find(&batchRecords).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// No records in the current batch, continue with the following batches
				continue
			}
			logger.Debugf("%s GroupMetadataEventIndexRepo.BatchGetByGroupVersWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return nil, err
		}

		if len(batchRecords) > 0 {
			records = append(records, batchRecords...)
		}
	}

	if len(records) == 0 {
		return map[string]*modelGorm.GroupMetadataEventIndex{}, nil
	}
	result := make(map[string]*modelGorm.GroupMetadataEventIndex, len(records))
	for i := range records {
		key := records[i].GroupID + "#" + fmt.Sprintf("%d", records[i].Ver)
		result[key] = &records[i]
	}

	return result, nil
}

// UpsertWithTx writes / updates an index record within a transaction
func (r *GroupMetadataEventIndexRepo) UpsertWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	record *modelGorm.GroupMetadataEventIndex,
) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataEventIndexRepo.UpsertWithTx - Upsert, GroupID: %s, Ver: %d",
		constants.LogPrefixRepo, record.GroupID, record.Ver)

	if err := tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "group_id"},
			{Name: "ver"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"gen_pubkey",
			"has_3040",
			"event_id",
			"checked_at",
			"updated_at",
		}),
	}).Create(record).Error; err != nil {
		logger.Debugf("%s GroupMetadataEventIndexRepo.UpsertWithTx - upsert failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// UpsertBatchWithTx writes / updates index records in batch within a transaction
func (r *GroupMetadataEventIndexRepo) UpsertBatchWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	records []*modelGorm.GroupMetadataEventIndex,
) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupMetadataEventIndexRepo.UpsertBatchWithTx - Upsert, Count: %d",
		constants.LogPrefixRepo, len(records))

	if len(records) == 0 {
		return nil
	}

	if err := tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "group_id"},
			{Name: "ver"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"gen_pubkey",
			"has_3040",
			"event_id",
			"checked_at",
			"updated_at",
		}),
	}).Create(&records).Error; err != nil {
		logger.Debugf("%s GroupMetadataEventIndexRepo.UpsertBatchWithTx - upsert failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

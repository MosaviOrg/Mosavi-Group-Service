package repo

import (
	"errors"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"gorm.io/gorm"
)

type RelayEventRepo struct {
	db *infra.Client
}

func NewRelayEventRepo(db *infra.Client) *RelayEventRepo {
	return &RelayEventRepo{db: db}
}

// GetLatestMetadataEventByGenPubkeyWithTx queries the latest 3040 metadata event within a transaction
func (r *RelayEventRepo) GetLatestMetadataEventByGenPubkeyWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	genPubkey string,
) (*dto.RelayEvent, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s RelayEventRepo.GetLatestMetadataEventByGenPubkeyWithTx - query, GenPubkey: %s",
		constants.LogPrefixRepo, logmask.Pubkey(genPubkey))

	if genPubkey == "" {
		return nil, nil
	}

	var evt dto.RelayEvent
	if err := tx.Table(model.EnvConfig.DBConfig.GetRelayEventTable()).
		Select("id, pubkey, created_at, kind, tags, content, sig").
		Where("kind = ? AND ktag = ? AND ptag = ?", 1059, "3040", genPubkey).
		Order("created_at DESC").
		First(&evt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		logger.Debugf("%s RelayEventRepo.GetLatestMetadataEventByGenPubkeyWithTx - query failed: %v",
			constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &evt, nil
}

// GetEventByIDWithTx queries an event by ID within a transaction
func (r *RelayEventRepo) GetEventByIDWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	eventID string,
) (*dto.RelayEvent, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s RelayEventRepo.GetEventByIDWithTx - query, EventID: %s", constants.LogPrefixRepo, eventID)

	if eventID == "" {
		return nil, nil
	}

	var evt dto.RelayEvent
	if err := tx.Table(model.EnvConfig.DBConfig.GetRelayEventTable()).
		Select("id, pubkey, created_at, kind, tags, content, sig").
		Where("id = ?", eventID).
		First(&evt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		logger.Debugf("%s RelayEventRepo.GetEventByIDWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &evt, nil
}

// BatchGetEventsByIDsWithTx queries events in batch by IDs within a transaction
func (r *RelayEventRepo) BatchGetEventsByIDsWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	eventIDs []string,
) (map[string]*dto.RelayEvent, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s RelayEventRepo.BatchGetEventsByIDsWithTx - batch query, Count: %d",
		constants.LogPrefixRepo, len(eventIDs))

	if len(eventIDs) == 0 {
		return map[string]*dto.RelayEvent{}, nil
	}

	validIDs := make([]string, 0, len(eventIDs))
	seen := make(map[string]bool, len(eventIDs))
	for _, id := range eventIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		validIDs = append(validIDs, id)
	}

	if len(validIDs) == 0 {
		return map[string]*dto.RelayEvent{}, nil
	}

	var events []dto.RelayEvent
	if err := tx.Table(model.EnvConfig.DBConfig.GetRelayEventTable()).
		Select("id, pubkey, created_at, kind, tags, content, sig").
		Where("id IN ?", validIDs).
		Find(&events).Error; err != nil {
		logger.Debugf("%s RelayEventRepo.BatchGetEventsByIDsWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	result := make(map[string]*dto.RelayEvent, len(events))
	for i := range events {
		result[events[i].ID] = &events[i]
	}

	return result, nil
}

// BatchGetLatestMetadataEventsByGenPubkeysWithTx queries in batch the latest 3040 metadata event of several gen_pubkeys
func (r *RelayEventRepo) BatchGetLatestMetadataEventsByGenPubkeysWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	genPubkeys []string,
) (map[string]*dto.RelayEvent, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s RelayEventRepo.BatchGetLatestMetadataEventsByGenPubkeysWithTx - batch query, Count: %d",
		constants.LogPrefixRepo, len(genPubkeys))

	if len(genPubkeys) == 0 {
		return make(map[string]*dto.RelayEvent), nil
	}

	// Filter out empty strings
	validPubkeys := make([]string, 0, len(genPubkeys))
	for _, pk := range genPubkeys {
		if pk != "" {
			validPubkeys = append(validPubkeys, pk)
		}
	}

	if len(validPubkeys) == 0 {
		return make(map[string]*dto.RelayEvent), nil
	}

	// Use DISTINCT ON (ptag) to get the latest event of each gen_pubkey
	// PostgreSQL feature: DISTINCT ON can be used together with ORDER BY
	var events []struct {
		dto.RelayEvent
		Ptag string `gorm:"column:ptag"`
	}
	if err := tx.Table(model.EnvConfig.DBConfig.GetRelayEventTable()).
		Select("DISTINCT ON (ptag) id, pubkey, created_at, kind, tags, content, sig, ptag").
		Where("kind = ? AND ktag = ? AND ptag IN ?", 1059, "3040", validPubkeys).
		Order("ptag, created_at DESC").
		Scan(&events).Error; err != nil {
		logger.Debugf("%s RelayEventRepo.BatchGetLatestMetadataEventsByGenPubkeysWithTx - query failed: %v",
			constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Build the result map: genPubkey -> RelayEvent
	resultMap := make(map[string]*dto.RelayEvent, len(events))
	for i := range events {
		evt := &dto.RelayEvent{
			ID:        events[i].ID,
			Pubkey:    events[i].Pubkey,
			CreatedAt: events[i].CreatedAt,
			Kind:      events[i].Kind,
			Tags:      events[i].Tags,
			Content:   events[i].Content,
			Sig:       events[i].Sig,
		}
		resultMap[events[i].Ptag] = evt
	}

	logger.Debugf("%s RelayEventRepo.BatchGetLatestMetadataEventsByGenPubkeysWithTx - batch query finished, ResultCount: %d",
		constants.LogPrefixRepo, len(resultMap))
	return resultMap, nil
}

package repo

import (
	"errors"
	"strings"

	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

type GroupKeyRepo struct {
	db *infra.Client
}

func NewGroupKeyRepo(db *infra.Client) *GroupKeyRepo {
	return &GroupKeyRepo{db: db}
}

// CreateGenKeyWithTx creates a generated key using an external transaction
func (r *GroupKeyRepo) CreateGenKeyWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, genKey *modelGorm.GroupGenKey) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CreateGenKeyWithTx - create generated key, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, genKey.GroupID, logmask.Pubkey(genKey.MemberPubkey))

	if err := tx.Create(genKey).Error; err != nil {
		logger.Debugf("%s CreateGenKeyWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// BatchCreateGenKeysWithTx creates generated keys in batch using an external transaction
func (r *GroupKeyRepo) BatchCreateGenKeysWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, genKeys []*modelGorm.GroupGenKey) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchCreateGenKeysWithTx - batch create generated keys, Count: %d", constants.LogPrefixRepo, len(genKeys))

	if len(genKeys) == 0 {
		logger.Debugf("%s BatchCreateGenKeysWithTx - no keys to create", constants.LogPrefixRepo)
		return nil
	}

	// Batch insert (at most 200 rows per batch, consistent with group_members)
	batchSize := constants.BatchInsertSize
	for i := 0; i < len(genKeys); i += batchSize {
		end := i + batchSize
		if end > len(genKeys) {
			end = len(genKeys)
		}
		batch := genKeys[i:end]

		if err := tx.Create(batch).Error; err != nil {
			logger.Debugf("%s BatchCreateGenKeysWithTx - batch create failed, Batch: %d-%d, Error: %v",
				constants.LogPrefixRepo, i, end, log.SafeErr(err))
			return err
		}
	}

	logger.Debugf("%s BatchCreateGenKeysWithTx - batch create succeeded", constants.LogPrefixRepo)
	return nil
}

// ==================== GroupGenKey ====================

// GetGenKeysByGroupID gets all generated keys by GroupID
func (r *GroupKeyRepo) GetGenKeysByGroupID(ctx *apicontext.ApiContext, groupID string) ([]*modelGorm.GroupGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupKeyRepo.GetGenKeysByGroupID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var genKeys []*modelGorm.GroupGenKey
	if err := r.db.DB.Where("group_id = ?", groupID).Order("ver DESC").Find(&genKeys).Error; err != nil {
		logger.Debugf("%s GroupKeyRepo.GetGenKeysByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GroupKeyRepo.GetGenKeysByGroupID - query succeeded, Count: %d", constants.LogPrefixRepo, len(genKeys))
	return genKeys, nil
}

// GetGenKeyByMemberPubkey gets the generated key by member public key
func (r *GroupKeyRepo) GetGenKeyByMemberPubkey(ctx *apicontext.ApiContext, groupID, memberPubkey string) (*modelGorm.GroupGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupKeyRepo.GetGenKeyByMemberPubkey - query, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var genKey modelGorm.GroupGenKey
	if err := r.db.DB.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
		Order("ver DESC").First(&genKey).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GroupKeyRepo.GetGenKeyByMemberPubkey - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupKeyRepo.GetGenKeyByMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &genKey, nil
}

// HasGenKeyForMemberAndVer reports whether a member holds the genkey of the given group and version (upgrade caller check)
func (r *GroupKeyRepo) HasGenKeyForMemberAndVer(ctx *apicontext.ApiContext, groupID, memberPubkey string, ver int64) (bool, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())

	var count int64
	if err := r.db.DB.Model(&modelGorm.GroupGenKey{}).
		Where("group_id = ? AND member_pubkey = ? AND ver = ?", groupID, memberPubkey, ver).
		Limit(1).Count(&count).Error; err != nil {
		logger.Debugf("%s GroupKeyRepo.HasGenKeyForMemberAndVer - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return false, err
	}
	return count > 0, nil
}

// GetGenKeysByGroupIDAndMember gets all generated keys by group ID and member public key
func (r *GroupKeyRepo) GetGenKeysByGroupIDAndMember(ctx *apicontext.ApiContext, groupID, memberPubkey string) ([]*modelGorm.GroupGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenKeysByGroupIDAndMember - query, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var genKeys []*modelGorm.GroupGenKey
	if err := r.db.DB.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
		Order("ver DESC").Find(&genKeys).Error; err != nil {
		logger.Debugf("%s GetGenKeysByGroupIDAndMember - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetGenKeysByGroupIDAndMember - query succeeded, Count: %d", constants.LogPrefixRepo, len(genKeys))
	return genKeys, nil
}

// GetGenkeysWithEncryptPubkeyByGroupIDAndMemberWithTx queries all genkeys of a group member within a transaction (in descending ver order), including EncryptPubkey
func (r *GroupKeyRepo) GetGenkeysWithEncryptPubkeyByGroupIDAndMemberWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	groupID, memberPubkey string,
) ([]*GenkeyWithEncryptPubkey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenkeysWithEncryptPubkeyByGroupIDAndMemberWithTx - query, GroupID: %s, MemberPubkey: %s",
		constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var genKeys []*modelGorm.GroupGenKey
	if err := tx.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
		Order("ver DESC").Find(&genKeys).Error; err != nil {
		logger.Debugf("%s GetGenkeysWithEncryptPubkeyByGroupIDAndMemberWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	if len(genKeys) == 0 {
		return []*GenkeyWithEncryptPubkey{}, nil
	}

	traceIDs := make([]string, 0, len(genKeys))
	traceIDSeen := make(map[string]bool, len(genKeys))
	for _, gk := range genKeys {
		if gk.TraceID == "" || traceIDSeen[gk.TraceID] {
			continue
		}
		traceIDSeen[gk.TraceID] = true
		traceIDs = append(traceIDs, gk.TraceID)
	}

	encryptPubkeyMap := make(map[string]string)
	if len(traceIDs) > 0 {
		type EncryptPubkeyResult struct {
			TraceID             string `gorm:"column:trace_id"`
			MemberEncryptPubkey string `gorm:"column:member_encrypt_pubkey"`
		}

		var results []EncryptPubkeyResult
		tableName := modelGorm.GetChangeLogTableName(groupID)
		if err := tx.Table(tableName).
			Select("trace_id, member_encrypt_pubkey").
			Where("group_id = ? AND change_type = ? AND trace_id IN ?", groupID, constants.ChangeTypeGenkey, traceIDs).
			Scan(&results).Error; err != nil {
			logger.Warnf("%s GetGenkeysWithEncryptPubkeyByGroupIDAndMemberWithTx - failed to query encrypt_pubkey: %v", constants.LogPrefixRepo, log.SafeErr(err))
		} else {
			for _, r := range results {
				encryptPubkeyMap[r.TraceID] = r.MemberEncryptPubkey
			}
		}
	}

	results := make([]*GenkeyWithEncryptPubkey, 0, len(genKeys))
	for _, gk := range genKeys {
		encryptPubkey, ok := encryptPubkeyMap[gk.TraceID]
		if !ok || encryptPubkey == "" {
			encryptPubkey = memberPubkey
		}

		results = append(results, &GenkeyWithEncryptPubkey{
			GroupGenKey:   gk,
			EncryptPubkey: encryptPubkey,
		})
	}

	return results, nil
}

// GetGenKeysByGroupIDAndMembersAndVerWithTx queries genkeys in batch by group ID, member list and version number (within a transaction)
func (r *GroupKeyRepo) GetGenKeysByGroupIDAndMembersAndVerWithTx(
	ctx *apicontext.ApiContext,
	tx *gorm.DB,
	groupID string,
	ver int64,
	memberPubkeys []string,
) ([]*modelGorm.GroupGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenKeysByGroupIDAndMembersAndVerWithTx - query, GroupID: %s, Ver: %d, Members: %d",
		constants.LogPrefixRepo, groupID, ver, len(memberPubkeys))

	if len(memberPubkeys) == 0 {
		return []*modelGorm.GroupGenKey{}, nil
	}

	var genKeys []*modelGorm.GroupGenKey
	if err := tx.Where("group_id = ? AND ver = ? AND member_pubkey IN ?", groupID, ver, memberPubkeys).
		Find(&genKeys).Error; err != nil {
		logger.Debugf("%s GetGenKeysByGroupIDAndMembersAndVerWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetGenKeysByGroupIDAndMembersAndVerWithTx - query succeeded, Count: %d", constants.LogPrefixRepo, len(genKeys))
	return genKeys, nil
}

// GetGenkeysByGroupIDsAndMember queries genkeys page by page by a list of group IDs and a member public key
func (r *GroupKeyRepo) GetGenkeysByGroupIDsAndMember(ctx *apicontext.ApiContext, groupIDs []string, memberPubkey string, offset, limit int) ([]*modelGorm.GroupGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenkeysByGroupIDsAndMember - query, GroupCount: %d, MemberPubkey: %s, Offset: %d, Limit: %d",
		constants.LogPrefixRepo, len(groupIDs), logmask.Pubkey(memberPubkey), offset, limit)

	if len(groupIDs) == 0 {
		return []*modelGorm.GroupGenKey{}, nil
	}

	var genKeys []*modelGorm.GroupGenKey
	query := r.db.DB.Where("group_id IN ? AND member_pubkey = ?", groupIDs, memberPubkey).
		Order("inserted_at DESC, id DESC")

	// A limit of -1 means querying all records (used for concurrent query scenarios)
	if limit > 0 {
		query = query.Offset(offset).Limit(limit)
	}

	if err := query.Find(&genKeys).Error; err != nil {
		logger.Debugf("%s GetGenkeysByGroupIDsAndMember - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetGenkeysByGroupIDsAndMember - query succeeded, Count: %d", constants.LogPrefixRepo, len(genKeys))
	return genKeys, nil
}

// GetLatestGenKeyByMemberPubkey gets the latest generated key by member public key within a transaction
func (r *GroupKeyRepo) GetLatestGenKeyByMemberPubkey(ctx *apicontext.ApiContext, tx *gorm.DB, groupID, memberPubkey string) (*modelGorm.GroupGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetLatestGenKeyByMemberPubkey - query, GroupID: %s, MemberPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(memberPubkey))

	var genKey modelGorm.GroupGenKey
	if err := tx.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
		Order("ver DESC").First(&genKey).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Debugf("%s GetLatestGenKeyByMemberPubkey - record not found", constants.LogPrefixRepo)
			return nil, gorm.ErrRecordNotFound
		}
		logger.Debugf("%s GetLatestGenKeyByMemberPubkey - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &genKey, nil
}

// GetGenkeyDiffByVersions queries the differentially updated encrypted keys by the group version list
func (r *GroupKeyRepo) GetGenkeyDiffByVersions(ctx *apicontext.ApiContext, userPubkey string, groupVersions []req.GroupGenkey, offset, limit int) ([]*modelGorm.GroupGenKey, int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetGenkeyDiffByVersions - query differential update, UserPubkey: %s, Groups: %d, Offset: %d, Limit: %d", constants.LogPrefixRepo, logmask.Pubkey(userPubkey), len(groupVersions), offset, limit)

	if len(groupVersions) == 0 {
		return []*modelGorm.GroupGenKey{}, 0, nil
	}

	// Build the query conditions
	query := r.db.DB.Model(&modelGorm.GroupGenKey{}).Where("member_pubkey = ?", userPubkey)

	// Add the version condition: for each group, query keys newer than the current version
	var conditions []string
	var args []interface{}
	for _, group := range groupVersions {
		conditions = append(conditions, "(group_id = ? AND ver > ?)")
		args = append(args, group.GroupID, group.VersionNumber.GenkeyVer)
	}

	// If there are group conditions, add them to the query
	if len(conditions) > 0 {
		conditionStr := "(" + conditions[0]
		for i := 1; i < len(conditions); i++ {
			conditionStr += " OR " + conditions[i]
		}
		conditionStr += ")"
		query = query.Where(conditionStr, args...)
	}

	// Count the total
	var total int64
	if err := query.Count(&total).Error; err != nil {
		logger.Debugf("%s GetGenkeyDiffByVersions - failed to count the total: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, 0, err
	}

	// Paged query, in descending order of update time
	var genKeys []*modelGorm.GroupGenKey
	if err := query.Order("inserted_at DESC").Offset(offset).Limit(limit).Find(&genKeys).Error; err != nil {
		logger.Debugf("%s GetGenkeyDiffByVersions - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, 0, err
	}

	logger.Debugf("%s GetGenkeyDiffByVersions - query succeeded, Total: %d, Current: %d", constants.LogPrefixRepo, total, len(genKeys))
	return genKeys, total, nil
}

// ==================== GroupClientGenKey ====================

// CreateClientGenKey creates a client generated key (with transaction)
func (r *GroupKeyRepo) CreateClientGenKey(ctx *apicontext.ApiContext, clientGenKey *modelGorm.GroupClientGenKey) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupKeyRepo.CreateClientGenKey - start, GroupID: %s", constants.LogPrefixRepo, clientGenKey.GroupID)

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(clientGenKey).Error; err != nil {
			logger.Debugf("%s GroupKeyRepo.CreateClientGenKey - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	logger.Debugf("%s GroupKeyRepo.CreateClientGenKey - succeeded, ID: %d", constants.LogPrefixRepo, clientGenKey.ID)
	return nil
}

// SaveClientGenKeyWithTx saves (creates or updates) a client generated key using an external transaction
func (r *GroupKeyRepo) SaveClientGenKeyWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, clientGenKey *modelGorm.GroupClientGenKey) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s SaveClientGenKeyWithTx - save client generated key, GroupID: %s, EncryptPubkey: %s", constants.LogPrefixRepo, clientGenKey.GroupID, logmask.Pubkey(clientGenKey.EncryptPubkey))

	// First query whether a record with the same group_id and encrypt_pubkey exists
	var existing modelGorm.GroupClientGenKey
	err := tx.Where("group_id = ?", clientGenKey.GroupID).First(&existing).Error
	if err == nil {
		// Update if it exists (only update the fields that need updating)
		updates := map[string]interface{}{
			"ver":            clientGenKey.Ver,
			"encrypted_key":  clientGenKey.EncryptedKey,
			"encrypt_pubkey": clientGenKey.EncryptPubkey,
			"trace_id":       clientGenKey.TraceID,
		}
		if err := tx.Model(&modelGorm.GroupClientGenKey{}).
			Where("id = ?", existing.ID).
			Updates(updates).Error; err != nil {
			logger.Debugf("%s SaveClientGenKeyWithTx - update failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s SaveClientGenKeyWithTx - update succeeded", constants.LogPrefixRepo)
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		// Create if it does not exist
		if err := tx.Create(clientGenKey).Error; err != nil {
			logger.Debugf("%s SaveClientGenKeyWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		logger.Debugf("%s SaveClientGenKeyWithTx - create succeeded", constants.LogPrefixRepo)
	} else {
		logger.Debugf("%s SaveClientGenKeyWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	return nil
}

// GetLatestClientGenKeyByGroupID gets the latest generation client genkey of a group
func (r *GroupKeyRepo) GetLatestClientGenKeyByGroupID(ctx *apicontext.ApiContext, groupID string) (*modelGorm.GroupClientGenKey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupKeyRepo.GetLatestClientGenKeyByGroupID - query, GroupID: %s", constants.LogPrefixRepo, groupID)

	var clientGenKey modelGorm.GroupClientGenKey
	if err := r.db.DB.Where("group_id = ?", groupID).
		Order("ver DESC").First(&clientGenKey).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GroupKeyRepo.GetLatestClientGenKeyByGroupID - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupKeyRepo.GetLatestClientGenKeyByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &clientGenKey, nil
}

// DeleteClientGenKey deletes a client generated key (with transaction)
func (r *GroupKeyRepo) DeleteClientGenKey(ctx *apicontext.ApiContext, groupID, clientPubkey string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupKeyRepo.DeleteClientGenKey - start, GroupID: %s, EncryptPubkey: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(clientPubkey))

	err := r.db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("group_id = ? AND encrypt_pubkey = ?", groupID, clientPubkey).Delete(&modelGorm.GroupClientGenKey{}).Error; err != nil {
			logger.Debugf("%s GroupKeyRepo.DeleteClientGenKey - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	logger.Debugf("%s GroupKeyRepo.DeleteClientGenKey - succeeded", constants.LogPrefixRepo)
	return nil
}

// DeleteClientGenKeysByGroupIDWithTx deletes all client generated keys of a group using an external transaction
func (r *GroupKeyRepo) DeleteClientGenKeysByGroupIDWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s DeleteClientGenKeysByGroupIDWithTx - delete all client generated keys of the group, GroupID: %s", constants.LogPrefixRepo, groupID)

	if err := tx.Where("group_id = ?", groupID).Delete(&modelGorm.GroupClientGenKey{}).Error; err != nil {
		logger.Debugf("%s DeleteClientGenKeysByGroupIDWithTx - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s DeleteClientGenKeysByGroupIDWithTx - delete succeeded", constants.LogPrefixRepo)
	return nil
}

// CountGenkeysByGroupIDsAndMember counts the genkeys of the given groups and member
func (r *GroupKeyRepo) CountGenkeysByGroupIDsAndMember(ctx *apicontext.ApiContext, groupIDs []string, memberPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountGenkeysByGroupIDsAndMember - count, GroupCount: %d, MemberPubkey: %s",
		constants.LogPrefixRepo, len(groupIDs), logmask.Pubkey(memberPubkey))

	if len(groupIDs) == 0 {
		return 0, nil
	}

	var count int64
	if err := r.db.DB.Model(&modelGorm.GroupGenKey{}).
		Where("group_id IN ? AND member_pubkey = ?", groupIDs, memberPubkey).
		Count(&count).Error; err != nil {
		logger.Debugf("%s CountGenkeysByGroupIDsAndMember - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountGenkeysByGroupIDsAndMember - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// BatchCountGenkeysByGroupIDsAndMember counts in batch the genkeys of each group and member
func (r *GroupKeyRepo) BatchCountGenkeysByGroupIDsAndMember(ctx *apicontext.ApiContext, groupIDs []string, memberPubkey string) (map[string]int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s BatchCountGenkeysByGroupIDsAndMember - batch count, GroupCount: %d, MemberPubkey: %s",
		constants.LogPrefixRepo, len(groupIDs), logmask.Pubkey(memberPubkey))

	if len(groupIDs) == 0 {
		return map[string]int64{}, nil
	}

	// Use GROUP BY for the batch count
	type CountResult struct {
		GroupID string
		Count   int64
	}

	var results []CountResult
	if err := r.db.DB.Model(&modelGorm.GroupGenKey{}).
		Select("group_id, COUNT(*) as count").
		Where("group_id IN ? AND member_pubkey = ?", groupIDs, memberPubkey).
		Group("group_id").
		Scan(&results).Error; err != nil {
		logger.Debugf("%s BatchCountGenkeysByGroupIDsAndMember - batch count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// Build the result map
	countMap := make(map[string]int64, len(groupIDs))
	for _, result := range results {
		countMap[result.GroupID] = result.Count
	}

	// For groups without genkeys, set the count to 0
	for _, groupID := range groupIDs {
		if _, exists := countMap[groupID]; !exists {
			countMap[groupID] = 0
		}
	}

	logger.Debugf("%s BatchCountGenkeysByGroupIDsAndMember - batch count succeeded, Groups: %d", constants.LogPrefixRepo, len(countMap))
	return countMap, nil
}

// GenkeyWithEncryptPubkey is the genkey structure that includes EncryptPubkey
type GenkeyWithEncryptPubkey struct {
	*modelGorm.GroupGenKey
	EncryptPubkey string `json:"encrypt_pubkey"` // from the member_encrypt_pubkey of the change_log table
}

// GetGenkeysWithEncryptPubkeyByGroupIDsAndMember queries genkeys page by page by a list of group IDs and a member public key, including EncryptPubkey
func (r *GroupKeyRepo) GetGenkeysWithEncryptPubkeyByGroupIDsAndMember(ctx *apicontext.ApiContext, groupIDs []string, memberPubkey string, offset, limit int) ([]*GenkeyWithEncryptPubkey, error) {
	return r.getGenkeysWithEncryptPubkey(ctx, groupIDs, memberPubkey, offset, limit, nil)
}

// GetGenkeysWithEncryptPubkeyByVersionRanges queries genkeys by version ranges (incremental query), including EncryptPubkey
func (r *GroupKeyRepo) GetGenkeysWithEncryptPubkeyByVersionRanges(ctx *apicontext.ApiContext, versionRanges map[string]infra.VersionRange, memberPubkey string, offset, limit int) ([]*GenkeyWithEncryptPubkey, error) {
	groupIDs := make([]string, 0, len(versionRanges))
	for groupID := range versionRanges {
		groupIDs = append(groupIDs, groupID)
	}
	return r.getGenkeysWithEncryptPubkey(ctx, groupIDs, memberPubkey, offset, limit, versionRanges)
}

// getGenkeysWithEncryptPubkey is an internal method: queries genkeys by a list of group IDs and a member public key, with version range filtering support
func (r *GroupKeyRepo) getGenkeysWithEncryptPubkey(ctx *apicontext.ApiContext, groupIDs []string, memberPubkey string, offset, limit int, versionRanges map[string]infra.VersionRange) ([]*GenkeyWithEncryptPubkey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s getGenkeysWithEncryptPubkey - query, GroupCount: %d, MemberPubkey: %s, Offset: %d, Limit: %d, HasVersionRanges: %t",
		constants.LogPrefixRepo, len(groupIDs), logmask.Pubkey(memberPubkey), offset, limit, versionRanges != nil)

	if len(groupIDs) == 0 {
		return []*GenkeyWithEncryptPubkey{}, nil
	}

	var results []*GenkeyWithEncryptPubkey

	// 1. Query the genkeys first
	var genKeys []*modelGorm.GroupGenKey
	query := r.db.DB.Where("group_id IN ? AND member_pubkey = ?", groupIDs, memberPubkey)

	// If there are version ranges, add the version filter conditions
	if len(versionRanges) > 0 {
		var versionConditions []string
		var versionArgs []interface{}

		for groupID, versionRange := range versionRanges {
			// Incremental query: ver > fromVer AND ver <= toVer
			versionConditions = append(versionConditions, "(group_id = ? AND ver > ? AND ver <= ?)")
			versionArgs = append(versionArgs, groupID, versionRange.FromVer, versionRange.ToVer)
		}

		if len(versionConditions) > 0 {
			var builder strings.Builder
			builder.WriteString("(")
			builder.WriteString(versionConditions[0])
			for i := 1; i < len(versionConditions); i++ {
				builder.WriteString(" OR ")
				builder.WriteString(versionConditions[i])
			}
			builder.WriteString(")")
			query = query.Where(builder.String(), versionArgs...)
		}
	}

	query = query.Order("inserted_at DESC, id DESC")

	// A limit of -1 means querying all records
	if limit > 0 {
		query = query.Offset(offset).Limit(limit)
	}

	if err := query.Find(&genKeys).Error; err != nil {
		logger.Debugf("%s getGenkeysWithEncryptPubkey - failed to query genkeys: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	// 2. For each genkey, query the corresponding encrypt_pubkey, joined by trace_id
	fallbacks := 0
	for _, genKey := range genKeys {
		// Get the corresponding change_log table name from group_id
		changeLogTableName := modelGorm.GetChangeLogTableName(genKey.GroupID)

		var encryptPubkey string
		err := r.db.DB.Table(changeLogTableName).
			Select("member_encrypt_pubkey").
			Where("group_id = ? AND trace_id = ? AND change_type = ?", genKey.GroupID, genKey.TraceID, "genkey").
			Limit(1).
			Scan(&encryptPubkey).Error
		if err != nil {
			logger.Debugf("%s getGenkeysWithEncryptPubkey - failed to query encrypt_pubkey, GroupID: %s, TraceID: %d, Error: %v",
				constants.LogPrefixRepo, genKey.GroupID, genKey.TraceID, log.SafeErr(err))
			// If the query fails, use member_pubkey as the fallback
			encryptPubkey = genKey.MemberPubkey
			fallbacks++
		}

		results = append(results, &GenkeyWithEncryptPubkey{
			GroupGenKey:   genKey,
			EncryptPubkey: encryptPubkey,
		})
	}

	if fallbacks > 0 {
		logger.Warnf("%s getGenkeysWithEncryptPubkey - encrypt_pubkey query failed for %d of %d genkeys, member_pubkey used instead",
			constants.LogPrefixRepo, fallbacks, len(genKeys))
	}
	logger.Debugf("%s getGenkeysWithEncryptPubkey - query succeeded, Count: %d", constants.LogPrefixRepo, len(results))
	return results, nil
}

// GetLatestGenkeysByGroupIDsAndMember gets, by a list of group IDs and a member public key, the latest generation genkey of each group (the one with the highest version number)
func (r *GroupKeyRepo) GetLatestGenkeysByGroupIDsAndMember(ctx *apicontext.ApiContext, groupIDs []string, memberPubkey string) ([]*GenkeyWithEncryptPubkey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetLatestGenkeysByGroupIDsAndMember - query, GroupCount: %d, MemberPubkey: %s",
		constants.LogPrefixRepo, len(groupIDs), logmask.Pubkey(memberPubkey))

	if len(groupIDs) == 0 {
		return []*GenkeyWithEncryptPubkey{}, nil
	}

	var results []*GenkeyWithEncryptPubkey

	// Query the latest genkey of each group
	fallbacks := 0
	for _, groupID := range groupIDs {
		var genKey modelGorm.GroupGenKey
		err := r.db.DB.Where("group_id = ? AND member_pubkey = ?", groupID, memberPubkey).
			Order("ver DESC").
			First(&genKey).Error

		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("%s GetLatestGenkeysByGroupIDsAndMember - genkey not found for group, GroupID: %s", constants.LogPrefixRepo, groupID)
				continue
			}
			logger.Debugf("%s GetLatestGenkeysByGroupIDsAndMember - query failed, GroupID: %s, Error: %v", constants.LogPrefixRepo, groupID, log.SafeErr(err))
			return nil, err
		}

		// Query the corresponding encrypt_pubkey
		changeLogTableName := modelGorm.GetChangeLogTableName(genKey.GroupID)
		var encryptPubkey string
		err = r.db.DB.Table(changeLogTableName).
			Select("member_encrypt_pubkey").
			Where("group_id = ? AND trace_id = ? AND change_type = ?", genKey.GroupID, genKey.TraceID, constants.ChangeTypeGenkey).
			Limit(1).
			Scan(&encryptPubkey).Error

		if err != nil {
			logger.Debugf("%s GetLatestGenkeysByGroupIDsAndMember - failed to query encrypt_pubkey, GroupID: %s, TraceID: %s, Error: %v",
				constants.LogPrefixRepo, genKey.GroupID, genKey.TraceID, log.SafeErr(err))
			// If the query fails, use member_pubkey as the fallback
			encryptPubkey = genKey.MemberPubkey
			fallbacks++
		}

		results = append(results, &GenkeyWithEncryptPubkey{
			GroupGenKey:   &genKey,
			EncryptPubkey: encryptPubkey,
		})
	}

	if fallbacks > 0 {
		logger.Warnf("%s GetLatestGenkeysByGroupIDsAndMember - encrypt_pubkey query failed for %d of %d groups, member_pubkey used instead",
			constants.LogPrefixRepo, fallbacks, len(groupIDs))
	}
	logger.Debugf("%s GetLatestGenkeysByGroupIDsAndMember - query succeeded, Count: %d", constants.LogPrefixRepo, len(results))
	return results, nil
}

// GetLatestGenkeysByMemberOptimizedWithTx queries the latest genkey of all groups of a user using an external transaction
// Query strategy: aggregate directly from group_gen_keys by group_id and take the row with the highest ver for each group
func (r *GroupKeyRepo) GetLatestGenkeysByMemberOptimizedWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, memberPubkey string) ([]*GenkeyWithEncryptPubkey, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - transaction query, MemberPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(memberPubkey))

	var allResults []dto.LatestGenkeyQueryResult
	logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - start querying the latest genkey of each group", constants.LogPrefixRepo)

	// PostgreSQL: DISTINCT ON + ORDER BY guarantees only the row with the highest ver (and the highest id for equal ver) is taken for each group_id
	latestQuery := tx.
		Table(constants.TableNameGroupGenKeys+" gk").
		Select(`DISTINCT ON (gk.group_id)
			gk.group_id,
			gk.member_pubkey,
			gk.ver,
			gk.encrypted_key,
			gk.trace_id`).
		Where("gk.member_pubkey = ?", memberPubkey).
		Order("gk.group_id, gk.ver DESC, gk.id DESC")

	if err := latestQuery.Scan(&allResults).Error; err != nil {
		logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - failed to query the latest genkey: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - latest genkey query finished, Count: %d",
		constants.LogPrefixRepo, len(allResults))

	// Convert to the GenkeyWithEncryptPubkey structure
	genkeyResults := make([]*GenkeyWithEncryptPubkey, 0, len(allResults))

	// ========== Batch query encrypt_pubkey to avoid the N+1 problem ==========
	// Group by change_log table
	type EncryptPubkeyKey struct {
		GroupID string
		TraceID string
	}

	// Group the traceID lists by table name
	tableTraceMap := make(map[string]map[EncryptPubkeyKey]bool)

	for _, result := range allResults {
		if result.Ver == 0 {
			continue // skip groups without a genkey
		}

		tableName := modelGorm.GetChangeLogTableName(result.GroupID)
		if tableTraceMap[tableName] == nil {
			tableTraceMap[tableName] = make(map[EncryptPubkeyKey]bool)
		}
		tableTraceMap[tableName][EncryptPubkeyKey{GroupID: result.GroupID, TraceID: result.TraceID}] = true
	}

	// Batch query encrypt_pubkey of each table
	encryptPubkeyMap := make(map[EncryptPubkeyKey]string)

	failedTables := 0
	for tableName, traceMap := range tableTraceMap {
		// Build the query conditions
		var conditions []string
		var args []interface{}

		for key := range traceMap {
			conditions = append(conditions, "(group_id = ? AND trace_id = ?)")
			args = append(args, key.GroupID, key.TraceID)
		}

		if len(conditions) == 0 {
			continue
		}

		// Batch query
		type EncryptPubkeyResult struct {
			GroupID             string `gorm:"column:group_id"`
			TraceID             string `gorm:"column:trace_id"`
			MemberEncryptPubkey string `gorm:"column:member_encrypt_pubkey"`
		}

		var results []EncryptPubkeyResult
		conditionStr := "(" + conditions[0]
		for i := 1; i < len(conditions); i++ {
			conditionStr += " OR " + conditions[i]
		}
		conditionStr += ")"

		err := tx.Table(tableName).
			Select("group_id, trace_id, member_encrypt_pubkey").
			Where(conditionStr, args...).
			Where("change_type = ?", constants.ChangeTypeGenkey).
			Scan(&results).Error

		if err != nil {
			logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - batch query of encrypt_pubkey failed, Table: %s, Error: %v",
				constants.LogPrefixRepo, tableName, log.SafeErr(err))
			failedTables++
			continue
		}

		// Build the map
		for _, r := range results {
			encryptPubkeyMap[EncryptPubkeyKey{GroupID: r.GroupID, TraceID: r.TraceID}] = r.MemberEncryptPubkey
		}
	}

	if failedTables > 0 {
		logger.Warnf("%s GetLatestGenkeysByMemberOptimizedWithTx - encrypt_pubkey query failed for %d of %d tables, member_pubkey used instead",
			constants.LogPrefixRepo, failedTables, len(tableTraceMap))
	}
	logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - batch query of encrypt_pubkey finished, queried %d tables, got %d records",
		constants.LogPrefixRepo, len(tableTraceMap), len(encryptPubkeyMap))

	// Assemble the final result
	for _, result := range allResults {
		// If there is no genkey data, skip
		if result.Ver == 0 {
			logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - skip group without genkey: GroupID=%s",
				constants.LogPrefixRepo, result.GroupID)
			continue
		}

		// Get encrypt_pubkey from the map
		key := EncryptPubkeyKey{GroupID: result.GroupID, TraceID: result.TraceID}
		encryptPubkey, ok := encryptPubkeyMap[key]
		if !ok {
			// If not found, use member_pubkey as the fallback
			logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - encrypt_pubkey not found, using fallback, GroupID: %s, TraceID: %s",
				constants.LogPrefixRepo, result.GroupID, result.TraceID)
			encryptPubkey = result.MemberPubkey
		}

		genkeyResults = append(genkeyResults, &GenkeyWithEncryptPubkey{
			GroupGenKey: &modelGorm.GroupGenKey{
				GroupID:      result.GroupID,
				MemberPubkey: result.MemberPubkey,
				Ver:          result.Ver,
				EncryptedKey: result.EncryptedKey,
				TraceID:      result.TraceID,
			},
			EncryptPubkey: encryptPubkey,
		})
	}

	logger.Debugf("%s GetLatestGenkeysByMemberOptimizedWithTx - transaction query succeeded, finally returned: %d",
		constants.LogPrefixRepo, len(genkeyResults))
	return genkeyResults, nil
}

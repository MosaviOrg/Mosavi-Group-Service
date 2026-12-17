package repo

import (
	"errors"

	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

type GroupJoinRequestRepo struct {
	db *infra.Client
}

// JoinRequestSummary is the pending join request summary
type JoinRequestSummary struct {
	GroupID       string `gorm:"column:group_id"`
	PendingCount  int64  `gorm:"column:pending_count"`
	LatestApplyAt int64  `gorm:"column:latest_apply_at"`
}

func NewGroupJoinRequestRepo(db *infra.Client) *GroupJoinRequestRepo {
	return &GroupJoinRequestRepo{db: db}
}

// CreateWithTx creates a join request (using an external transaction)
func (r *GroupJoinRequestRepo) CreateWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, req *modelGorm.GroupJoinRequest) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupJoinRequestRepo.CreateWithTx - create request, GroupID: %s, Applicant: %s", constants.LogPrefixRepo, req.GroupID, logmask.Pubkey(req.ApplicantPubkey))

	if err := tx.Create(req).Error; err != nil {
		logger.Debugf("%s GroupJoinRequestRepo.CreateWithTx - create failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s GroupJoinRequestRepo.CreateWithTx - create succeeded, RequestID: %d", constants.LogPrefixRepo, req.RequestID)
	return nil
}

// GetPendingByApplicantWithTx queries pending requests (using an external transaction)
func (r *GroupJoinRequestRepo) GetPendingByApplicantWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID, applicantPubkey string) (*modelGorm.GroupJoinRequest, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GroupJoinRequestRepo.GetPendingByApplicantWithTx - query, GroupID: %s, Applicant: %s", constants.LogPrefixRepo, groupID, logmask.Pubkey(applicantPubkey))

	var req modelGorm.GroupJoinRequest
	if err := tx.Where("group_id = ? AND applicant_pubkey = ? AND status = ?",
		groupID, applicantPubkey, constants.JoinRequestStatusPending).
		Order("request_id DESC").First(&req).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GroupJoinRequestRepo.GetPendingByApplicantWithTx - record not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GroupJoinRequestRepo.GetPendingByApplicantWithTx - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	return &req, nil
}

// GetJoinRequestsByGroupID gets the list of pending join requests of a group by group ID (paged)
func (r *GroupJoinRequestRepo) GetJoinRequestsByGroupID(ctx *apicontext.ApiContext, groupID string, page, pageSize int) ([]*modelGorm.GroupJoinRequest, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetPendingJoinRequestsByGroupID - query join requests, GroupID: %s, Page: %d, PageSize: %d",
		constants.LogPrefixRepo, groupID, page, pageSize)

	var requests []*modelGorm.GroupJoinRequest
	offset := (page - 1) * pageSize

	if err := r.db.DB.
		Where("group_id = ?", groupID).
		Order("application_at DESC").
		Offset(offset).
		Limit(pageSize + 1). // query one extra row to determine whether there are more
		Find(&requests).Error; err != nil {
		logger.Debugf("%s GetPendingJoinRequestsByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetPendingJoinRequestsByGroupID - query succeeded, Count: %d", constants.LogPrefixRepo, len(requests))
	return requests, nil
}

// GetByGroupIDAndPubkeys queries join requests by group ID and a list of pubkeys
func (r *GroupJoinRequestRepo) GetByGroupIDAndPubkeys(ctx *apicontext.ApiContext, groupID string, pubkeys []string) ([]*modelGorm.GroupJoinRequest, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetByGroupIDAndPubkeys - query join requests, GroupID: %s, PubkeyCount: %d",
		constants.LogPrefixRepo, groupID, len(pubkeys))

	if len(pubkeys) == 0 {
		return []*modelGorm.GroupJoinRequest{}, nil
	}

	var requests []*modelGorm.GroupJoinRequest
	if err := r.db.DB.
		Where("group_id = ? AND applicant_pubkey IN ?", groupID, pubkeys).
		Find(&requests).Error; err != nil {
		logger.Debugf("%s GetByGroupIDAndPubkeys - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetByGroupIDAndPubkeys - query succeeded, Count: %d", constants.LogPrefixRepo, len(requests))
	return requests, nil
}

// DeleteByGroupIDAndPubkeysWithTx deletes the join requests of the given pubkeys in batch (within a transaction)
func (r *GroupJoinRequestRepo) DeleteByGroupIDAndPubkeysWithTx(ctx *apicontext.ApiContext, tx *gorm.DB, groupID string, pubkeys []string) error {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s DeleteByGroupIDAndPubkeysWithTx - delete join requests, GroupID: %s, PubkeyCount: %d",
		constants.LogPrefixRepo, groupID, len(pubkeys))

	if len(pubkeys) == 0 {
		return nil
	}

	if err := tx.
		Where("group_id = ? AND applicant_pubkey IN ?", groupID, pubkeys).
		Delete(&modelGorm.GroupJoinRequest{}).Error; err != nil {
		logger.Debugf("%s DeleteByGroupIDAndPubkeysWithTx - delete failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s DeleteByGroupIDAndPubkeysWithTx - delete succeeded", constants.LogPrefixRepo)
	return nil
}

// CountPendingByApplicant counts the pending join requests of a user
func (r *GroupJoinRequestRepo) CountPendingByApplicant(ctx *apicontext.ApiContext, applicantPubkey string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountPendingByApplicant - count pending requests of the user, ApplicantPubkey: %s", constants.LogPrefixRepo, logmask.Pubkey(applicantPubkey))

	var count int64
	if err := r.db.DB.Model(&modelGorm.GroupJoinRequest{}).
		Where("applicant_pubkey = ? AND status = ?", applicantPubkey, constants.JoinRequestStatusPending).
		Count(&count).Error; err != nil {
		logger.Debugf("%s CountPendingByApplicant - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountPendingByApplicant - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// CountPendingByGroupID counts the pending join requests of a group
func (r *GroupJoinRequestRepo) CountPendingByGroupID(ctx *apicontext.ApiContext, groupID string) (int64, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s CountPendingByGroupID - count pending requests of the group, GroupID: %s", constants.LogPrefixRepo, groupID)

	var count int64
	if err := r.db.DB.Model(&modelGorm.GroupJoinRequest{}).
		Where("group_id = ? AND status = ?", groupID, constants.JoinRequestStatusPending).
		Count(&count).Error; err != nil {
		logger.Debugf("%s CountPendingByGroupID - count failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return 0, err
	}

	logger.Debugf("%s CountPendingByGroupID - count succeeded, Count: %d", constants.LogPrefixRepo, count)
	return count, nil
}

// GetPendingSummaryByGroupID queries the pending summary of the given group
func (r *GroupJoinRequestRepo) GetPendingSummaryByGroupID(ctx *apicontext.ApiContext, groupID string) (*JoinRequestSummary, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetPendingSummaryByGroupID - query pending summary, GroupID: %s", constants.LogPrefixRepo, groupID)

	var summary JoinRequestSummary
	if err := r.db.DB.Model(&modelGorm.GroupJoinRequest{}).
		Select("COUNT(*) AS pending_count, COALESCE(MAX(application_at), 0) AS latest_apply_at").
		Where("group_id = ? AND status = ?", groupID, constants.JoinRequestStatusPending).
		Scan(&summary).Error; err != nil {
		logger.Debugf("%s GetPendingSummaryByGroupID - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}
	summary.GroupID = groupID
	logger.Debugf("%s GetPendingSummaryByGroupID - query succeeded, PendingCount: %d, LatestApplyAt: %d",
		constants.LogPrefixRepo, summary.PendingCount, summary.LatestApplyAt)
	return &summary, nil
}

// GetPendingSummariesByGroupIDs queries the pending summaries of several groups in batch
func (r *GroupJoinRequestRepo) GetPendingSummariesByGroupIDs(ctx *apicontext.ApiContext, groupIDs []string) ([]*JoinRequestSummary, error) {
	subCtx := ctx.Trace()
	logger := log.WithTraceIds(subCtx.GetTraceId(), subCtx.GetRootTraceId())
	logger.Debugf("%s GetPendingSummariesByGroupIDs - query pending summary, GroupCount: %d", constants.LogPrefixRepo, len(groupIDs))

	if len(groupIDs) == 0 {
		return []*JoinRequestSummary{}, nil
	}

	var summaries []*JoinRequestSummary
	if err := r.db.DB.Model(&modelGorm.GroupJoinRequest{}).
		Select("group_id, COUNT(*) AS pending_count, COALESCE(MAX(application_at), 0) AS latest_apply_at").
		Where("group_id IN ? AND status = ?", groupIDs, constants.JoinRequestStatusPending).
		Group("group_id").
		Scan(&summaries).Error; err != nil {
		logger.Debugf("%s GetPendingSummariesByGroupIDs - query failed: %v", constants.LogPrefixRepo, log.SafeErr(err))
		return nil, err
	}

	logger.Debugf("%s GetPendingSummariesByGroupIDs - query succeeded, Count: %d", constants.LogPrefixRepo, len(summaries))
	return summaries, nil
}

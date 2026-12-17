package service

import (
	"encoding/json"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

func (s *GroupService) sendJoinRequestSummaryToGroup(apiCtx *apicontext.ApiContext, groupID string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryToGroup - failed to query group: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	adminRoles, err := s.groupRoleRepo.GetMembersByRoleID(apiCtx, groupID, constants.RoleAdmin)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryToGroup - failed to query admins: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	targetMap := make(map[string]struct{})
	if group.OwnerPubkey != "" {
		targetMap[group.OwnerPubkey] = struct{}{}
	}
	for _, role := range adminRoles {
		if role.MemberPubkey == "" {
			continue
		}
		targetMap[role.MemberPubkey] = struct{}{}
	}

	if len(targetMap) == 0 {
		logger.Debugf("%s sendJoinRequestSummaryToGroup - no members to push to, GroupID: %s", constants.LogPrefixService, groupID)
		return nil
	}

	summary, err := s.groupJoinRepo.GetPendingSummaryByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryToGroup - failed to query the pending summary: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	data := map[string]dto.ApplyInfoItem{
		groupID: {
			LatestApplyAt: summary.LatestApplyAt,
			PendingCount:  summary.PendingCount,
		},
	}

	message := dto.UpdateApplyInfoMessage{
		Action: constants.ActionUpdateApplyInfo,
		Data:   data,
	}

	payload, err := json.Marshal(message)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryToGroup - failed to serialize the message: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	targets := make([]string, 0, len(targetMap))
	for pubkey := range targetMap {
		targets = append(targets, pubkey)
	}

	if err := s.switchboardClient.SendForward(apiCtx, targets, payload); err != nil {
		logger.Debugf("%s sendJoinRequestSummaryToGroup - send failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s sendJoinRequestSummaryToGroup - sent, GroupID: %s, Targets: %d",
		constants.LogPrefixService, groupID, len(targets))
	return nil
}

func (s *GroupService) sendJoinRequestSummaryListToUser(apiCtx *apicontext.ApiContext, pubkey string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	ownerGroups, err := s.groupRepo.GetGroupIDsByOwnerPubkey(apiCtx, pubkey)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryListToUser - failed to query owner groups: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	adminGroups, err := s.groupRoleRepo.GetGroupIDsByRoleAndMemberPubkey(apiCtx, pubkey, constants.RoleAdmin)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryListToUser - failed to query admin groups: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	groupIDMap := make(map[string]struct{}, len(ownerGroups)+len(adminGroups))
	for _, groupID := range ownerGroups {
		if groupID == "" {
			continue
		}
		groupIDMap[groupID] = struct{}{}
	}
	for _, groupID := range adminGroups {
		if groupID == "" {
			continue
		}
		groupIDMap[groupID] = struct{}{}
	}

	data := make(map[string]dto.ApplyInfoItem)
	if len(groupIDMap) > 0 {
		groupIDs := make([]string, 0, len(groupIDMap))
		for groupID := range groupIDMap {
			groupIDs = append(groupIDs, groupID)
		}

		summaries, err := s.groupJoinRepo.GetPendingSummariesByGroupIDs(apiCtx, groupIDs)
		if err != nil {
			logger.Debugf("%s sendJoinRequestSummaryListToUser - failed to query the pending summary: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		for _, summary := range summaries {
			if summary.PendingCount <= 0 {
				continue
			}
			data[summary.GroupID] = dto.ApplyInfoItem{
				LatestApplyAt: summary.LatestApplyAt,
				PendingCount:  summary.PendingCount,
			}
		}
	}

	if len(data) == 0 {
		logger.Debugf("%s sendJoinRequestSummaryListToUser - no pending requests, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(pubkey))
		return nil
	}

	message := dto.UpdateApplyInfoMessage{
		Action: constants.ActionUpdateApplyInfoList,
		Data:   data,
	}

	payload, err := json.Marshal(message)
	if err != nil {
		logger.Debugf("%s sendJoinRequestSummaryListToUser - failed to serialize the message: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	if err := s.switchboardClient.SendForward(apiCtx, []string{pubkey}, payload); err != nil {
		logger.Debugf("%s sendJoinRequestSummaryListToUser - send failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return err
	}

	logger.Debugf("%s sendJoinRequestSummaryListToUser - sent, Pubkey: %s, Groups: %d",
		constants.LogPrefixService, logmask.Pubkey(pubkey), len(data))
	return nil
}

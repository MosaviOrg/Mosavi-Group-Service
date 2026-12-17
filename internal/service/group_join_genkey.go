package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// JoinMemberGenkey is an outsider reporting the genkey
func (s *GroupService) JoinMemberGenkey(apiCtx *apicontext.ApiContext, groupID string, params req.PostMemberJoinGenkeyParams) (res.PostMemberJoinGenkeyResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s JoinMemberGenkey - start handling report genkey, GroupID: %s", constants.LogPrefixService, groupID)

	var response res.PostMemberJoinGenkeyResponseData
	joinPubkey := apiCtx.GetPubkey()
	if joinPubkey == "" {
		logger.Debugf("%s JoinMemberGenkey - joiner public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	if params.MemberGenkey.EncryptedKey == "" || params.MemberGenkey.Pubkey == "" {
		logger.Debugf("%s JoinMemberGenkey - genkey parameters are incomplete", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}
	if params.MemberGenkey.Pubkey != joinPubkey {
		logger.Debugf("%s JoinMemberGenkey - encryptPubkey does not match, EncryptPubkey: %s, JoinPubkey: %s",
			constants.LogPrefixService, logmask.Pubkey(params.MemberGenkey.Pubkey), logmask.Pubkey(joinPubkey))
		return response, xerror.RequestParamsError
	}

	// Join ticket: a new member must just have passed the invitation signature check of member/join (state="pending").
	// Checked before the group state and the version numbers, so a caller without a ticket learns neither the current
	// genkeyVer nor whether the group exists / requires review. Members already in the group (client retries) need no
	// ticket, so the call stays idempotent.
	activeMember, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, joinPubkey)
	if err != nil {
		logger.Debugf("%s JoinMemberGenkey - failed to query the joiner's member state: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if activeMember == nil {
		if err := s.joinGuard.CheckTicket(apiCtx, groupID, joinPubkey); err != nil {
			logger.Debugf("%s JoinMemberGenkey - no valid join ticket, GroupID: %s, Pubkey: %s, Err: %v",
				constants.LogPrefixService, groupID, logmask.Pubkey(joinPubkey), log.SafeErr(err))
			return response, err
		}
	}

	var responseData res.PostMemberJoinGenkeyResponseData
	var clientGenKey *modelGorm.GroupClientGenKey
	var shouldSendJoin bool
	var forwardMembers []*modelGorm.GroupMember
	var forwardMetadata *modelGorm.GroupMetadataHistory
	var forwardDTO dto.CreateGroupDTO

	err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
		// 1) Lock groups
		var group modelGorm.Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("group_id = ?", groupID).
			First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("%s JoinMemberGenkey - group does not exist: %s", constants.LogPrefixService, groupID)
				return xerror.GroupNotFound
			}
			logger.Debugf("%s JoinMemberGenkey - failed to query group: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if group.Disbanded {
			logger.Debugf("%s JoinMemberGenkey - group is disbanded, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.Newf(xerror.RequestParamsError.Code, "group is disbanded")
		}
		// a deployment that has disabled joining without review no longer accepts no-review join reports (when the switch is off the condition is the same as before the change)
		if s.joinRequiresReview(&group) {
			logger.Debugf("%s JoinMemberGenkey - the group requires review, GroupID: %s", constants.LogPrefixService, groupID)
			return xerror.Newf(xerror.RequestParamsError.Code, "group requires review")
		}

		// 2) Validate the version numbers (genkey/metadata/admin only)
		if params.VersionNumber.GenkeyVer != group.GenkeyVer {
			return xerror.NewVersionMismatchError(constants.VersionFieldGenkey, group.GenkeyVer, params.VersionNumber.GenkeyVer)
		}

		currentMemberVer := group.MemberVer

		// 3) Idempotent: if already an active member, return directly
		var active modelGorm.GroupMember
		if err := tx.Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, joinPubkey).
			First(&active).Error; err == nil {
			currentMemberVer = group.MemberVer
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			// 4) New member or rejoining

			// Was a member outside the transaction (ticket not checked) but no longer is inside it (removed / left
			// meanwhile): treat it as having no ticket
			if activeMember != nil && s.joinGuard.ticketEnforced() {
				logger.Debugf("%s JoinMemberGenkey - member state changed after the check, rejecting a join without a ticket, GroupID: %s", constants.LogPrefixService, groupID)
				return xerror.JoinRequestExpired
			}

			// Check whether the group member count has reached the limit
			activeCount, err := s.groupMemberRepo.CountActiveMembersWithTx(apiCtx, tx, groupID)
			if err != nil {
				logger.Debugf("%s JoinMemberGenkey - failed to count active members: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if activeCount+1 > int64(constants.GroupMemberLimit) {
				logger.Debugf("%s JoinMemberGenkey - group member count has reached the limit, Count: %d, Limit: %d",
					constants.LogPrefixService, activeCount, constants.GroupMemberLimit)
				return xerror.GroupMemberLimitExceeded
			}

			// Check whether the number of groups the user has joined has reached the limit
			userGroupCount, err := s.groupMemberRepo.CountGroupsByMemberWithTx(apiCtx, tx, joinPubkey)
			if err != nil {
				logger.Debugf("%s JoinMemberGenkey - failed to count the user's groups: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if userGroupCount >= int64(constants.UserMaxGroupCount) {
				logger.Debugf("%s JoinMemberGenkey - the user's group count has reached the limit, Count: %d, Limit: %d",
					constants.LogPrefixService, userGroupCount, constants.UserMaxGroupCount)
				return xerror.UserGroupLimitExceeded
			}

			// Join rate limit, after all other checks of a new member
			if err := s.joinGuard.CheckRate(apiCtx, groupID, joinPubkey, apiCtx.ClientIP); err != nil {
				return err
			}

			now := time.Now().UnixMilli()
			newMemberVer := group.MemberVer + 1
			shouldSendJoin = true

			var existing modelGorm.GroupMember
			err = tx.Where("group_id = ? AND member_pubkey = ?", groupID, joinPubkey).
				Order("id DESC").First(&existing).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}

			if errors.Is(err, gorm.ErrRecordNotFound) {
				member := &modelGorm.GroupMember{
					GroupID:      groupID,
					MemberPubkey: joinPubkey,
					JoinVer:      newMemberVer,
					JoinedAt:     now,
					LeftVer:      nil,
					LeftAt:       nil,
					Alias:        nil,
				}
				if err := s.groupMemberRepo.CreateWithTx(apiCtx, tx, member); err != nil {
					return err
				}
			} else {
				if err := tx.Model(&modelGorm.GroupMember{}).
					Where("id = ?", existing.ID).
					Updates(map[string]interface{}{
						"join_ver":  newMemberVer,
						"joined_at": now,
						"left_ver":  nil,
						"left_at":   nil,
					}).Error; err != nil {
					return err
				}
			}

			// 5) Write the genkey (using the current genkey_ver)
			genKey := &modelGorm.GroupGenKey{
				TraceID:      apiCtx.GetTraceId(),
				GroupID:      groupID,
				Ver:          group.GenkeyVer,
				MemberPubkey: joinPubkey,
				EncryptedKey: params.MemberGenkey.EncryptedKey,
			}
			if err := s.groupKeyRepo.CreateGenKeyWithTx(apiCtx, tx, genKey); err != nil {
				return err
			}

			// 6) Update member_ver (the latest value after locking, +1)
			if err := s.groupRepo.UpdateMemberVersionsWithTx(apiCtx, tx, groupID, newMemberVer, group.GenkeyVer, group.MetadataVer); err != nil {
				return err
			}

			if err := s.groupRepo.UpdateUnhandledWithTx(apiCtx, tx, groupID, true); err != nil {
				return err
			}

			// 7) Validate gen_pubkey uniqueness
			tableName := s.changeLogRepo.GetChangeLogTableName(groupID)
			if err := s.changeLogRepo.CheckGenPubkeyUniquenessWithTx(apiCtx, tx, tableName, params.GenPubkey, groupID, group.GenkeyVer); err != nil {
				return err
			}

			// 8) Write the change log (member version change)
			payload := datatypes.JSON(mustMarshal(map[string]string{"action": constants.ActionMemberJoinGenkey}))

			changeLogs := []modelGorm.GroupChangeLog{
				{
					TraceID:             apiCtx.GetTraceId(),
					GroupID:             groupID,
					Ver:                 newMemberVer,
					ChangeType:          constants.ChangeTypeMember,
					ActorPubkey:         joinPubkey,
					GenPubkey:           &params.GenPubkey,
					MemberEncryptPubkey: &joinPubkey,
					Payload:             payload,
				},
				{
					TraceID:             apiCtx.GetTraceId(),
					GroupID:             groupID,
					Ver:                 group.GenkeyVer,
					ChangeType:          constants.ChangeTypeGenkey,
					ActorPubkey:         joinPubkey,
					GenPubkey:           &params.GenPubkey,
					MemberEncryptPubkey: &joinPubkey,
					Payload:             payload,
				},
			}
			if err := s.changeLogRepo.BatchCreateWithTx(apiCtx, tx, tableName, changeLogs); err != nil {
				return err
			}

			// 8) Get the group genkey
			clientGenKey, err = s.groupKeyRepo.GetLatestClientGenKeyByGroupID(apiCtx, groupID)
			if err != nil {
				logger.Debugf("%s JoinMember - failed to query client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			if clientGenKey == nil {
				logger.Debugf("%s JoinMember - client genkey not found, GroupID: %s", constants.LogPrefixService, groupID)
				return xerror.WithCause(xerror.DatabaseError, fmt.Errorf("JoinMember - client genkey not found, GroupID: %s", groupID))
			}

			currentMemberVer = newMemberVer
			if err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID); err != nil {
				logger.Debugf("%s JoinMemberGenkey - failed to send Nostr event: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
		}

		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
			logger.Errorf("%s JoinMemberGenkey - failed to deserialize admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
			adminList = []string{}
		}
		if len(adminList) == 0 || adminList == nil {
			adminList = []string{}
		}

		var metadata modelGorm.GroupMetadataHistory
		if err := tx.Where("group_id = ? AND ver = ?", groupID, group.MetadataVer).
			First(&metadata).Error; err != nil {
			logger.Debugf("%s JoinMemberGenkey - failed to query metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return err
		}

		if shouldSendJoin {
			members, err := s.groupMemberRepo.GetActiveMembersWithTx(apiCtx, tx, groupID)
			if err != nil {
				logger.Debugf("%s JoinMemberGenkey - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
				return err
			}
			forwardMembers = members
			forwardMetadata = &metadata
			forwardDTO = dto.CreateGroupDTO{
				GroupID:       groupID,
				FounderPubkey: group.OwnerPubkey,
				AdminList:     adminList,
				MemberVer:     currentMemberVer,
				GenkeyVer:     group.GenkeyVer,
				MetadataVer:   group.MetadataVer,
				MinAppVersion: group.MinAppVersion,
			}
		}

		genkeyResponse := &res.GenkeyResponse{
			EncryptedKey:  params.MemberGenkey.EncryptedKey,
			EncryptPubkey: joinPubkey,
		}

		// Use the metadata read in this transaction (forwardMetadata is nil when a member already in the group retries,
		// which used to panic here)
		var burnAfterReadDTO *dto.BurnAfterReadDTO
		if len(metadata.BurnAfterRead) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(metadata.BurnAfterRead, &bar); err == nil {
				burnAfterReadDTO = &dto.BurnAfterReadDTO{Type: bar.Type, TTL: bar.TTL}
			}
		}

		responseData = res.PostMemberJoinGenkeyResponseData{
			VersionNumber: res.VersionNumber{
				MemberVer:   currentMemberVer,
				GenkeyVer:   group.GenkeyVer,
				MetadataVer: group.MetadataVer,
			},
			GroupID: groupID,
			Seed:    group.Seed,
			Owner:   group.OwnerPubkey,
			Metadata: dto.GroupMetadata{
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
				BurnAfterRead:         burnAfterReadDTO,
			},
			AdminList: adminList,
			Genkey:    genkeyResponse,
		}

		return nil
	})
	if err != nil {
		logger.Debugf("%s JoinMemberGenkey - failed to report genkey: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}

	// After the transaction succeeds, invalidate the active member cache of the group
	s.groupMemberRepo.InvalidateMembersCache(groupID)

	if shouldSendJoin {
		// The join ticket is single use: delete it after a successful join (joining again after leaving goes through member/join again)
		s.joinGuard.ConsumeTicket(apiCtx, groupID, joinPubkey)
	}

	response = responseData

	if shouldSendJoin && len(forwardMembers) > 0 && forwardMetadata != nil {
		// Build the targetPubkeys map (MemberJoin needs no genkey, because the join is without review)
		targetPubkeys := make(map[string]*MemberWithKey)
		for _, member := range forwardMembers {
			if member.MemberPubkey == joinPubkey {
				continue // exclude the joiner themselves
			}
			targetPubkeys[member.MemberPubkey] = &MemberWithKey{
				Member:         member,
				EncryptedKey:   "", // the MemberJoin notification needs no genkey
				OperatorPubkey: joinPubkey,
			}
		}

		var burnAfterReadDTO *dto.BurnAfterReadDTO
		if len(forwardMetadata.BurnAfterRead) > 0 {
			var bar req.BurnAfterRead
			if err := json.Unmarshal(forwardMetadata.BurnAfterRead, &bar); err == nil {
				burnAfterReadDTO = &dto.BurnAfterReadDTO{Type: bar.Type, TTL: bar.TTL}
			}
		}

		// Build the message data
		messageData := dto.GroupMessageData{
			VersionNumber: dto.VersionNumber{
				MemberVer:   forwardDTO.MemberVer,
				GenkeyVer:   forwardDTO.GenkeyVer,
				MetadataVer: forwardDTO.MetadataVer,
			},
			GroupID:   groupID,
			Owner:     forwardDTO.FounderPubkey,
			AdminList: forwardDTO.AdminList,
			Genkey:    nil, // no genkey needed
			Metadata: dto.GroupMetadata{
				EncryptedMetadata: [][]string{
					{constants.MetadataFieldName, forwardMetadata.NameEnc},
					{constants.MetadataFieldPicture, forwardMetadata.PictureEnc},
					{constants.MetadataFieldNotice, forwardMetadata.NoticeEnc},
				},
				RequireReview:         forwardMetadata.RequireReview,
				Disbanded:             forwardMetadata.Disbanded,
				Version:               forwardMetadata.MinAppVersion,
				MetadataEncryptPubkey: forwardMetadata.EncryptPubkeyForMetadata,
				CreatedAt:             forwardMetadata.InsertedAt / 1000,
				BurnAfterRead:         burnAfterReadDTO,
			},
		}

		// Build the message
		message := dto.Message[dto.GroupMessageData]{
			Action: constants.ActionMemberJoin,
			Data:   messageData,
		}

		// Send the pushes concurrently
		s.switchboardHelper.SendSwitchboardNotificationConcurrently(apiCtx, targetPubkeys, message)
	}

	logger.Debugf("%s JoinMemberGenkey - genkey reported, GroupID: %s, MemberVer: %d",
		constants.LogPrefixService, groupID, response.VersionNumber.MemberVer)
	return response, nil
}

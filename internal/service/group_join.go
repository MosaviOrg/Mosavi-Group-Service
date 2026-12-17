package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"gorm.io/gorm"
)

// JoinMember is a person outside the group joining the group voluntarily
func (s *GroupService) JoinMember(apiCtx *apicontext.ApiContext, groupID string, params req.PostMemberJoinParams) (res.PostMemberJoinResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Debugf("%s JoinMember - start handling join request, GroupID: %s", constants.LogPrefixService, groupID)

	var response res.PostMemberJoinResponseData

	operatorPubkey := apiCtx.GetPubkey()
	if operatorPubkey == "" {
		logger.Debugf("%s JoinMember - applicant public key is empty", constants.LogPrefixService)
		return response, xerror.MissingPubkeyError
	}

	group, err := s.groupRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s JoinMember - failed to query group information: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if group.Disbanded {
		logger.Debugf("%s JoinMember - group is disbanded, GroupID: %s", constants.LogPrefixService, groupID)
		return response, xerror.Newf(xerror.RequestParamsError.Code, "group is disbanded")
	}

	// An active member is not allowed to join again
	activeMember, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, operatorPubkey)
	if err != nil {
		logger.Debugf("%s JoinMember - failed to query the applicant's member record: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if activeMember != nil {
		logger.Debugf("%s JoinMember - applicant is already a group member, Pubkey: %s", constants.LogPrefixService, logmask.Pubkey(operatorPubkey))
		genKey, err := s.groupKeyRepo.GetGenKeyByMemberPubkey(apiCtx, groupID, operatorPubkey)
		if err != nil {
			logger.Debugf("%s JoinMember - failed to query member genkey: %v", constants.LogPrefixService, log.SafeErr(err))
			return response, err
		}
		if genKey == nil {
			logger.Debugf("%s JoinMember - member genkey not found, GroupID: %s", constants.LogPrefixService, groupID)
			return response, xerror.WithCause(xerror.DatabaseError, fmt.Errorf("JoinMember - member genkey not found, GroupID: %s", groupID))
		}

		var useEncryptPubkey string
		changeLog, err := s.changeLogRepo.GetByGroupIDChangeTypeAndTraceID(apiCtx, groupID, constants.ChangeTypeGenkey, genKey.TraceID)
		if err != nil {
			logger.Errorf("%s JoinMember - failed to query member genkey: %v", constants.LogPrefixService, log.SafeErr(err))
		}
		if changeLog.MemberEncryptPubkey == nil || *changeLog.MemberEncryptPubkey == "" {
			useEncryptPubkey = genKey.MemberPubkey
		} else {
			useEncryptPubkey = *changeLog.MemberEncryptPubkey
		}
		genkeyResponse := &res.GenkeyResponse{
			EncryptedKey:  genKey.EncryptedKey,
			EncryptPubkey: useEncryptPubkey,
		}

		metadata, err := s.groupMetadataRepo.GetLatestMetadata(apiCtx, groupID)
		if err != nil {
			logger.Debugf("%s JoinMember - failed to query the latest metadata: %v", constants.LogPrefixService, log.SafeErr(err))
			return response, err
		}
		if metadata == nil {
			logger.Debugf("%s JoinMember - metadata not found, GroupID: %s", constants.LogPrefixService, groupID)
			return response, xerror.WithCause(xerror.DatabaseError, fmt.Errorf("JoinMember - metadata not found, GroupID: %s", groupID))
		}

		var adminList []string
		if err := json.Unmarshal(group.AdminList, &adminList); err != nil {
			logger.Errorf("%s JoinMember - failed to deserialize admin_list: %v", constants.LogPrefixService, log.SafeErr(err))
			adminList = []string{}
		}
		if len(adminList) == 0 || adminList == nil {
			adminList = []string{}
		}

		response = res.PostMemberJoinResponseData{
			State: "joined",
			PostMemberJoinApiResponseDataPendingBlock: &res.PostMemberJoinApiResponseDataPendingBlock{
				VersionNumber: &res.VersionNumber{
					MemberVer:   group.MemberVer,
					GenkeyVer:   group.GenkeyVer,
					MetadataVer: group.MetadataVer,
				},
				GroupID: groupID,
				Genkey:  genkeyResponse,
			},
			PostMemberJoinApiResponseDataJoinedBlock: &res.PostMemberJoinApiResponseDataJoinedBlock{
				Owner:     group.OwnerPubkey,
				AdminList: adminList,
				Metadata: &res.GroupMetadataResponse{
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
				},
			},
		}
		return response, nil
	}

	// Check whether the number of groups the user has joined exceeds the limit
	userGroupCount, err := s.groupMemberRepo.CountGroupsByMember(apiCtx, operatorPubkey)
	if err != nil {
		logger.Debugf("%s JoinMember - failed to query the user's group count: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if userGroupCount >= int64(constants.UserMaxGroupCount) {
		logger.Debugf("%s JoinMember - the number of groups the user has joined has reached the limit, Count: %d, Limit: %d",
			constants.LogPrefixService, userGroupCount, constants.UserMaxGroupCount)
		return response, xerror.UserGroupLimitExceeded
	}

	members, err := s.groupMemberRepo.GetByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s JoinMember - failed to query group members: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if int64(len(members)) >= constants.GroupMemberLimit {
		logger.Debugf("%s JoinMember - group member count has reached the limit, Count: %d, Limit: %d", constants.LogPrefixService, len(members), constants.GroupMemberLimit)
		return response, xerror.GroupMemberLimitExceeded
	}

	// A new joiner must carry valid invitation parameters (QR code / group card).
	// Reject if any QR parameter is missing, to prevent a join request without an inviter (fail-open gap).
	// Note: the branch for active members has already returned above and never gets here, so scanning again is not affected.
	if !hasCompleteInviteParams(params) {
		logger.Debugf("%s JoinMember - missing invitation parameters, rejecting joining without an inviter", constants.LogPrefixService)
		return response, xerror.RequestParamsError
	}

	sharedMember, err := s.groupMemberRepo.GetActiveMemberByPubkey(apiCtx, groupID, params.SharedPubkey)
	if err != nil {
		logger.Debugf("%s JoinMember - failed to query the sharing member: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if sharedMember == nil {
		logger.Debugf("%s JoinMember - the sharing member is not an active member, SharedPubkey: %s", constants.LogPrefixService, logmask.Pubkey(params.SharedPubkey))
		return response, xerror.JoinRequestExpired
	}

	if err = validateJoinCreatedAt(params.CreatedAt); err != nil {
		logger.Debugf("%s JoinMember - createdAt is invalid: %v", constants.LogPrefixService, log.SafeErr(err))
		if errors.Is(err, xerror.JoinRequestExpired) {
			return response, xerror.JoinRequestExpired
		}
		return response, xerror.RequestParamsError
	}

	if err = verifyJoinSignature(groupID, params.CreatedAt, params.SharedPubkey, params.Version, params.Sig); err != nil {
		logger.Debugf("%s JoinMember - signature verification failed: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, xerror.RequestParamsError
	}

	// in a deployment that has disabled joining without review, joining a no-review group also writes a review request and returns state="applied"
	// (old clients show "request sent" for applied; when the switch is off the condition is the same as before the change)
	if s.joinRequiresReview(group) {
		// Validate the number of pending requests of the user
		pendingByUser, err := s.groupJoinRepo.CountPendingByApplicant(apiCtx, operatorPubkey)
		if err != nil {
			logger.Debugf("%s JoinMember - failed to count the user's pending requests: %v", constants.LogPrefixService, log.SafeErr(err))
			return response, err
		}
		if pendingByUser >= int64(constants.UserMaxPendingRequests) {
			logger.Debugf("%s JoinMember - the user's pending request count has reached the limit, Count: %d, Limit: %d",
				constants.LogPrefixService, pendingByUser, constants.UserMaxPendingRequests)
			return response, xerror.UserPendingRequestLimitExceeded
		}

		// Validate the number of pending requests of the group
		pendingByGroup, err := s.groupJoinRepo.CountPendingByGroupID(apiCtx, groupID)
		if err != nil {
			logger.Debugf("%s JoinMember - failed to count the group's pending requests: %v", constants.LogPrefixService, log.SafeErr(err))
			return response, err
		}
		if pendingByGroup >= int64(constants.GroupMaxPendingJoins) {
			logger.Debugf("%s JoinMember - the group's pending request count has reached the limit, Count: %d, Limit: %d",
				constants.LogPrefixService, pendingByGroup, constants.GroupMaxPendingJoins)
			return response, xerror.GroupPendingJoinLimitExceeded
		}

		// Join rate limit: distinct groups one pubkey joins / applies to within an hour. Checked after all other checks,
		// so that a request rejected by them consumes no quota
		if err := s.joinGuard.CheckRate(apiCtx, groupID, operatorPubkey, apiCtx.ClientIP); err != nil {
			return response, err
		}

		// Review required: write the join request
		created := false
		err = s.txManager.WithTransaction(apiCtx, func(tx *gorm.DB) error {
			pending, err := s.groupJoinRepo.GetPendingByApplicantWithTx(apiCtx, tx, groupID, operatorPubkey)
			if err != nil {
				return err
			}
			if pending != nil {
				return nil
			}

			nowMillis := time.Now().UnixMilli()
			request := &modelGorm.GroupJoinRequest{
				RequestID:       time.Now().UnixNano(),
				GroupID:         groupID,
				ApplicantPubkey: operatorPubkey,
				SharedPubkey:    params.SharedPubkey,
				Sig:             params.Sig,
				Status:          constants.JoinRequestStatusPending,
				ApplicationAt:   nowMillis,
				HandledAt:       nil,
			}

			if err := s.groupJoinRepo.CreateWithTx(apiCtx, tx, request); err != nil {
				return err
			}
			created = true
			return nil
		})
		if err != nil {
			logger.Debugf("%s JoinMember - failed to write the join request: %v", constants.LogPrefixService, log.SafeErr(err))
			return response, err
		}

		if created {
			if err := s.sendJoinRequestSummaryToGroup(apiCtx, groupID); err != nil {
				logger.Warnf("%s JoinMember - failed to push the join request summary: %v", constants.LogPrefixService, log.SafeErr(err))
			}
		}

		response = res.PostMemberJoinResponseData{
			State: "applied",
		}
		return response, nil
	}

	// No review: return the latest client genkey
	clientGenKey, err := s.groupKeyRepo.GetLatestClientGenKeyByGroupID(apiCtx, groupID)
	if err != nil {
		logger.Debugf("%s JoinMember - failed to query client genkey: %v", constants.LogPrefixService, log.SafeErr(err))
		return response, err
	}
	if clientGenKey == nil {
		logger.Debugf("%s JoinMember - client genkey not found, GroupID: %s", constants.LogPrefixService, groupID)
		return response, xerror.WithCause(xerror.DatabaseError, fmt.Errorf("JoinMember - client genkey not found, GroupID: %s", groupID))
	}

	// Rate limits, after all other checks:
	//  - the join rate of the applicant;
	//  - the sharer count before handing out the group key encrypted with CLIENT_KEY (a member could otherwise sign
	//    invitations for other pubkeys of their own and collect the group keys of many groups without joining them).
	//    A sharer who is the group owner / an admin is not limited (see invite_guard.go)
	if err := s.joinGuard.CheckRate(apiCtx, groupID, operatorPubkey, apiCtx.ClientIP); err != nil {
		return response, err
	}
	if err := s.joinGuard.CheckSharerRate(apiCtx, groupID, params.SharedPubkey, isOwnerOrAdmin(group, params.SharedPubkey)); err != nil {
		return response, err
	}

	// Issue the join ticket: member/join/genkey accepts only applicants that passed the invitation signature check above
	if err := s.joinGuard.IssueTicket(apiCtx, groupID, operatorPubkey); err != nil {
		return response, err
	}
	// For monitoring: a record of handing out the group key encrypted with CLIENT_KEY (applicants that never follow up
	// with member/join/genkey took the key without joining)
	logger.Infof("%s JoinMember - client genkey issued, GroupID: %s, Sharer: %s, Applicant: %s",
		constants.LogPrefixService, groupID, logmask.Pubkey(params.SharedPubkey), logmask.Pubkey(operatorPubkey))

	response = res.PostMemberJoinResponseData{
		State: "pending",
		PostMemberJoinApiResponseDataPendingBlock: &res.PostMemberJoinApiResponseDataPendingBlock{
			VersionNumber: &res.VersionNumber{
				MemberVer:   group.MemberVer,
				GenkeyVer:   group.GenkeyVer,
				MetadataVer: group.MetadataVer,
			},
			GroupID: groupID,
			Genkey: &res.GenkeyResponse{
				EncryptedKey:  clientGenKey.EncryptedKey,
				EncryptPubkey: clientGenKey.EncryptPubkey,
			},
		},
	}

	return response, nil
}

// hasCompleteInviteParams determines whether a join request carries complete invitation parameters (QR code / group card).
// If any of the four parameters is missing the invitation is invalid; used to block joining directly without an inviter.
func hasCompleteInviteParams(params req.PostMemberJoinParams) bool {
	return params.SharedPubkey != "" &&
		params.CreatedAt != 0 &&
		params.Version != "" &&
		params.Sig != ""
}

func validateJoinCreatedAt(createdAt int64) error {
	if createdAt <= 0 {
		return fmt.Errorf("createdAt is empty")
	}
	now := time.Now().Unix()
	if createdAt > now {
		return fmt.Errorf("createdAt is in the future")
	}
	if now-createdAt > constants.JoinQRCodeTTLSeconds {
		return xerror.JoinRequestExpired
	}
	return nil
}

func verifyJoinSignature(groupID string, createdAt int64, sharedPubkey, version, sig string) error {
	message := groupID + strconv.FormatInt(createdAt, 10) + version
	hash := sha256.Sum256([]byte(message))

	pubkeyBytes, err := hex.DecodeString(sharedPubkey)
	if err != nil || len(pubkeyBytes) != 32 {
		return fmt.Errorf("invalid sharedPubkey")
	}
	sigBytes, err := hex.DecodeString(sig)
	if err != nil || len(sigBytes) != 64 {
		return fmt.Errorf("invalid sig")
	}

	pubkey, err := schnorr.ParsePubKey(pubkeyBytes)
	if err != nil {
		return err
	}
	signature, err := schnorr.ParseSignature(sigBytes)
	if err != nil {
		return err
	}

	if !signature.Verify(hash[:], pubkey) {
		return fmt.Errorf("signature mismatch")
	}
	return nil
}

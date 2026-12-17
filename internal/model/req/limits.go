package req

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// Length limits of the client-controlled lists in request bodies. request.BodyParse checks them right after binding,
// before a handler does any work (database, Redis, signature checks), and answers 6400 "<field>: too many ... (max N)".
// The request body as a whole is limited by the BodyLimit middleware (Basic.MaxRequestBodyBytes).

// ListLimits are the configurable limits (from model.Basic); a value <= 0 means no limit
type ListLimits struct {
	SyncGroupList    int // groupList of genkey/list, metadata/list, member/list
	UpgradeGroupList int // groupList of upgrade
}

// ListLimiter is implemented by request bodies that carry client-controlled lists
type ListLimiter interface {
	CheckListLimits(l ListLimits) error
}

func checkLen(field string, n, max int, what string) error {
	if max > 0 && n > max {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, field, "too many %s (max %d)", what, max)
	}
	return nil
}

// eventList: the same count limit as the eventList check (constants.EventListMaxCount), applied in every check mode
func checkEventListLen(eventList []string) error {
	return checkLen("eventList", len(eventList), constants.EventListMaxCount, "events")
}

// member lists can never be longer than a group (constants.GroupMemberLimit)
func checkMemberListLen(field string, n int) error {
	return checkLen(field, n, constants.GroupMemberLimit, "members")
}

// noticeIds can never name more notices than a user holds (constants.GroupNoticeMaxPerUser: older notices are removed
// when a new one is stored); the apps send one id, or none to clear all
func checkNoticeIDListLen(n int) error {
	return checkLen("noticeIds", n, constants.GroupNoticeMaxPerUser, "notices")
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// CheckListLimits implementations (ListLimiter): every request body with a client-controlled list

func (p PostCreateGroupParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}
func (p PostUpdateMetadataParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}
func (p PostAdminOperationParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}
func (p PostMemberOperationParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}
func (p PostMemberJoinGenkeyParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}
func (p PostDisbandGroupParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}
func (p PostGenkeyUpdateParams) CheckListLimits(ListLimits) error {
	return checkEventListLen(p.EventList)
}

func (p PostMemberInviteNoReviewParams) CheckListLimits(ListLimits) error {
	return firstError(checkEventListLen(p.EventList), checkMemberListLen("inviteeGenkeyList", len(p.InviteeGenkeyList)))
}

func (p PostMemberQuitParams) CheckListLimits(ListLimits) error {
	return firstError(checkEventListLen(p.EventList), checkMemberListLen("memberGenkeyList", len(p.MemberGenkeyList)))
}

func (p PostOwnerTransferHandleParams) CheckListLimits(ListLimits) error {
	return firstError(checkEventListLen(p.EventList), checkMemberListLen("memberGenkeyList", len(p.MemberGenkeyList)))
}

func (p HandleJoinRequestsParams) CheckListLimits(ListLimits) error {
	return firstError(checkEventListLen(p.EventList), checkMemberListLen("memberGenkeyList", len(p.MemberGenkeyList)),
		checkMemberListLen("rejectList", len(p.RejectList)))
}

func (p PostGroupUpgradeParams) CheckListLimits(l ListLimits) error {
	return checkLen("groupList", len(p.GroupList), l.UpgradeGroupList, "groups")
}

func (p GenkeyListBodyParams) CheckListLimits(l ListLimits) error {
	return checkLen("groupList", len(p.GroupList), l.SyncGroupList, "groups")
}

func (p MetadataListBodyParams) CheckListLimits(l ListLimits) error {
	return checkLen("groupList", len(p.GroupList), l.SyncGroupList, "groups")
}

func (p GroupMemberListBodyParams) CheckListLimits(l ListLimits) error {
	return checkLen("groupList", len(p.GroupList), l.SyncGroupList, "groups")
}

func (p RemoveGroupNoticesParams) CheckListLimits(ListLimits) error {
	return checkNoticeIDListLen(len(p.NoticeIDs))
}

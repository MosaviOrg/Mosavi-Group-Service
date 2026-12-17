package req

import (
	"errors"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

func events(n int) []string { return make([]string, n) }

func TestCheckListLimits(t *testing.T) {
	l := ListLimits{SyncGroupList: 3, UpgradeGroupList: 2}
	over := constants.GroupMemberLimit + 1
	cases := []struct {
		name  string
		body  ListLimiter
		field string // empty = accepted
	}{
		{"create 10 events", PostCreateGroupParams{EventList: events(10)}, ""},
		{"create 11 events", PostCreateGroupParams{EventList: events(11)}, "eventList"},
		{"metadata update", PostUpdateMetadataParams{EventList: events(11)}, "eventList"},
		{"admin", PostAdminOperationParams{EventList: events(11)}, "eventList"},
		{"member add", PostMemberOperationParams{EventList: events(11)}, "eventList"},
		{"join genkey", PostMemberJoinGenkeyParams{EventList: events(11)}, "eventList"},
		{"disband", PostDisbandGroupParams{EventList: events(11)}, "eventList"},
		{"genkey update", PostGenkeyUpdateParams{EventList: events(11)}, "eventList"},
		{"invite", PostMemberInviteNoReviewParams{InviteeGenkeyList: make([]MemberGenkey, over)}, "inviteeGenkeyList"},
		{"invite ok", PostMemberInviteNoReviewParams{InviteeGenkeyList: make([]MemberGenkey, constants.GroupMemberLimit), EventList: events(2)}, ""},
		{"quit", PostMemberQuitParams{MemberGenkeyList: make([]MemberGenkey, over)}, "memberGenkeyList"},
		{"owner transfer", PostOwnerTransferHandleParams{MemberGenkeyList: make([]EncryptedKey, over)}, "memberGenkeyList"},
		{"join requests", HandleJoinRequestsParams{RejectList: make([]string, over)}, "rejectList"},
		{"join requests events", HandleJoinRequestsParams{EventList: events(11)}, "eventList"},
		{"upgrade 2", PostGroupUpgradeParams{GroupList: make([]GroupUpgradeItem, 2)}, ""},
		{"upgrade 3", PostGroupUpgradeParams{GroupList: make([]GroupUpgradeItem, 3)}, "groupList"},
		{"genkey list", GenkeyListBodyParams{GroupList: make([]GroupGenkey, 4)}, "groupList"},
		{"metadata list", MetadataListBodyParams{GroupList: make([]GroupMetadataVersion, 4)}, "groupList"},
		{"member list", GroupMemberListBodyParams{GroupList: make([]GroupMemberVersion, 4)}, "groupList"},
		{"member list ok", GroupMemberListBodyParams{GroupList: make([]GroupMemberVersion, 3)}, ""},
		{"remove notices: clear all", RemoveGroupNoticesParams{}, ""},
		{"remove notices: one", RemoveGroupNoticesParams{NoticeIDs: []string{"n1"}}, ""},
		{"remove notices: as many as a user holds", RemoveGroupNoticesParams{NoticeIDs: make([]string, constants.GroupNoticeMaxPerUser)}, ""},
		{"remove notices: more than a user holds", RemoveGroupNoticesParams{NoticeIDs: make([]string, constants.GroupNoticeMaxPerUser+1)}, "noticeIds"},
	}
	for _, c := range cases {
		err := c.body.CheckListLimits(l)
		if c.field == "" {
			if err != nil {
				t.Errorf("%s: want accepted, got %v", c.name, err)
			}
			continue
		}
		var xe *xerror.Error
		if !errors.As(err, &xe) || xe.Code != xerror.RequestParamsError.Code || !strings.HasPrefix(xe.Msg, c.field+": too many") {
			t.Errorf("%s: want 6400 on %s, got %v", c.name, c.field, err)
		}
	}
	// a limit <= 0 means no limit
	if err := (PostGroupUpgradeParams{GroupList: make([]GroupUpgradeItem, 100)}).CheckListLimits(ListLimits{}); err != nil {
		t.Fatal(err)
	}
}

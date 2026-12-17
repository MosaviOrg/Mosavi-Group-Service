package service

// scenario tests of /v1/groups/metadata/list and /v1/groups/member/list filtering groups by the caller's membership.
// Requires PostgreSQL (GS_TEST_PG_DSN pointing to a dedicated test database, skipped when not set), reusing the no-review join test environment.

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"gorm.io/datatypes"
)

type memberCheckEnv struct {
	h         *noReviewHarness
	repos     memberCheckRepos
	owner     string // F: group owner
	member    string // A: member in the group
	quitter   string // Q: left the group voluntarily
	kicked    string // K: was removed
	stranger  string // D: never joined (but is a member of another group g2)
	g1, g2    string
	g1PreLeft modelGorm.Group // the g1 version before Q / K left
}

type memberCheckRepos struct {
	key      *repo.GroupKeyRepo
	metadata *repo.GroupMetadataRepo
	member   *repo.GroupMemberRepo
	group    *repo.GroupRepo
}

func newMemberCheckEnv(t *testing.T) *memberCheckEnv {
	t.Helper()
	h := newNoReviewHarness(t, "membercheck")
	svc := h.service(h.cfg)

	_, F := noReviewKey(21)
	_, A := noReviewKey(22)
	_, Q := noReviewKey(23)
	_, K := noReviewKey(24)
	_, D := noReviewKey(25)

	r1, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams("sync-g1", true, "", F, A, Q, K))
	if err != nil {
		t.Fatalf("failed to create group g1: %v", err)
	}
	r2, err := svc.CreateGroup(noReviewCtx(D), noReviewCreateParams("sync-g2", true, "", D, F))
	if err != nil {
		t.Fatalf("failed to create group g2: %v", err)
	}

	changeLogRepo := repo.NewGroupChangeLogRepo(h.client)
	keyRepo := repo.NewGroupKeyRepo(h.client)
	groupRepo := repo.NewGroupRepo(h.client, h.cfg)
	memberRepo := repo.NewGroupMemberRepo(h.client, changeLogRepo, keyRepo, groupRepo, h.rds)

	e := &memberCheckEnv{
		h:     h,
		repos: memberCheckRepos{key: keyRepo, metadata: repo.NewGroupMetadataRepo(h.client), member: memberRepo, group: groupRepo},
		owner: F, member: A, quitter: Q, kicked: K, stranger: D,
		g1: r1.GroupID, g2: r2.GroupID,
	}
	e.g1PreLeft = h.group(e.g1)

	// Q leaves voluntarily and K is removed: same as QuitMember / RemoveMember, writing left_ver / left_at / left_info through UpdateLeftStatusBatch
	e.markLeft(t, Q)
	e.markLeft(t, K)
	return e
}

// markLeft marks a member as left (member_ver +1, left_info records the version snapshot before leaving)
func (e *memberCheckEnv) markLeft(t *testing.T, pubkey string) {
	t.Helper()
	g := e.h.group(e.g1)
	newVer := g.MemberVer + 1
	leftInfo, _ := json.Marshal(dto.MemberLeftInfo{GroupID: e.g1, MetadataVer: g.MetadataVer, GenkeyVer: g.GenkeyVer, MemberVer: g.MemberVer})
	if err := e.h.db.Model(&modelGorm.Group{}).Where("group_id = ?", e.g1).Update("member_ver", newVer).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := e.repos.member.UpdateLeftStatusBatch(noReviewCtx(pubkey), e.h.db, e.g1, []string{pubkey}, newVer, time.Now().UnixMilli(), datatypes.JSON(leftInfo)); err != nil {
		t.Fatal(err)
	}
}

func (e *memberCheckEnv) metadataSvc(disabled bool) *GroupSyncMetadataService {
	cfg := e.h.cfg
	cfg.Basic.GroupSyncMemberCheckDisabled = disabled
	return NewGroupSyncMetadataService(cfg, e.repos.key, e.repos.metadata, e.repos.member, e.repos.group, e.h.rds)
}

func (e *memberCheckEnv) memberSvc(disabled bool) *GroupSyncMemberService {
	cfg := e.h.cfg
	cfg.Basic.GroupSyncMemberCheckDisabled = disabled
	return NewGroupSyncMemberService(cfg, e.repos.key, e.repos.metadata, e.repos.member, e.repos.group, e.h.rds)
}

var syncReqSeq int

func syncRequestID() string {
	syncReqSeq++
	return fmt.Sprintf("sync-req-%d-%d", time.Now().UnixNano(), syncReqSeq)
}

type groupVer struct {
	id  string
	ver req.AdminOperationVersionNumber
}

func (e *memberCheckEnv) metadataList(t *testing.T, svc *GroupSyncMetadataService, caller string, groups ...groupVer) map[string]int64 {
	t.Helper()
	list := make([]req.GroupMetadataVersion, 0, len(groups))
	for _, g := range groups {
		list = append(list, req.GroupMetadataVersion{GroupID: g.id, VersionNumber: g.ver})
	}
	resp, err := svc.GetMetadataList(noReviewCtx(caller), req.PostMetadataListParams{RequestID: syncRequestID(), GroupList: list})
	if err != nil {
		t.Fatalf("metadata/list failed: %v", err)
	}
	got := make(map[string]int64) // groupID -> returned metadataVer
	for _, item := range resp.MetadataList {
		got[item.GroupID] = item.VersionNumber.MetadataVer
	}
	return got
}

func (e *memberCheckEnv) memberList(t *testing.T, svc *GroupSyncMemberService, caller string, groups ...groupVer) map[string][]string {
	t.Helper()
	list := make([]req.GroupMemberVersion, 0, len(groups))
	for _, g := range groups {
		list = append(list, req.GroupMemberVersion{GroupID: g.id, VersionNumber: g.ver})
	}
	resp, err := svc.GetGroupMemberList(noReviewCtx(caller), req.PostGroupMemberListParams{RequestID: syncRequestID(), GroupList: list})
	if err != nil {
		t.Fatalf("member/list failed: %v", err)
	}
	got := make(map[string][]string) // groupID -> ["action:first 8 characters of pubkey"]
	for _, item := range resp.MemberList {
		got[item.GroupID] = append(got[item.GroupID], item.Action+":"+item.Pubkey[:8])
	}
	for k := range got {
		sort.Strings(got[k])
	}
	return got
}

func zero(id string) groupVer { return groupVer{id: id} }

func TestMemberCheckMetadataList(t *testing.T) {
	e := newMemberCheckEnv(t)
	svc := e.metadataSvc(false)
	g1 := e.h.group(e.g1)

	t.Run("member_in_group_returns_latest_metadata", func(t *testing.T) {
		got := e.metadataList(t, svc, e.member, zero(e.g1))
		if v, ok := got[e.g1]; !ok || v != g1.MetadataVer {
			t.Fatalf("expected the latest version %d of g1 to be returned, got %v", g1.MetadataVer, got)
		}
	})

	t.Run("left_voluntarily_returns_snapshot_at_leaving", func(t *testing.T) {
		got := e.metadataList(t, svc, e.quitter, zero(e.g1))
		if v, ok := got[e.g1]; !ok || v != e.g1PreLeft.MetadataVer {
			t.Fatalf("expected the snapshot version %d at leaving to be returned, got %v", e.g1PreLeft.MetadataVer, got)
		}
	})

	t.Run("removed_returns_snapshot_at_leaving", func(t *testing.T) {
		got := e.metadataList(t, svc, e.kicked, zero(e.g1))
		if _, ok := got[e.g1]; !ok {
			t.Fatalf("a removed member should still get the snapshot at leaving, got %v", got)
		}
	})

	t.Run("never_joined_silently_skipped", func(t *testing.T) {
		got := e.metadataList(t, svc, e.stranger, zero(e.g1))
		if len(got) != 0 {
			t.Fatalf("a non-member should not get any group, got %v", got)
		}
	})

	t.Run("mixed_batch_returns_only_own_groups", func(t *testing.T) {
		got := e.metadataList(t, svc, e.stranger, zero(e.g1), zero(e.g2), zero("not-exist-group"))
		if len(got) != 1 {
			t.Fatalf("expected only g2 to be returned, got %v", got)
		}
		if _, ok := got[e.g2]; !ok {
			t.Fatalf("expected g2 to be returned, got %v", got)
		}
	})

	t.Run("empty_list_returns_empty", func(t *testing.T) {
		got := e.metadataList(t, svc, e.stranger)
		if len(got) != 0 {
			t.Fatalf("an empty list should return empty, got %v", got)
		}
	})

	t.Run("switch_off_restores_previous_behaviour", func(t *testing.T) {
		got := e.metadataList(t, e.metadataSvc(true), e.stranger, zero(e.g1))
		if _, ok := got[e.g1]; !ok {
			t.Fatalf("with the switch off the result should match the previous behaviour (non-members are returned too), got %v", got)
		}
	})

	t.Run("cached_batch_path_also_filtered", func(t *testing.T) {
		// Simulate non-member groups mixed into the batch cached in advance by genkey/list
		batch := infra.BatchInfo{
			BatchType: constants.BatchTypeSmall,
			GroupIDs:  []string{e.g1, e.g2},
			VersionRanges: map[string]infra.VersionRange{
				e.g1: {GroupID: e.g1, FromVer: 0, ToVer: int(g1.MetadataVer)},
				e.g2: {GroupID: e.g2, FromVer: 0, ToVer: 1},
			},
		}
		items, err := svc.executeBatchQuery(noReviewCtx(e.stranger), batch, e.stranger)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || items[0].GroupID != e.g2 {
			t.Fatalf("expected only g2 to be returned, got %+v", items)
		}
	})
}

func TestMemberCheckMemberList(t *testing.T) {
	e := newMemberCheckEnv(t)
	svc := e.memberSvc(false)
	pre := req.AdminOperationVersionNumber{MemberVer: e.g1PreLeft.MemberVer, GenkeyVer: e.g1PreLeft.GenkeyVer, MetadataVer: e.g1PreLeft.MetadataVer}

	t.Run("member_in_group_returns_member_changes", func(t *testing.T) {
		got := e.memberList(t, svc, e.member, zero(e.g1))
		if len(got[e.g1]) == 0 {
			t.Fatalf("a member in the group should get the member list, got %v", got)
		}
	})

	t.Run("left_voluntarily_returns_only_own_leave_record", func(t *testing.T) {
		got := e.memberList(t, svc, e.quitter, groupVer{id: e.g1, ver: pre})
		want := constants.MemberActionLeft + ":" + e.quitter[:8]
		if len(got[e.g1]) != 1 || got[e.g1][0] != want {
			t.Fatalf("expected only [%s] to be returned, got %v", want, got)
		}
	})

	t.Run("removed_returns_only_own_leave_record", func(t *testing.T) {
		got := e.memberList(t, svc, e.kicked, groupVer{id: e.g1, ver: pre})
		want := constants.MemberActionLeft + ":" + e.kicked[:8]
		if len(got[e.g1]) != 1 || got[e.g1][0] != want {
			t.Fatalf("expected only [%s] to be returned, got %v", want, got)
		}
	})

	t.Run("never_joined_silently_skipped", func(t *testing.T) {
		got := e.memberList(t, svc, e.stranger, zero(e.g1))
		if len(got) != 0 {
			t.Fatalf("a non-member should not get any member, got %v", got)
		}
	})

	t.Run("mixed_batch_returns_only_own_groups", func(t *testing.T) {
		got := e.memberList(t, svc, e.stranger, zero(e.g1), zero(e.g2), zero("not-exist-group"))
		if len(got) != 1 || len(got[e.g2]) == 0 {
			t.Fatalf("expected only g2 to be returned, got %v", got)
		}
	})

	t.Run("empty_list_returns_empty", func(t *testing.T) {
		got := e.memberList(t, svc, e.stranger)
		if len(got) != 0 {
			t.Fatalf("an empty list should return empty, got %v", got)
		}
	})

	t.Run("switch_off_restores_previous_behaviour", func(t *testing.T) {
		got := e.memberList(t, e.memberSvc(true), e.stranger, zero(e.g1))
		if len(got[e.g1]) == 0 {
			t.Fatalf("with the switch off the result should match the previous behaviour (non-members are returned too), got %v", got)
		}
	})

	t.Run("cached_batch_path_also_filtered", func(t *testing.T) {
		g1 := e.h.group(e.g1)
		vr := map[string]infra.VersionRange{
			e.g1: {GroupID: e.g1, FromVer: 0, ToVer: int(g1.MemberVer)},
			e.g2: {GroupID: e.g2, FromVer: 0, ToVer: int(e.h.group(e.g2).MemberVer)},
		}
		small := infra.BatchInfo{BatchType: constants.BatchTypeSmall, GroupIDs: []string{e.g1, e.g2}, VersionRanges: vr}
		items, err := svc.executeBatchQuery(noReviewCtx(e.stranger), small, e.stranger)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.GroupID != e.g2 {
				t.Fatalf("the small batch should not contain non-member groups, got %+v", items)
			}
		}
		if len(items) == 0 {
			t.Fatal("the small batch should return the members of g2")
		}
		large := infra.BatchInfo{BatchType: constants.BatchTypeLarge, GroupIDs: []string{e.g1}, SingleGroupID: e.g1, PageSize: 500,
			VersionRanges: map[string]infra.VersionRange{e.g1: vr[e.g1]}}
		items, err = svc.executeBatchQuery(noReviewCtx(e.stranger), large, e.stranger)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 0 {
			t.Fatalf("the large batch (non-member groups) should return empty, got %+v", items)
		}
		// The passed batch itself is not modified (the cached snapshot object can be reused safely)
		if len(small.GroupIDs) != 2 || len(small.VersionRanges) != 2 {
			t.Fatalf("the passed batch should not be modified: %+v", small)
		}
	})
}

func TestMemberCheckBatchGetUserMemberships(t *testing.T) {
	e := newMemberCheckEnv(t)
	got, err := e.repos.member.BatchGetUserMemberships(noReviewCtx(e.quitter), e.quitter, []string{e.g1, e.g2, "not-exist-group"})
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := got[e.g1]; !ok || m.Active || !m.HasLeft {
		t.Fatalf("the member who left should be marked as left in g1, got %+v", got)
	}
	if _, ok := got[e.g2]; ok {
		t.Fatalf("the member who left never joined g2 and should not appear, got %+v", got)
	}

	got, err = e.repos.member.BatchGetUserMemberships(noReviewCtx(e.member), e.member, []string{e.g1})
	if err != nil {
		t.Fatal(err)
	}
	if m := got[e.g1]; !m.Active || m.HasLeft {
		t.Fatalf("a member in the group should be Active, got %+v", got)
	}

	got, err = e.repos.member.BatchGetUserMemberships(noReviewCtx(e.member), e.member, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("an empty list should return empty, got %+v, %v", got, err)
	}
}

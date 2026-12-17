package service

// Group creation limits against a real database (requires PostgreSQL: GS_TEST_PG_DSN, skipped when not set; reuses the
// no-review join test harness).

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/encrypt"
)

// addMemberReq builds a member/add request: every current member keeps a key, the new pubkeys carry action "add"
func addMemberReq(g modelGorm.Group, genPub string, current []string, added ...string) req.PostMemberOperationParams {
	list := make([]req.EncryptedKey, 0, len(current)+len(added))
	for _, pk := range current {
		list = append(list, req.EncryptedKey{Pubkey: pk, EncryptedKey: "gk2-" + pk[:8]})
	}
	for _, pk := range added {
		list = append(list, req.EncryptedKey{Pubkey: pk, EncryptedKey: "gk2-" + pk[:8], Action: constants.MemberActionAdd})
	}
	return req.PostMemberOperationParams{
		VersionNumber:    req.MemberOperationVersionNumber{MemberVer: g.MemberVer, GenkeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
		GenPubkey:        genPub,
		MemberGenkeyList: list,
		Metadata: req.MemberOperationMetadata{
			EncryptedMetadata:     [][]string{{constants.MetadataFieldName, "n"}, {constants.MetadataFieldPicture, ""}, {constants.MetadataFieldNotice, ""}},
			MetadataEncryptPubkey: "mp-" + genPub,
		},
		EventList: []string{},
	}
}

func (h *noReviewHarness) groupExists(groupID string) bool {
	h.t.Helper()
	var n int64
	if err := h.db.Model(&modelGorm.Group{}).Where("group_id = ?", groupID).Count(&n).Error; err != nil {
		h.t.Fatal(err)
	}
	return n > 0
}

func isCode(err error, want *xerror.Error) bool {
	var xe *xerror.Error
	return errors.As(err, &xe) && xe.Code == want.Code
}

func TestCreateGroupOwnedCapDB(t *testing.T) {
	h := newNoReviewHarness(t, "create_owned")
	cfg := h.cfg
	cfg.Basic = model.Basic{MaxOwnedGroupsPerPubkey: 2, CreateRateLimitDisabled: true}
	svc := h.service(cfg)
	_, C := noReviewKey(40)
	_, B := noReviewKey(41)

	var ids []string
	for i := 0; i < 2; i++ {
		r, err := svc.CreateGroup(noReviewCtx(C), noReviewCreateParams(fmt.Sprintf("seed-own%d", i), true, "", C, B))
		if err != nil {
			t.Fatalf("group %d: %v", i, err)
		}
		ids = append(ids, r.GroupID)
	}
	if _, err := svc.CreateGroup(noReviewCtx(C), noReviewCreateParams("seed-own2", true, "", C, B)); !isCode(err, xerror.UserOwnedGroupLimitExceeded) {
		t.Fatalf("the 3rd owned group should return 6616, got %v", err)
	}
	if h.groupExists(encrypt.GenerateGroupID(C, "seed-own2")) {
		t.Fatal("a refused create should leave no group")
	}
	// a disbanded group no longer counts
	if err := h.db.Model(&modelGorm.Group{}).Where("group_id = ?", ids[0]).Update("disbanded", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateGroup(noReviewCtx(C), noReviewCreateParams("seed-own3", true, "", C, B)); err != nil {
		t.Fatalf("after one group is disbanded creating should work again: %v", err)
	}
}

// Concurrent creates of one creator cannot together exceed the owned-group cap: the count runs in the create transaction
// under the creator's owner lock.
func TestCreateGroupOwnedCapConcurrentDB(t *testing.T) {
	h := newNoReviewHarness(t, "create_owned_conc")
	cfg := h.cfg
	cfg.Basic = model.Basic{MaxOwnedGroupsPerPubkey: 2, CreateRateLimitDisabled: true}
	svc := h.service(cfg)
	_, C := noReviewKey(44)
	_, B := noReviewKey(45)

	const creates = 8
	var (
		wg               sync.WaitGroup
		mu               sync.Mutex
		created, refused int
		unexpected       []error
	)
	start := make(chan struct{})
	for i := 0; i < creates; i++ {
		params := noReviewCreateParams(fmt.Sprintf("seed-conc%d", i), true, "", C, B)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.CreateGroup(noReviewCtx(C), params)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				created++
			case isCode(err, xerror.UserOwnedGroupLimitExceeded):
				refused++
			default:
				unexpected = append(unexpected, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if len(unexpected) > 0 {
		t.Fatalf("unexpected errors: %v", unexpected)
	}
	var owned int64
	if err := h.db.Model(&modelGorm.Group{}).Where("owner_pubkey = ? AND disbanded = ?", C, false).Count(&owned).Error; err != nil {
		t.Fatal(err)
	}
	if owned != 2 || created != 2 || refused != creates-2 {
		t.Fatalf("owned %d groups, %d creates succeeded, %d refused; want 2, 2, %d", owned, created, refused, creates-2)
	}
}

func TestCreateGroupRatePerCreatorDB(t *testing.T) {
	h := newNoReviewHarness(t, "create_rate")
	cfg := h.cfg
	cfg.Basic = model.Basic{CreateRateGroupsPerCreatorHourly: 2}
	svc := h.service(cfg)
	_, C := noReviewKey(42)
	_, B := noReviewKey(43)

	for i := 0; i < 2; i++ {
		if _, err := svc.CreateGroup(noReviewCtx(C), noReviewCreateParams(fmt.Sprintf("seed-rate%d", i), true, "", C, B)); err != nil {
			t.Fatalf("group %d: %v", i, err)
		}
	}
	if _, err := svc.CreateGroup(noReviewCtx(C), noReviewCreateParams("seed-rate2", true, "", C, B)); !isCode(err, xerror.GroupCreateRateLimitExceeded) {
		t.Fatalf("the creator's 3rd group within the hour should return 6635, got %v", err)
	}
	if h.groupExists(encrypt.GenerateGroupID(C, "seed-rate2")) {
		t.Fatal("a refused create should leave no group")
	}
	// another creator is not affected
	if _, err := svc.CreateGroup(noReviewCtx(B), noReviewCreateParams("seed-rate-b", true, "", B, C)); err != nil {
		t.Fatalf("another creator should not be limited: %v", err)
	}
}

func TestCreateGroupInitialMemberCapDB(t *testing.T) {
	h := newNoReviewHarness(t, "create_initial")
	cfg := h.cfg
	cfg.Basic = model.Basic{CreateMaxInitialMembers: 3}
	svc := h.service(cfg)
	var P []string
	for i := byte(60); i < 64; i++ {
		_, pk := noReviewKey(i)
		P = append(P, pk)
	}
	if _, err := svc.CreateGroup(noReviewCtx(P[0]), noReviewCreateParams("seed-init4", true, "", P...)); !isCode(err, xerror.BatchSizeLimitExceeded) {
		t.Fatalf("4 initial members above the cap of 3 should return 6625, got %v", err)
	}
	if h.groupExists(encrypt.GenerateGroupID(P[0], "seed-init4")) {
		t.Fatal("a refused create should leave no group")
	}
	if _, err := svc.CreateGroup(noReviewCtx(P[0]), noReviewCreateParams("seed-init3", true, "", P[:3]...)); err != nil {
		t.Fatalf("3 initial members should be allowed: %v", err)
	}
}

// Creating groups that list a pubkey uses up nothing of that pubkey: its member/invite counter is untouched, and the
// group owner, an admin and a regular member can still add it afterwards.
func TestCreateGroupDoesNotUseInviteeQuotaDB(t *testing.T) {
	h := newNoReviewHarness(t, "create_invitee")
	cfg := h.cfg
	cfg.Basic = model.Basic{InviteRateGroupsPerInviteeHourly: 2, CreateRateLimitDisabled: true}
	svc := h.service(cfg)
	_, V := noReviewKey(44) // the listed pubkey
	_, O := noReviewKey(45) // owner of a group V is added to afterwards
	_, M := noReviewKey(46) // regular member of a no-review group
	var A []string          // other creators
	for i := byte(50); i < 55; i++ {
		_, pk := noReviewKey(i)
		A = append(A, pk)
	}

	// 5 groups (more than the per-invitee limit of 2) created by different keys, all listing V
	for i, a := range A {
		if _, err := svc.CreateGroup(noReviewCtx(a), noReviewCreateParams(fmt.Sprintf("seed-list%d", i), true, "", a, V)); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	bucket := svc.joinGuard.bucket()
	if n, err := h.rds.Client.SCard(constants.RedisInviteRateInviteeGroupsPrefix + V + ":" + bucket).Result(); err != nil || n != 0 {
		t.Fatalf("creating groups must not count V as invitee, got %d (%v)", n, err)
	}

	// the owner of another group adds V through member/add
	r, err := svc.CreateGroup(noReviewCtx(O), noReviewCreateParams("seed-owner", true, "", O, M))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddMember(noReviewCtx(O), r.GroupID, addMemberReq(h.group(r.GroupID), "genpub-add-owner", []string{O, M}, V)); err != nil {
		t.Fatalf("the owner should still be able to add V: %v", err)
	}
	if !h.isActive(r.GroupID, V) {
		t.Fatal("V should be a member")
	}
	// a regular member of a no-review group invites V twice (the per-invitee limit), the owner once more
	var nr []string
	for _, seed := range []string{"seed-nr1", "seed-nr2", "seed-nr3"} {
		g, err := svc.CreateGroup(noReviewCtx(O), noReviewCreateParams(seed, false, "CK-"+seed, O, M))
		if err != nil {
			t.Fatal(err)
		}
		nr = append(nr, g.GroupID)
	}
	for i := 0; i < 2; i++ {
		if _, err := svc.InviteMemberNoReview(noReviewCtx(M), nr[i], inviteReq(h.group(nr[i]), "genpub-"+fmt.Sprintf("seed-nr%d", i+1), V)); err != nil {
			t.Fatalf("a member's invitation %d of V should succeed: %v", i+1, err)
		}
	}
	// the owner's invitation is not counted and not limited (V has reached 2 invitations by members this hour)
	if _, err := svc.InviteMemberNoReview(noReviewCtx(O), nr[2], inviteReq(h.group(nr[2]), "genpub-seed-nr3", V)); err != nil {
		t.Fatalf("the owner's invitation of V should not be limited: %v", err)
	}
	if n, _ := h.rds.Client.SCard(constants.RedisInviteRateInviteeGroupsPrefix + V + ":" + bucket).Result(); n != 2 {
		t.Fatalf("only the 2 member invitations should count for V, got %d", n)
	}
}

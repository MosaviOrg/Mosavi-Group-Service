package service

// Invite rate limit of member/invite and of member/join for no-review groups against a real database (requires
// PostgreSQL: GS_TEST_PG_DSN, skipped when not set; reuses the no-review join test harness).

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// inviteReq appends a sequence number to genPub on every call: the partial unique index on gen_pubkey of the sharded
// tables (infra/db.go) does not allow writing the same genkey row twice, so every call uses a different value (the
// service only checks genPubkey for uniqueness across groups).
var inviteSeq int

func inviteReq(g modelGorm.Group, genPub string, pubkeys ...string) req.PostMemberInviteNoReviewParams {
	inviteSeq++
	genPub = fmt.Sprintf("%s-%d", genPub, inviteSeq)
	list := make([]req.MemberGenkey, 0, len(pubkeys))
	for _, pk := range pubkeys {
		list = append(list, req.MemberGenkey{Pubkey: pk, EncryptedKey: "gk-" + pk[:8]})
	}
	return req.PostMemberInviteNoReviewParams{
		VersionNumber:     req.MemberOperationVersionNumber{MemberVer: g.MemberVer, GenkeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
		GenPubkey:         genPub,
		InviteeGenkeyList: list,
		EventList:         []string{},
	}
}

func TestInviteMemberRateLimitDB(t *testing.T) {
	h := newNoReviewHarness(t, "invite_rate")
	cfg := h.cfg
	cfg.Basic = model.Basic{InviteRateGroupsPerInviterHourly: 2, InviteRateInviteesPerInviterHourly: 3}
	svc := h.service(cfg)

	_, F := noReviewKey(1) // group owner
	_, A := noReviewKey(2) // admin
	_, M := noReviewKey(3) // regular member
	_, X := noReviewKey(7) // non-member
	var P []string
	for i := byte(10); i < 16; i++ {
		_, pk := noReviewKey(i)
		P = append(P, pk)
	}

	resp, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-inv1", false, "CK-inv1", F, A, M))
	if err != nil {
		t.Fatalf("failed to create the group: %v", err)
	}
	gid := resp.GroupID
	h.makeAdmin(gid, A)
	gp := "genpub-seed-inv1"

	// 1) non-member: rejected with PermissionDenied before the version check (no version leak through 6621)
	g := h.group(gid)
	bad := inviteReq(g, gp, P[0])
	bad.VersionNumber.GenkeyVer = 0
	var xe *xerror.Error
	if _, err = svc.InviteMemberNoReview(noReviewCtx(X), gid, bad); !errors.As(err, &xe) || xe.Code != xerror.PermissionDenied.Code {
		t.Fatalf("a non-member should get PermissionDenied, got %v", err)
	}
	// a member with a wrong version: still 6621 (behaviour before the change)
	var vm *xerror.VersionMismatchWithDataError
	if _, err = svc.InviteMemberNoReview(noReviewCtx(M), gid, bad); !errors.As(err, &vm) {
		t.Fatalf("a member with a wrong version should get 6621, got %v", err)
	}

	// 2) a regular member invites 2 people: success
	first := inviteReq(h.group(gid), gp, P[0], P[1])
	if _, err = svc.InviteMemberNoReview(noReviewCtx(M), gid, first); err != nil {
		t.Fatalf("an invitation by a regular member should succeed: %v", err)
	}
	if !h.isActive(gid, P[0]) || !h.isActive(gid, P[1]) {
		t.Fatal("the invitees should be members")
	}
	// 2b) an invitation that passed every check and fails at commit (the genPubkey of the previous invitation is already
	//     stored) stays counted, for M and for P[2]: counted entries are never taken back (see join_guard.go)
	dup := inviteReq(h.group(gid), gp, P[2])
	dup.GenPubkey = first.GenPubkey
	if _, err = svc.InviteMemberNoReview(noReviewCtx(M), gid, dup); err == nil || errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("reusing a stored genPubkey should fail in the transaction, got %v", err)
	}
	if h.isActive(gid, P[2]) {
		t.Fatal("P[2] should not be a member after the failed invitation")
	}
	bucket := svc.joinGuard.bucket()
	for key, member := range map[string]string{
		constants.RedisInviteRateInviterInviteesPrefix + M + ":" + bucket:  gid + ":" + P[2],
		constants.RedisInviteRateInviteeGroupsPrefix + P[2] + ":" + bucket: gid,
	} {
		if ok, err := h.rds.Client.SIsMember(key, member).Result(); err != nil || !ok {
			t.Fatalf("the invitation that failed at commit should stay counted (%v)", err)
		}
	}
	// 3) 2 more people exceed 3 per hour: 6634, nobody joins, the version does not change
	before := h.group(gid)
	if _, err = svc.InviteMemberNoReview(noReviewCtx(M), gid, inviteReq(before, gp, P[2], P[3])); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("above the people limit should return 6634, got %v", err)
	}
	if h.isActive(gid, P[2]) || h.group(gid).MemberVer != before.MemberVer {
		t.Fatal("no member change when rejected")
	}
	// 4) the group owner and admins are not limited
	if _, err = svc.InviteMemberNoReview(noReviewCtx(F), gid, inviteReq(h.group(gid), gp, P[2], P[3])); err != nil {
		t.Fatalf("the group owner should not be limited: %v", err)
	}
	if _, err = svc.InviteMemberNoReview(noReviewCtx(A), gid, inviteReq(h.group(gid), gp, P[4])); err != nil {
		t.Fatalf("an admin should not be limited: %v", err)
	}

	// 5) review-required group: member/invite is still rejected (behaviour before the change)
	rresp, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-inv-r", true, "", F, M))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.InviteMemberNoReview(noReviewCtx(M), rresp.GroupID, inviteReq(h.group(rresp.GroupID), "genpub-seed-inv-r", P[5])); !errors.As(err, &xe) || xe.Code != xerror.PermissionDenied.Code {
		t.Fatalf("member/invite of a review-required group should be rejected, got %v", err)
	}

	// 6) the sharer count is separate from the inviter count (same limit 2): M's invitation is used in 2 groups, in a 3rd
	//    group it is rejected (the group key is not handed out); M's own member/invite calls keep their quota
	fPriv, _ := noReviewKey(1)
	mPriv, _ := noReviewKey(3)
	var ids []string
	for _, seed := range []string{"seed-inv2", "seed-inv3", "seed-inv4"} {
		r, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams(seed, false, "CK-"+seed, F, M))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.GroupID)
	}
	join := func(gid string, applicantKey byte, signer string) (string, error) {
		createdAt := time.Now().Unix() - 60
		var sp, sig string
		switch signer {
		case "M":
			sp, sig = signJoin(t, mPriv, gid, createdAt, "1.9.0")
		default:
			sp, sig = signJoin(t, fPriv, gid, createdAt, "1.9.0")
		}
		_, J := noReviewKey(applicantKey)
		r, err := svc.JoinMember(noReviewCtx(J), gid, req.PostMemberJoinParams{SharedPubkey: sp, CreatedAt: createdAt, Version: "1.9.0", Sig: sig})
		return r.State, err
	}
	for i, applicant := range []byte{30, 31} {
		if st, err := join(ids[i], applicant, "M"); err != nil || st != "pending" {
			t.Fatalf("sharing in group %d should be allowed: %s %v", i+1, st, err)
		}
	}
	st, err := join(ids[2], 33, "M")
	if !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("the sharer's 3rd group should return 6634, got %s %v", st, err)
	}
	// an invitation signed by the group owner is not limited
	if st, err := join(ids[2], 32, "F"); err != nil || st != "pending" {
		t.Fatalf("sharing by the group owner should be allowed: %s %v", st, err)
	}
	// joins through M's invitation did not use up M's own invitations: M counts 1 group as inviter (gid), a 2nd works.
	// (M's people quota of 3 is full after steps 2 / 2b, so this part runs without the people limit; same counters)
	groupsOnly := h.cfg
	groupsOnly.Basic = model.Basic{InviteRateGroupsPerInviterHourly: 2, InviteRateInviteesPerInviterHourly: -1}
	svcGroups := h.service(groupsOnly)
	if _, err = svcGroups.InviteMemberNoReview(noReviewCtx(M), ids[0], inviteReq(h.group(ids[0]), "genpub-seed-inv2", P[5])); err != nil {
		t.Fatalf("M's own invitation should still be allowed: %v", err)
	}
	if _, err = svcGroups.InviteMemberNoReview(noReviewCtx(M), ids[1], inviteReq(h.group(ids[1]), "genpub-seed-inv3", P[5])); !errors.Is(err, xerror.InviteRateLimitExceeded) {
		t.Fatalf("M's 3rd distinct group as inviter should return 6634, got %v", err)
	}

	// 7) switch off: behaviour before the change
	off := h.cfg
	off.Basic = model.Basic{InviteRateLimitDisabled: true, InviteRateGroupsPerInviterHourly: 1}
	svcOff := h.service(off)
	if _, err = svcOff.InviteMemberNoReview(noReviewCtx(M), gid, inviteReq(h.group(gid), gp, P[5])); err != nil {
		t.Fatalf("with the switch off there should be no limit: %v", err)
	}
}

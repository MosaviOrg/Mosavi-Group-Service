package service

// Join ticket and join rate limit against a real database (requires PostgreSQL: GS_TEST_PG_DSN, skipped when not set;
// reuses the no-review join test harness).

import (
	"errors"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

func (h *noReviewHarness) isActive(groupID, pubkey string) bool {
	h.t.Helper()
	var n int64
	h.db.Model(&modelGorm.GroupMember{}).Where("group_id = ? AND member_pubkey = ? AND left_at IS NULL", groupID, pubkey).Count(&n)
	return n > 0
}

func genkeyReq(g modelGorm.Group, ver int64, pubkey, genPub string) req.PostMemberJoinGenkeyParams {
	return req.PostMemberJoinGenkeyParams{
		VersionNumber: req.MemberOperationVersionNumber{MemberVer: g.MemberVer, GenkeyVer: ver, MetadataVer: g.MetadataVer},
		GenPubkey:     genPub,
		MemberGenkey:  req.MemberGenkey{Pubkey: pubkey, EncryptedKey: "gk-" + pubkey[:8]},
		EventList:     []string{},
	}
}

func TestJoinGenkeyRequiresTicketDB(t *testing.T) {
	h := newNoReviewHarness(t, "join_ticket")
	svc := h.service(h.cfg)

	fPriv, F := noReviewKey(1) // group owner
	_, A := noReviewKey(2)
	_, X := noReviewKey(7) // attacker: knows only the group ID
	_, J := noReviewKey(8) // regular joiner by QR code

	resp, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-ticket", false, "CK-ticket", F, A))
	if err != nil {
		t.Fatalf("failed to create the group: %v", err)
	}
	gid := resp.GroupID
	g := h.group(gid)

	// 1) Reproduction: the attacker reports genkeyVer=0. Before the change this returned 6407 (with the current version
	//    in the message); now it is rejected with 6610 before the version check
	_, err = svc.JoinMemberGenkey(noReviewCtx(X), gid, genkeyReq(g, 0, X, "genpub-x"))
	var xe *xerror.Error
	if !errors.As(err, &xe) || xe.Code != xerror.JoinRequestExpired.Code {
		t.Fatalf("without a ticket 6610 should be returned (no version leak), got %v", err)
	}
	// the correct version does not help either
	if _, err = svc.JoinMemberGenkey(noReviewCtx(X), gid, genkeyReq(g, g.GenkeyVer, X, "genpub-x")); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatalf("the correct version without a ticket should be rejected too, got %v", err)
	}
	// a group that does not exist: also 6610, so existence cannot be told
	if _, err = svc.JoinMemberGenkey(noReviewCtx(X), "ff"+gid[2:], genkeyReq(g, 1, X, "genpub-x")); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatalf("a group that does not exist should return 6610 too, got %v", err)
	}
	if h.isActive(gid, X) {
		t.Fatal("the attacker should not become a member")
	}

	// 2) Regular flow: scan the code -> member/join -> pending -> report the genkey right away
	createdAt := time.Now().Unix() - 60
	sp, sig := signJoin(t, fPriv, gid, createdAt, "1.9.0")
	jr, err := svc.JoinMember(noReviewCtx(J), gid, req.PostMemberJoinParams{SharedPubkey: sp, CreatedAt: createdAt, Version: "1.9.0", Sig: sig})
	if err != nil || jr.State != "pending" {
		t.Fatalf("joining a no-review group by QR code should return pending, got %+v %v", jr, err)
	}
	// the ticket belongs to J only: X still cannot join
	if _, err = svc.JoinMemberGenkey(noReviewCtx(X), gid, genkeyReq(g, g.GenkeyVer, X, "genpub-x")); !errors.Is(err, xerror.JoinRequestExpired) {
		t.Fatalf("someone else's ticket cannot be used, got %v", err)
	}
	// retry after a version conflict (the ticket is still valid)
	var ve *xerror.Error
	if _, err = svc.JoinMemberGenkey(noReviewCtx(J), gid, genkeyReq(g, g.GenkeyVer+5, J, "genpub-j")); !errors.As(err, &ve) || ve.Code != xerror.VersionMismatchError.Code {
		t.Fatalf("with a ticket but a wrong version 6407 should be returned, got %v", err)
	}
	if _, err = svc.JoinMemberGenkey(noReviewCtx(J), gid, genkeyReq(g, g.GenkeyVer, J, "genpub-j")); err != nil {
		t.Fatalf("reporting the genkey with a ticket should succeed: %v", err)
	}
	if !h.isActive(gid, J) {
		t.Fatal("J should be a member")
	}
	// retry while already in the group (idempotent): no ticket needed
	if _, err = svc.JoinMemberGenkey(noReviewCtx(J), gid, genkeyReq(g, g.GenkeyVer, J, "genpub-j")); err != nil {
		t.Fatalf("a retry while already in the group should succeed: %v", err)
	}

	// 3) Fallback switch: the behaviour before the change (the attacker can join directly)
	off := h.cfg
	off.Basic = model.Basic{JoinGenkeyTicketDisabled: true}
	svcOff := h.service(off)
	if _, err = svcOff.JoinMemberGenkey(noReviewCtx(X), gid, genkeyReq(g, g.GenkeyVer, X, "genpub-x")); err != nil {
		t.Fatalf("with the switch off the behaviour before the change should be restored: %v", err)
	}
	if !h.isActive(gid, X) {
		t.Fatal("with the switch off, as before the change: joined directly")
	}
}

func TestJoinMemberRateLimitDB(t *testing.T) {
	h := newNoReviewHarness(t, "join_rate")
	cfg := h.cfg
	cfg.Basic = model.Basic{JoinRateLimitPerPubkeyHourly: 2}
	svc := h.service(cfg)

	fPriv, F := noReviewKey(1)
	_, A := noReviewKey(2)
	_, J := noReviewKey(8)

	var ids []string
	for _, seed := range []string{"seed-r1", "seed-r2", "seed-r3", "seed-r4"} {
		resp, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams(seed, true, "", F, A))
		if err != nil {
			t.Fatalf("failed to create the group: %v", err)
		}
		ids = append(ids, resp.GroupID)
	}
	join := func(gid string, validSig bool) error {
		createdAt := time.Now().Unix() - 60
		sp, sig := signJoin(t, fPriv, gid, createdAt, "1.9.0")
		if !validSig {
			sig = sig[:len(sig)-2] + "00"
		}
		_, err := svc.JoinMember(noReviewCtx(J), gid, req.PostMemberJoinParams{SharedPubkey: sp, CreatedAt: createdAt, Version: "1.9.0", Sig: sig})
		return err
	}
	// the rate check runs after the other checks: a request that fails them consumes no quota
	if err := join(ids[0], false); !errors.Is(err, xerror.RequestParamsError) {
		t.Fatalf("a wrong signature should return 6400, got %v", err)
	}
	if err := join(ids[1], true); err != nil {
		t.Fatalf("the 1st counted group should be allowed: %v", err)
	}
	if err := join(ids[2], true); err != nil {
		t.Fatalf("the 2nd counted group should be allowed (the failed attempt does not count): %v", err)
	}
	if err := join(ids[3], true); !errors.Is(err, xerror.JoinRateLimitExceeded) {
		t.Fatalf("the 3rd distinct group should return 6633, got %v", err)
	}
	// a group already counted can be retried
	if err := join(ids[1], true); err != nil {
		t.Fatalf("retrying the same group should be allowed: %v", err)
	}
}

// A member/join/genkey that passed every check and fails at commit stays counted (counted entries are never taken back,
// see join_guard.go); the retry of the same group does not count again.
func TestJoinGenkeyFailedTransactionStaysCountedDB(t *testing.T) {
	h := newNoReviewHarness(t, "join_rate_tx")
	svc := h.service(h.cfg)

	fPriv, F := noReviewKey(1)
	_, A := noReviewKey(2)
	_, J := noReviewKey(8)

	resp, err := svc.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-rate-tx", false, "CK-rate-tx", F, A))
	if err != nil {
		t.Fatalf("failed to create the group: %v", err)
	}
	gid := resp.GroupID
	createdAt := time.Now().Unix() - 60
	sp, sig := signJoin(t, fPriv, gid, createdAt, "1.9.0")
	if jr, err := svc.JoinMember(noReviewCtx(J), gid, req.PostMemberJoinParams{SharedPubkey: sp, CreatedAt: createdAt, Version: "1.9.0", Sig: sig}); err != nil || jr.State != "pending" {
		t.Fatalf("joining by QR code should return pending, got %+v %v", jr, err)
	}
	key := constants.RedisJoinRatePubkeyPrefix + J + ":" + svc.joinGuard.bucket()
	counted := func() bool {
		ok, err := h.rds.Client.SIsMember(key, gid).Result()
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !counted() {
		t.Fatal("member/join should have counted the group")
	}
	// start from an empty count (as in the next hour) so that member/join/genkey adds the group itself
	h.rds.Client.Del(key)

	// the genPubkey of the group creation is already stored: the insert fails, the transaction rolls back
	g := h.group(gid)
	if _, err := svc.JoinMemberGenkey(noReviewCtx(J), gid, genkeyReq(g, g.GenkeyVer, J, "genpub-seed-rate-tx")); err == nil {
		t.Fatal("reporting a genPubkey that is already stored should fail")
	}
	if h.isActive(gid, J) {
		t.Fatal("J should not be a member after the failed report")
	}
	if !counted() {
		t.Fatal("the request that passed every check should stay counted after the failed commit")
	}
	if _, err := svc.JoinMemberGenkey(noReviewCtx(J), gid, genkeyReq(g, g.GenkeyVer, J, "genpub-rate-tx-j")); err != nil {
		t.Fatalf("reporting the genkey should succeed: %v", err)
	}
	if n, _ := h.rds.Client.SCard(key).Result(); n != 1 {
		t.Fatalf("the retry of the same group should not count again, got %d", n)
	}
}

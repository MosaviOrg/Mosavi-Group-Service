package service

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// eventList check against a database (needs PostgreSQL: set GS_TEST_PG_DSN, otherwise skipped).
// The relay's event table is created in this test's temporary schema (RelaySchema points to it) and is dropped with it.

func newEventListHarness(t *testing.T) *noReviewHarness {
	t.Helper()
	h := newNoReviewHarness(t, "evlist")
	schema := h.cfg.DBConfig.Schema
	old := model.EnvConfig.DBConfig.RelaySchema
	model.EnvConfig.DBConfig.RelaySchema = schema
	t.Cleanup(func() { model.EnvConfig.DBConfig.RelaySchema = old })
	if err := h.db.Exec(fmt.Sprintf(`CREATE TABLE "%s".event (
		id text PRIMARY KEY, pubkey text NOT NULL, created_at bigint NOT NULL, kind integer NOT NULL,
		tags jsonb NOT NULL, expiration_at bigint, content text NOT NULL, sig text NOT NULL, ktag text, ptag text)`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *noReviewHarness) countRows(m any) int64 {
	h.t.Helper()
	var n int64
	if err := h.db.Model(m).Count(&n).Error; err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *noReviewHarness) countRelayEvents() int64 {
	h.t.Helper()
	var n int64
	if err := h.db.Table(model.EnvConfig.DBConfig.GetRelayEventTable()).Count(&n).Error; err != nil {
		h.t.Fatal(err)
	}
	return n
}

func wantErrCode(t *testing.T, err error, code int) {
	t.Helper()
	var xe *xerror.Error
	if !errors.As(err, &xe) || xe.Code != code {
		t.Fatalf("want error code %d, got %v", code, err)
	}
}

func modeCfg(cfg model.Env, mode string) model.Env {
	cfg.Basic.EventListCheckMode = mode
	return cfg
}

// Default mode (enforce)
func TestEventListCheckEnforceDB(t *testing.T) {
	h := newEventListHarness(t)
	svc := h.service(modeCfg(h.cfg, ""))
	F, M := newTestPubkey(t), newTestPubkey(t)
	genPub := newTestPubkey(t)

	params := noReviewCreateParams("evlist-enforce", true, "", F, M)
	params.GenPubkey = genPub

	// 1. the signature does not belong to the pubkey: the whole request is rejected, no group and no stored event
	forged := giftWrap(t, genPub)
	forged.PubKey = newTestPubkey(t)
	forged.ID = forged.GetID()
	params.EventList = []string{eventJSON(t, forged)}
	_, err := svc.CreateGroup(noReviewCtx(F), params)
	wantErrCode(t, err, xerror.RequestParamsError.Code)

	// 2. valid signature but a kind that is not allowed
	params.EventList = []string{eventJSON(t, signedEvent(t, 0, nil))}
	_, err = svc.CreateGroup(noReviewCtx(F), params)
	wantErrCode(t, err, xerror.RequestParamsError.Code)

	// 3. gift wrap addressed to another key
	params.EventList = []string{eventJSON(t, giftWrap(t, newTestPubkey(t)))}
	_, err = svc.CreateGroup(noReviewCtx(F), params)
	wantErrCode(t, err, xerror.RequestParamsError.Code)

	if n := h.countRows(&modelGorm.Group{}); n != 0 {
		t.Fatalf("rejected requests must not create a group, got %d", n)
	}
	if n := h.countRelayEvents(); n != 0 {
		t.Fatalf("rejected requests must not store events, got %d", n)
	}

	// 4. valid gift wraps addressed to the new group key: the group is created and the events are stored
	params.EventList = []string{eventJSON(t, giftWrap(t, genPub)), eventJSON(t, giftWrap(t, genPub))}
	resp, err := svc.CreateGroup(noReviewCtx(F), params)
	if err != nil {
		t.Fatalf("valid create failed: %v", err)
	}
	if n := h.countRelayEvents(); n != 2 {
		t.Fatalf("want 2 stored events, got %d", n)
	}

	// 5. later requests: addressed to a key of this group -> pass; addressed to a key of another group -> rejected
	other := noReviewCreateParams("evlist-other", true, "", M, F)
	otherPub := newTestPubkey(t)
	other.GenPubkey = otherPub
	other.EventList = []string{}
	if _, err := svc.CreateGroup(noReviewCtx(M), other); err != nil {
		t.Fatal(err)
	}
	err = h.db.Transaction(func(tx *gorm.DB) error {
		return svc.sendNostrEventList(noReviewCtx(F), tx, []string{eventJSON(t, giftWrap(t, genPub))}, resp.GroupID)
	})
	if err != nil {
		t.Fatalf("a gift wrap to the group's current key must pass: %v", err)
	}
	err = h.db.Transaction(func(tx *gorm.DB) error {
		return svc.sendNostrEventList(noReviewCtx(F), tx, []string{eventJSON(t, giftWrap(t, otherPub))}, resp.GroupID)
	})
	wantErrCode(t, err, xerror.RequestParamsError.Code)
	if n := h.countRelayEvents(); n != 3 {
		t.Fatalf("want 3 stored events, got %d", n)
	}
}

// report / off: failing events are processed as without the check
func TestEventListCheckReportAndOffDB(t *testing.T) {
	for _, mode := range []string{constants.EventListCheckReport, constants.EventListCheckOff} {
		t.Run("mode="+mode, func(t *testing.T) {
			h := newEventListHarness(t)
			svc := h.service(modeCfg(h.cfg, mode))
			F, M := newTestPubkey(t), newTestPubkey(t)
			params := noReviewCreateParams("evlist-report", true, "", F, M)
			params.GenPubkey = newTestPubkey(t)
			params.EventList = []string{eventJSON(t, signedEvent(t, 1, nil))}
			if _, err := svc.CreateGroup(noReviewCtx(F), params); err != nil {
				t.Fatalf("mode %q must not reject: %v", mode, err)
			}
			if n := h.countRelayEvents(); n != 1 {
				t.Fatalf("want 1 stored event, got %d", n)
			}
		})
	}
}

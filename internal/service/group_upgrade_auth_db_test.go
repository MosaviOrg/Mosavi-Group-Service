package service

// scenario tests of the caller check of POST /v1/groups/upgrade.
// Requires PostgreSQL (GS_TEST_PG_DSN pointing to a dedicated test database, skipped when not set), reusing the no-review join test environment.

import (
	"testing"
	"time"

	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
)

func upgradeItem(groupID string, ver int64, disbanded bool) req.PostGroupUpgradeParams {
	f := false
	return req.PostGroupUpgradeParams{GroupList: []req.GroupUpgradeItem{{
		GroupID:   groupID,
		Seed:      "attacker-seed",
		GenkeyVer: ver,
		Metadata: req.GroupUpgradeMetadata{
			Name:                  "enc-name",
			RequireReview:         &f,
			MetadataEncryptPubkey: "attacker-mp",
			IsDisbanded:           &disbanded,
			CreatedAt:             1,
		},
	}}}
}

type upgradeSnapshot struct {
	disbanded    bool
	seed         string
	metadataVers []int64
	changeLogs   int64
}

func (e *memberCheckEnv) upgradeSnapshot(t *testing.T) upgradeSnapshot {
	t.Helper()
	g := e.h.group(e.g1)
	var vers []int64
	if err := e.h.db.Model(&modelGorm.GroupMetadataHistory{}).Where("group_id = ?", e.g1).Order("ver").Pluck("ver", &vers).Error; err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := e.h.db.Table(modelGorm.GetChangeLogTableName(e.g1)).Where("group_id = ?", e.g1).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return upgradeSnapshot{disbanded: g.Disbanded, seed: g.Seed, metadataVers: vers, changeLogs: n}
}

func (e *memberCheckEnv) upgradeSvc(disabled bool) *GroupService {
	cfg := e.h.cfg
	cfg.Basic.GroupUpgradeAuthCheckDisabled = disabled
	return e.h.service(cfg)
}

func sameSnapshot(a, b upgradeSnapshot) bool {
	if a.disbanded != b.disbanded || a.seed != b.seed || a.changeLogs != b.changeLogs || len(a.metadataVers) != len(b.metadataVers) {
		return false
	}
	for i := range a.metadataVers {
		if a.metadataVers[i] != b.metadataVers[i] {
			return false
		}
	}
	return true
}

func TestUpgradeGroupsRejectsUnauthorizedCallers(t *testing.T) {
	e := newMemberCheckEnv(t)
	svc := e.upgradeSvc(false)
	before := e.upgradeSnapshot(t)

	cases := []struct {
		name      string
		caller    string
		ver       int64
		disbanded bool
	}{
		{"never-joined user + non-existent version + disband", e.stranger, 900001, true},
		{"never-joined user + existing version + disband", e.stranger, 1, true},
		{"member who left + existing version + disband", e.quitter, 1, true},
		{"removed member + non-existent version", e.kicked, 900002, false},
		{"member in group + non-existent version (no genkey of that generation)", e.member, 900003, true},
	}
	for _, c := range cases {
		res, err := svc.UpgradeGroups(noReviewCtx(c.caller), upgradeItem(e.g1, c.ver, c.disbanded))
		if err != nil {
			t.Fatalf("%s: returned error %v", c.name, err)
		}
		if len(res.SuccessList) != 0 || len(res.FailedList) != 1 || res.UpgradeResult != "failed" {
			t.Fatalf("%s: should fail, got %+v", c.name, res)
		}
		if after := e.upgradeSnapshot(t); !sameSnapshot(before, after) {
			t.Fatalf("%s: group data was rewritten before=%+v after=%+v", c.name, before, after)
		}
	}
}

func TestUpgradeGroupsMemberCannotDisbandExistingMetadataVersion(t *testing.T) {
	e := newMemberCheckEnv(t)
	svc := e.upgradeSvc(false)

	// Version 1 already has metadata (written at group creation) and burn_after_read is empty -> enters the transaction and only backfills; isDisbanded must not take effect
	res, err := svc.UpgradeGroups(noReviewCtx(e.member), upgradeItem(e.g1, 1, true))
	if err != nil || res.UpgradeResult != "success" {
		t.Fatalf("a member in the group backfilling burn_after_read should succeed: res=%+v err=%v", res, err)
	}
	after := e.upgradeSnapshot(t)
	if after.disbanded {
		t.Fatal("a version that already has metadata must not be changed to disbanded through upgrade")
	}
	if len(after.metadataVers) != 1 || after.metadataVers[0] != 1 {
		t.Fatalf("no new metadata version should be added: %v", after.metadataVers)
	}
}

func TestUpgradeGroupsMemberUpgradesLegacyVersion(t *testing.T) {
	e := newMemberCheckEnv(t)
	svc := e.upgradeSvc(false)

	// Simulate an old group: the member holds the genkey of version 2, but that version has no metadata (latestGenkey/list lists it as pending upgrade)
	if err := e.h.db.Create(&modelGorm.GroupGenKey{
		TraceID: "upgrade-legacy", GroupID: e.g1, Ver: 2, MemberPubkey: e.member, EncryptedKey: "gk2", InsertedAt: time.Now().UnixMilli(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	res, err := svc.UpgradeGroups(noReviewCtx(e.member), upgradeItem(e.g1, 2, true))
	if err != nil || res.UpgradeResult != "success" {
		t.Fatalf("a member holding the genkey of that generation submitting the old metadata should succeed: res=%+v err=%v", res, err)
	}
	after := e.upgradeSnapshot(t)
	if len(after.metadataVers) != 2 || after.metadataVers[1] != 2 {
		t.Fatalf("the metadata of version 2 should be backfilled: %v", after.metadataVers)
	}
	if !after.disbanded {
		t.Fatal("when backfilling the old group metadata, the disband state in the old data should be kept (same as before the change)")
	}
}

func TestUpgradeGroupsAuthCheckDisabledRestoresOldBehavior(t *testing.T) {
	e := newMemberCheckEnv(t)
	svc := e.upgradeSvc(true)

	res, err := svc.UpgradeGroups(noReviewCtx(e.stranger), upgradeItem(e.g1, 900001, true))
	if err != nil || res.UpgradeResult != "success" {
		t.Fatalf("when the check is turned off the previous behaviour should be restored: res=%+v err=%v", res, err)
	}
	if after := e.upgradeSnapshot(t); !after.disbanded {
		t.Fatal("when the check is turned off the result should match the previous behaviour (disband can be written)")
	}
}

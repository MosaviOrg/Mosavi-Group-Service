package service

// Common part of the no-review join scenario tests (requires PostgreSQL: set GS_TEST_PG_DSN to a dedicated test database, skipped when not set).
// This file and no_review_join_flag_off_db_test.go use only symbols that existed before the change, so they can be placed as is on the commit before the change and run,
// to compare whether the result snapshot with "the switch off" is the same as before the change.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/testutil/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/btcsuite/btcd/btcec/v2"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type noReviewHarness struct {
	t      *testing.T
	cfg    model.Env
	client *infra.Client
	db     *gorm.DB
	rds    *infra.Redis
}

func newNoReviewHarness(t *testing.T, prefix string) *noReviewHarness {
	t.Helper()
	schema := pgtest.New(t, prefix)
	mr := miniredis.RunT(t)
	port, _ := strconv.Atoi(mr.Port())
	cfg := model.Env{
		DBConfig:    schema.DBConfig,
		RedisConfig: model.RedisConfig{Host: mr.Host(), Port: port},
	}
	client := infra.NewClient(cfg) // same as at service startup: create tables + sharding + initial data
	t.Cleanup(func() {
		if sqlDB, err := client.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return &noReviewHarness{t: t, cfg: cfg, client: client, db: client.DB, rds: infra.NewRedis(cfg)}
}

// service builds a GroupService with the given configuration (sharing the same database). Pushes are not sent (no SwitchboardCategory and no
// push Redis: SendForward returns an error that is only logged) and there are no Nostr events.
func (h *noReviewHarness) service(cfg model.Env) *GroupService {
	changeLogRepo := repo.NewGroupChangeLogRepo(h.client)
	keyRepo := repo.NewGroupKeyRepo(h.client)
	groupRepo := repo.NewGroupRepo(h.client, cfg)
	memberRepo := repo.NewGroupMemberRepo(h.client, changeLogRepo, keyRepo, groupRepo, h.rds)
	sb := NewSwitchboardClient(cfg, nil)
	return NewGroupService(cfg, groupRepo, memberRepo, repo.NewGroupOwnerRepo(h.client), repo.NewGroupRoleRepo(h.client),
		keyRepo, repo.NewGroupMetadataRepo(h.client), repo.NewGroupJoinRequestRepo(h.client), changeLogRepo,
		infra.NewTransactionManager(h.client), sb, NewSwitchboardHelperService(cfg, sb), nil, nil, NewJoinGuard(cfg, h.rds))
}

// noReviewKey is a fixed private key (results are reproducible)
func noReviewKey(n byte) (*btcec.PrivateKey, string) {
	var b [32]byte
	b[31] = n
	b[0] = 0x5e
	priv, _ := btcec.PrivKeyFromBytes(b[:])
	return priv, fmt.Sprintf("%x", priv.PubKey().SerializeCompressed()[1:])
}

func noReviewCtx(pubkey string) *apicontext.ApiContext {
	c := apicontext.New()
	c.Pubkey = pubkey
	return c
}

func noReviewCreateParams(seed string, requireReview bool, clientKey string, members ...string) req.PostCreateGroupParams {
	list := make([]req.EncryptedKey, 0, len(members))
	for _, m := range members {
		list = append(list, req.EncryptedKey{Pubkey: m, EncryptedKey: "gk-" + m[:8]})
	}
	return req.PostCreateGroupParams{
		Seed:             seed,
		GenPubkey:        "genpub-" + seed,
		MemberGenkeyList: list,
		Metadata: req.GroupMetadata{
			Name: "name-" + seed, MetadataEncryptPubkey: "mp-" + seed,
			RequireReview: requireReview, EncryptedGenkeyWithClientKey: clientKey,
		},
		EventList: []string{},
	}
}

func (h *noReviewHarness) group(groupID string) modelGorm.Group {
	h.t.Helper()
	var g modelGorm.Group
	if err := h.db.Where("group_id = ?", groupID).First(&g).Error; err != nil {
		h.t.Fatalf("failed to query group: %v", err)
	}
	return g
}

// makeAdmin makes a member an admin by writing to the database directly (same result as AdminOperation: group_roles + groups.admin_list)
func (h *noReviewHarness) makeAdmin(groupID string, pubkeys ...string) {
	h.t.Helper()
	now := time.Now().UnixMilli()
	for _, pk := range pubkeys {
		if err := h.db.Create(&modelGorm.GroupRole{GroupID: groupID, MemberPubkey: pk, RoleID: constants.RoleAdmin, InsertedAt: now, UpdatedAt: now}).Error; err != nil {
			h.t.Fatal(err)
		}
	}
	b, _ := json.Marshal(pubkeys)
	if err := h.db.Model(&modelGorm.Group{}).Where("group_id = ?", groupID).Update("admin_list", datatypes.JSON(b)).Error; err != nil {
		h.t.Fatal(err)
	}
}

// noReviewStep is the comparable result of one step (values that differ each time, such as timestamps and trace, are removed)
type noReviewStep struct {
	Name    string          `json:"name"`
	ErrCode int             `json:"errCode,omitempty"`
	ErrMsg  string          `json:"errMsg,omitempty"`
	Resp    json.RawMessage `json:"resp,omitempty"`
}

func noReviewRecord(name string, resp any, err error) noReviewStep {
	st := noReviewStep{Name: name}
	if err != nil {
		var xe *xerror.Error
		if errors.As(err, &xe) {
			st.ErrCode, st.ErrMsg = xe.Code, xe.Msg
		} else {
			st.ErrMsg = err.Error()
		}
		return st
	}
	b, _ := json.Marshal(resp)
	var v any
	_ = json.Unmarshal(b, &v)
	b, _ = json.Marshal(noReviewStrip(v))
	st.Resp = b
	return st
}

var noReviewVolatile = map[string]bool{"createdAt": true, "insertedAt": true, "updatedAt": true, "joinedAt": true, "leftAt": true, "applicationAt": true, "requestId": true, "traceId": true, "sortId": true}

func noReviewStrip(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			if noReviewVolatile[k] {
				delete(x, k)
			} else {
				x[k] = noReviewStrip(x[k])
			}
		}
	case []any:
		for i := range x {
			x[i] = noReviewStrip(x[i])
		}
	}
	return v
}

// noReviewDBState is the stored result related to the no-review join switch
type noReviewDBState struct {
	Groups        []string `json:"groups"`
	ClientGenKeys []string `json:"clientGenKeys"`
	JoinRequests  []string `json:"joinRequests"`
	ActiveMembers []string `json:"activeMembers"`
}

func (h *noReviewHarness) state() noReviewDBState {
	h.t.Helper()
	var s noReviewDBState
	var gs []modelGorm.Group
	h.db.Order("group_id").Find(&gs)
	for _, g := range gs {
		s.Groups = append(s.Groups, fmt.Sprintf("%s review=%v unhandled=%v ver=%d/%d/%d", g.GroupID[:8], g.RequireReview, g.Unhandled, g.MemberVer, g.GenkeyVer, g.MetadataVer))
	}
	var ks []modelGorm.GroupClientGenKey
	h.db.Order("group_id, ver").Find(&ks)
	for _, k := range ks {
		s.ClientGenKeys = append(s.ClientGenKeys, fmt.Sprintf("%s ver=%d by=%s key=%s", k.GroupID[:8], k.Ver, k.EncryptPubkey[:8], k.EncryptedKey))
	}
	var js []modelGorm.GroupJoinRequest
	h.db.Order("group_id, applicant_pubkey").Find(&js)
	for _, j := range js {
		s.JoinRequests = append(s.JoinRequests, fmt.Sprintf("%s %s %s", j.GroupID[:8], j.ApplicantPubkey[:8], j.Status))
	}
	var ms []modelGorm.GroupMember
	h.db.Where("left_at IS NULL").Order("group_id, member_pubkey").Find(&ms)
	for _, m := range ms {
		s.ActiveMembers = append(s.ActiveMembers, fmt.Sprintf("%s %s", m.GroupID[:8], m.MemberPubkey[:8]))
	}
	return s
}

// noReviewResult is the result of the whole scenario
type noReviewResult struct {
	Steps []noReviewStep  `json:"steps"`
	DB    noReviewDBState `json:"db"`
}

// runNoReviewScenario runs the paths related to the no-review join switch one after another on the same database.
// setup is used to create "the no-review groups that existed before the switch was turned on" (behaviour before the change); cur is the service under test.
// In the tests with the switch off both have the same configuration.
func runNoReviewScenario(t *testing.T, h *noReviewHarness, setup, cur *GroupService) noReviewResult {
	t.Helper()
	var r noReviewResult
	add := func(name string, resp any, err error) { r.Steps = append(r.Steps, noReviewRecord(name, resp, err)) }

	fPriv, F := noReviewKey(1) // group owner
	_, A := noReviewKey(2)     // admin (does not carry a client key when leaving the group)
	_, B := noReviewKey(3)     // admin (carries a client key when leaving the group)
	_, J := noReviewKey(4)     // person who joins by QR code

	// 1. Create a new no-review group
	resp1, err := cur.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-free-new", false, "CK-create", F, A, B))
	add("create_no_review", resp1, err)

	// 2. Create a new review-required group
	resp2, err := cur.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-review", true, "", F, A, B))
	add("create_review", resp2, err)
	reviewID := resp2.GroupID

	// 2b. Apply to join the review-required group by scanning a QR code, and the group owner approves (carrying a client key at the generation change)
	_, J2 := noReviewKey(5)
	if reviewID != "" {
		createdAt := time.Now().Unix() - 60
		sp, sg := signJoin(t, fPriv, reviewID, createdAt, "1.9.0")
		resp, err := cur.JoinMember(noReviewCtx(J2), reviewID, req.PostMemberJoinParams{SharedPubkey: sp, CreatedAt: createdAt, Version: "1.9.0", Sig: sg})
		add("join_review_group", resp, err)

		g := h.group(reviewID)
		list := []req.MemberGenkeyItem{{Pubkey: F, EncryptedKey: "gk2-F"}, {Pubkey: A, EncryptedKey: "gk2-A"}, {Pubkey: B, EncryptedKey: "gk2-B"}, {Pubkey: J2, EncryptedKey: "gk2-J2", Action: constants.MemberActionAdd}}
		resp2b, err := cur.HandleJoinRequests(noReviewCtx(F), reviewID, req.HandleJoinRequestsParams{
			VersionNumber: req.HandleJoinRequestsVersionNumber{MemberVer: g.MemberVer, GenkeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
			GenPubkey:     "genpub-approve-review", MemberGenkeyList: list,
			Metadata: &req.HandleJoinRequestsMetadata{
				EncryptedMetadata: [][]string{{constants.MetadataFieldName, "n-approve-review"}}, MetadataEncryptPubkey: "mp-approve-review",
				EncryptedGenkeyWithClientKey: "CK-approve-review",
			},
			EventList: []string{},
		})
		add("approve_review_group", resp2b, err)
	}

	// 3. A no-review group that existed before the switch was turned on (created with the behaviour before the change)
	respA, err := setup.CreateGroup(noReviewCtx(F), noReviewCreateParams("seed-free-old", false, "CK-old", F, A, B))
	if err != nil {
		t.Fatalf("setup failed to create the no-review group: %v", err)
	}
	freeID := respA.GroupID
	h.makeAdmin(freeID, A, B)

	// 4. Review-required group -> disable review (carrying a client key)
	if reviewID != "" {
		g := h.group(reviewID)
		f := false
		ck := "CK-disable-review"
		resp, err := cur.UpdateMetadata(noReviewCtx(F), reviewID, req.PostUpdateMetadataParams{
			VersionNumber:         req.UpdateMetadataVersionNumber{MemberVer: g.MemberVer, GenKeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
			MetadataEncryptPubkey: strPtr("mp-review"), EventList: []string{},
			RequireReview: &f, EncryptedGenKeyWithClientKey: &ck,
		}, F)
		add("update_disable_review", resp, err)
	}

	// 5. A no-review group only renamed, but carrying a client key (old clients may send it like this)
	{
		g := h.group(freeID)
		name := "renamed"
		ck := "CK-rename"
		resp, err := cur.UpdateMetadata(noReviewCtx(F), freeID, req.PostUpdateMetadataParams{
			VersionNumber: req.UpdateMetadataVersionNumber{MemberVer: g.MemberVer, GenKeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
			Name:          &name, MetadataEncryptPubkey: strPtr("mp-free"), EventList: []string{},
			EncryptedGenKeyWithClientKey: &ck,
		}, F)
		add("update_name_with_client_key", resp, err)
	}

	// 6. Join a no-review group by scanning a QR code (a request of an old client)
	createdAt := time.Now().Unix() - 60
	sharedPubkey, sig := signJoin(t, fPriv, freeID, createdAt, "1.9.0")
	respJoin, err := cur.JoinMember(noReviewCtx(J), freeID, req.PostMemberJoinParams{SharedPubkey: sharedPubkey, CreatedAt: createdAt, Version: "1.9.0", Sig: sig})
	add("join_no_review_group", respJoin, err)

	// 7. The old client then reports the genkey
	{
		g := h.group(freeID)
		resp, err := cur.JoinMemberGenkey(noReviewCtx(J), freeID, req.PostMemberJoinGenkeyParams{
			VersionNumber: req.MemberOperationVersionNumber{MemberVer: g.MemberVer, GenkeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
			GenPubkey:     "genpub-join", MemberGenkey: req.MemberGenkey{Pubkey: J, EncryptedKey: "gk-J"}, EventList: []string{},
		})
		add("join_genkey", resp, err)
	}

	// 8. The group owner approves the join request (carrying a client key at the generation change)
	{
		g := h.group(freeID)
		list := []req.MemberGenkeyItem{{Pubkey: F, EncryptedKey: "gk2-F"}, {Pubkey: A, EncryptedKey: "gk2-A"}, {Pubkey: B, EncryptedKey: "gk2-B"}, {Pubkey: J, EncryptedKey: "gk2-J", Action: constants.MemberActionAdd}}
		resp, err := cur.HandleJoinRequests(noReviewCtx(F), freeID, req.HandleJoinRequestsParams{
			VersionNumber: req.HandleJoinRequestsVersionNumber{MemberVer: g.MemberVer, GenkeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
			GenPubkey:     "genpub-approve", MemberGenkeyList: list,
			Metadata: &req.HandleJoinRequestsMetadata{
				EncryptedMetadata: [][]string{{constants.MetadataFieldName, "n-approve"}}, MetadataEncryptPubkey: "mp-approve",
				EncryptedGenkeyWithClientKey: "CK-approve",
			},
			EventList: []string{},
		})
		add("approve_join_request", resp, err)
	}

	// 9. An admin leaves a no-review group without a client key (a request of RN)
	quit := func(name, who, ck string, members ...string) {
		g := h.group(freeID)
		list := make([]req.MemberGenkey, 0, len(members))
		for _, m := range members {
			list = append(list, req.MemberGenkey{Pubkey: m, EncryptedKey: "gk3-" + m[:8]})
		}
		resp, err := cur.QuitMember(noReviewCtx(who), freeID, req.PostMemberQuitParams{
			VersionNumber: req.MemberQuitVersionNumber{MemberVer: g.MemberVer, GenkeyVer: g.GenkeyVer, MetadataVer: g.MetadataVer},
			EventList:     []string{}, GenPubkey: "genpub-" + name, MemberGenkeyList: list,
			Metadata: &req.MemberQuitMetadata{
				EncryptedMetadata: [][]string{{constants.MetadataFieldName, "n-" + name}}, MetadataEncryptPubkey: "mp-" + name,
				EncryptedGenkeyWithClientKey: ck,
			},
		})
		add(name, resp, err)
	}
	quit("quit_admin_without_client_key", A, "", F, B)
	// 10. An admin leaves a no-review group with a client key (a request of the old native client)
	quit("quit_admin_with_client_key", B, "CK-quit", F)

	r.DB = h.state()
	return r
}

func strPtr(s string) *string { return &s }

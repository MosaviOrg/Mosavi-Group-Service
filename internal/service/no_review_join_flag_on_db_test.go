package service

import (
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// TestNoReviewFlagOnScenario: with the switch on: client genkeys are neither accepted nor saved, and no-review joins turn into review requests.
// The no-review groups are created by a service with the "behaviour before the change", simulating groups that existed before the switch was turned on.
func TestNoReviewFlagOnScenario(t *testing.T) {
	h := newNoReviewHarness(t, "noReview_on")
	setup := h.service(h.cfg)
	onCfg := h.cfg
	onCfg.Basic.NoReviewJoinDisabled = true
	r := runNoReviewScenario(t, h, setup, h.service(onCfg))

	step := func(name string) noReviewStep {
		t.Helper()
		for _, s := range r.Steps {
			if s.Name == name {
				return s
			}
		}
		t.Fatalf("missing step %s", name)
		return noReviewStep{}
	}
	ok := func(name string) noReviewStep {
		t.Helper()
		s := step(name)
		if s.ErrCode != 0 || s.ErrMsg != "" {
			t.Fatalf("%s expected success, got %d %s", name, s.ErrCode, s.ErrMsg)
		}
		return s
	}
	fail := func(name string, code int, msg string) {
		t.Helper()
		s := step(name)
		if s.ErrCode != code || (msg != "" && s.ErrMsg != msg) {
			t.Fatalf("%s expected %d %q, got %d %q", name, code, msg, s.ErrCode, s.ErrMsg)
		}
	}

	// Group creation / disabling review: requireReview=false is rejected
	fail("create_no_review", xerror.NoReviewGroupDisabled.Code, "")
	ok("create_review")
	fail("update_disable_review", xerror.NoReviewGroupDisabled.Code, "")

	// Requests and approvals of review-required groups are not affected; the client key carried at approval is not saved
	if s := ok("join_review_group"); string(s.Resp) != `{"state":"applied"}` {
		t.Fatalf("join_review_group resp = %s", s.Resp)
	}
	ok("approve_review_group")

	// The client key carried when renaming is not echoed
	if s := ok("update_name_with_client_key"); strings.Contains(string(s.Resp), "encryptedGenkeyWithClientKey") {
		t.Fatalf("encryptedGenkeyWithClientKey should not be echoed when the switch is on: %s", s.Resp)
	}

	// An old client scans the code of a no-review group: returns applied (old clients show "request sent") and does not return a genkey
	if s := ok("join_no_review_group"); string(s.Resp) != `{"state":"applied"}` {
		t.Fatalf("join_no_review_group resp = %s, want {\"state\":\"applied\"}", s.Resp)
	}
	// If an old client still reports a genkey: rejected.
	// applied issues no join ticket, and the join ticket is checked before the group state, so this is 6610 and not
	// 6400 "group requires review"; with the join ticket turned off it is still 6400 (see TestNoReviewFlagOnScenarioTicketOff).
	fail("join_genkey", xerror.JoinRequestExpired.Code, xerror.JoinRequestExpired.Msg)
	// Admin approval (no-review groups can be approved too)
	ok("approve_join_request")
	// Admin leaving the group: works without a client key; if one is carried it is not saved
	ok("quit_admin_without_client_key")
	ok("quit_admin_with_client_key")

	keys := strings.Join(r.DB.ClientGenKeys, "\n")
	if len(r.DB.ClientGenKeys) != 1 || !strings.HasSuffix(keys, "key=CK-old") {
		t.Fatalf("no client genkey should be added / updated after the switch is on, only the pre-existing CK-old should remain, got:\n%s", keys)
	}
	if len(r.DB.Groups) != 2 {
		t.Fatalf("no-review groups should not be created: %v", r.DB.Groups)
	}
	// The request is approved -> the joiner becomes a member
	members := strings.Join(r.DB.ActiveMembers, "\n")
	_, J := noReviewKey(4)
	if !strings.Contains(members, J[:8]) {
		t.Fatalf("the joiner should be a member after approval:\n%s", members)
	}
}

// TestNoReviewFlagOnScenarioTicketOff: with the join ticket turned off (emergency fallback), member/join/genkey under the
// no-review switch is rejected as before the join ticket existed (6400 "group requires review").
func TestNoReviewFlagOnScenarioTicketOff(t *testing.T) {
	h := newNoReviewHarness(t, "noReview_on_ticket_off")
	setup := h.service(h.cfg)
	onCfg := h.cfg
	onCfg.Basic.NoReviewJoinDisabled = true
	onCfg.Basic.JoinGenkeyTicketDisabled = true
	r := runNoReviewScenario(t, h, setup, h.service(onCfg))
	for _, s := range r.Steps {
		if s.Name == "join_genkey" {
			if s.ErrCode != xerror.RequestParamsError.Code || s.ErrMsg != "group requires review" {
				t.Fatalf("join_genkey = %d %q, want 6400 \"group requires review\"", s.ErrCode, s.ErrMsg)
			}
			return
		}
	}
	t.Fatal("missing step join_genkey")
}

package service

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestNoReviewFlagOffScenario: with the switch off (default / Mosavi) all paths keep the current production behaviour.
// When GS_NO_REVIEW_SNAPSHOT=<file> is set the result is written as JSON, to be compared byte for byte with the result of the same test on the commit before the change.
func TestNoReviewFlagOffScenario(t *testing.T) {
	h := newNoReviewHarness(t, "noReview_off")
	svc := h.service(h.cfg) // no no-review-join configuration set = the current production configuration
	r := runNoReviewScenario(t, h, svc, svc)

	if path := os.Getenv("GS_NO_REVIEW_SNAPSHOT"); path != "" {
		b, _ := json.MarshalIndent(r, "", "  ")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	step := func(name string) noReviewStep {
		for _, s := range r.Steps {
			if s.Name == name {
				return s
			}
		}
		t.Fatalf("missing step %s", name)
		return noReviewStep{}
	}
	ok := func(name string) noReviewStep {
		s := step(name)
		if s.ErrCode != 0 || s.ErrMsg != "" {
			t.Fatalf("%s expected success, got %d %s", name, s.ErrCode, s.ErrMsg)
		}
		return s
	}
	ok("create_no_review")
	ok("create_review")
	ok("update_disable_review")
	if s := ok("update_name_with_client_key"); !strings.Contains(string(s.Resp), "CK-rename") {
		t.Fatalf("behaviour before the change: the response echoes encryptedGenkeyWithClientKey, got %s", s.Resp)
	}
	if s := ok("join_no_review_group"); !strings.Contains(string(s.Resp), `"state":"pending"`) || !strings.Contains(string(s.Resp), "CK-old") {
		t.Fatalf("behaviour before the change: joining without review returns pending + client genkey, got %s", s.Resp)
	}
	ok("join_genkey")
	if s := step("quit_admin_without_client_key"); s.ErrCode == 0 {
		t.Fatalf("behaviour before the change: an admin leaving a no-review group without a client key is rejected, but it succeeded")
	}

	keys := strings.Join(r.DB.ClientGenKeys, "\n")
	for _, want := range []string{"CK-create", "CK-disable-review"} {
		if !strings.Contains(keys, want) {
			t.Fatalf("behaviour before the change: %s should be saved to group_client_gen_keys, got:\n%s", want, keys)
		}
	}
}

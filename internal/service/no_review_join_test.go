package service

import (
	"errors"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// When the switch is off each judgement is identical, condition by condition, to that before the change; when on it follows the switch behaviour.
func TestNoReviewJoinHelpers(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		cfg := model.Env{Basic: model.Basic{NoReviewJoinDisabled: disabled}}
		gs := &GroupService{config: cfg}
		ots := &GroupOwnerTransferService{config: cfg}
		sgs := &GroupSyncGenkeyService{config: cfg}

		if gs.noReviewJoinDisabled() != disabled {
			t.Fatalf("disabled=%v: noReviewJoinDisabled mismatch", disabled)
		}
		for _, key := range []string{"", "ck"} {
			// Condition before the change: key != ""
			want := key != "" && !disabled
			if gs.acceptClientGenKey(key) != want || ots.acceptClientGenKey(key) != want || sgs.acceptClientGenKey(key) != want {
				t.Fatalf("disabled=%v key=%q: acceptClientGenKey want %v", disabled, key, want)
			}
		}
		for _, rr := range []bool{false, true} {
			// Condition before the change: group.RequireReview
			if got, want := gs.joinRequiresReview(&modelGorm.Group{RequireReview: rr}), rr || disabled; got != want {
				t.Fatalf("disabled=%v requireReview=%v: joinRequiresReview=%v want %v", disabled, rr, got, want)
			}
			// Before the change: this check did not exist (always nil)
			err := gs.checkNoReviewAllowed(rr)
			if !disabled || rr {
				if err != nil {
					t.Fatalf("disabled=%v requireReview=%v: checkNoReviewAllowed=%v want nil", disabled, rr, err)
				}
			} else if !errors.Is(err, xerror.NoReviewGroupDisabled) {
				t.Fatalf("disabled=%v requireReview=%v: checkNoReviewAllowed=%v want 6631", disabled, rr, err)
			}
		}
	}
}

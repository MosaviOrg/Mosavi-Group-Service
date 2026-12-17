package service

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// the group key of a no-review group is encrypted with the CLIENT_KEY built into the App and stored in GS (group_client_gen_keys),
// so someone with a valid QR code can obtain and decrypt the current generation group key without joining the group, and so can anyone able to read the database / logs.
// Basic.NoReviewJoinDisabled=true disables joining without review.
// When the switch is false (default, Mosavi does not configure it), the return values of the functions below make the conditions at every call site word-for-word equivalent to those before the change:
//   - noReviewJoinDisabled() == false
//   - acceptClientGenKey(k) == (k != "")
//   - joinRequiresReview(g) == g.RequireReview
//   - checkNoReviewAllowed(x) == nil

// noReviewJoinDisabled reports whether this deployment has disabled joining without review
func (s *GroupService) noReviewJoinDisabled() bool {
	return s.config.Basic.NoReviewJoinDisabled
}

// acceptClientGenKey reports whether to save encryptedGenkeyWithClientKey from the request.
// Switch off: save whenever non-empty (same as before the change); switch on: always ignored and not saved.
func (s *GroupService) acceptClientGenKey(encryptedGenkeyWithClientKey string) bool {
	return clientGenKeyAccepted(s.config.Basic, encryptedGenkeyWithClientKey)
}

func (s *GroupOwnerTransferService) acceptClientGenKey(encryptedGenkeyWithClientKey string) bool {
	return clientGenKeyAccepted(s.config.Basic, encryptedGenkeyWithClientKey)
}

func (s *GroupSyncGenkeyService) acceptClientGenKey(encryptedGenkeyWithClientKey string) bool {
	return clientGenKeyAccepted(s.config.Basic, encryptedGenkeyWithClientKey)
}

func clientGenKeyAccepted(basic model.Basic, encryptedGenkeyWithClientKey string) bool {
	return encryptedGenkeyWithClientKey != "" && !basic.NoReviewJoinDisabled
}

// joinRequiresReview reports whether member/join takes the review request branch.
// Switch off: follows the group setting; switch on: no-review groups also write a review request and return state="applied" (old clients show "request sent").
func (s *GroupService) joinRequiresReview(group *modelGorm.Group) bool {
	return group.RequireReview || s.noReviewJoinDisabled()
}

// checkNoReviewAllowed reports whether setting a group to no-review (requireReview=false) is allowed when creating a group / changing metadata.
// Switch off: always allowed (same as before the change); switch on: returns NoReviewGroupDisabled(6631).
func (s *GroupService) checkNoReviewAllowed(requireReview bool) error {
	if !requireReview && s.noReviewJoinDisabled() {
		return xerror.NoReviewGroupDisabled
	}
	return nil
}

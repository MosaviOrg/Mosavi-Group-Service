package controller

import (
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
)

// The sentinel values below simulate sensitive fields of requests / responses; any of them appearing in a summary counts as a leak.
const (
	sentinelMemberPubkey  = "aa76c0d4dbec0d94f350c9d736e9e9106e7403d19e83c70c14b58792f23b46ee"
	sentinelMember2Pubkey = "1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd"
	sentinelEncryptedKey  = "ENCRYPTED-GENKEY-FOR-MEMBER"
	sentinelClientKeyEnc  = "ENCRYPTED-GENKEY-WITH-CLIENT-KEY"
	sentinelSeed          = "TEST-SEED-SENTINEL-NOT-FOR-LOGS"
	sentinelSig           = "OWNER-SIG-SHOULD-NOT-BE-LOGGED"
	sentinelEncName       = "ENC-GROUP-NAME"
	sentinelEvent         = "NOSTR-EVENT-JSON"
)

var sentinels = []string{
	sentinelMemberPubkey, sentinelMember2Pubkey, sentinelEncryptedKey, sentinelClientKeyEnc,
	sentinelSeed, sentinelSig, sentinelEncName, sentinelEvent,
}

func assertNoSentinel(t *testing.T, summary string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(summary, s) {
			t.Fatalf("log summary contains sensitive content %q: %s", s, summary)
		}
	}
}

func assertContains(t *testing.T, summary string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(summary, w) {
			t.Fatalf("log summary is missing %q: %s", w, summary)
		}
	}
}

func TestSummarizeCreateGroupParams(t *testing.T) {
	p := req.PostCreateGroupParams{
		Seed:      sentinelSeed,
		GenPubkey: sentinelMemberPubkey,
		MemberGenkeyList: []req.EncryptedKey{
			{Pubkey: sentinelMemberPubkey, EncryptedKey: sentinelEncryptedKey},
			{Pubkey: sentinelMember2Pubkey, EncryptedKey: sentinelEncryptedKey},
		},
		Metadata: req.GroupMetadata{
			Name:                         sentinelEncName,
			RequireReview:                false,
			EncryptedGenkeyWithClientKey: sentinelClientKeyEnc,
		},
		EventList: []string{sentinelEvent},
	}
	s := summarizeCreateGroupParams(p)
	assertNoSentinel(t, s)
	assertContains(t, s, "MemberCount=2", "EventCount=1", "RequireReview=false", "HasClientKeyGenkey=true")
}

func TestSummarizeUpdateMetadataParams(t *testing.T) {
	name := sentinelEncName
	enc := sentinelClientKeyEnc
	rr := false
	p := req.PostUpdateMetadataParams{
		Name:                         &name,
		RequireReview:                &rr,
		EncryptedGenKeyWithClientKey: &enc,
		EventList:                    []string{sentinelEvent},
	}
	s := summarizeUpdateMetadataParams(p)
	assertNoSentinel(t, s)
	assertContains(t, s, "HasName=true", "HasPicture=false", "RequireReview=false", "HasClientKeyGenkey=true", "EventCount=1")

	// shows unset when requireReview is not passed
	s = summarizeUpdateMetadataParams(req.PostUpdateMetadataParams{})
	assertContains(t, s, "RequireReview=unset", "HasClientKeyGenkey=false")
}

func TestSummarizeResults(t *testing.T) {
	genkey := &res.GenkeyResponse{EncryptedKey: sentinelClientKeyEnc, EncryptPubkey: sentinelMemberPubkey}

	t.Run("CreateGroup", func(t *testing.T) {
		r := res.PostCreateGroupResponseData{
			GroupID:   "group-1",
			Owner:     sentinelMemberPubkey,
			AdminList: []string{sentinelMember2Pubkey},
			Genkey:    genkey,
		}
		s := summarizeCreateGroupResult(r)
		assertNoSentinel(t, s)
		assertContains(t, s, "GroupID=group-1", "AdminCount=1")
	})

	t.Run("JoinMember_no_review_does_not_print_group_key", func(t *testing.T) {
		r := res.PostMemberJoinResponseData{
			State: "pending",
			PostMemberJoinApiResponseDataPendingBlock: &res.PostMemberJoinApiResponseDataPendingBlock{
				GroupID: "group-1",
				Genkey:  genkey,
			},
		}
		s := summarizeJoinMemberResult(r)
		assertNoSentinel(t, s)
		assertContains(t, s, "State=pending", "HasGenkey=true")
	})

	t.Run("JoinMember_review_required", func(t *testing.T) {
		s := summarizeJoinMemberResult(res.PostMemberJoinResponseData{State: "applied"})
		assertContains(t, s, "State=applied", "HasGenkey=false")
	})

	t.Run("JoinMemberGenkey", func(t *testing.T) {
		r := res.PostMemberJoinGenkeyResponseData{
			GroupID:   "group-1",
			Seed:      sentinelSeed,
			Owner:     sentinelMemberPubkey,
			AdminList: []string{sentinelMember2Pubkey},
			Genkey:    genkey,
		}
		s := summarizeJoinMemberGenkeyResult(r)
		assertNoSentinel(t, s)
		assertContains(t, s, "GroupID=group-1")
	})

	t.Run("GetJoinRequests", func(t *testing.T) {
		r := res.GetJoinRequestsResponseData{Page: 1, PageSize: 20, List: make([]res.JoinRequestItem, 3)}
		s := summarizeGetJoinRequestsResult(r)
		assertContains(t, s, "Count=3", "Page=1")
	})

	t.Run("UpgradeGroups", func(t *testing.T) {
		r := res.PostGroupUpgradeResponseData{UpgradeResult: "ok", SuccessList: []string{"g1", "g2"}, FailedList: []string{"g3"}}
		s := summarizeUpgradeGroupsResult(r)
		assertContains(t, s, "SuccessCount=2", "FailedCount=1")
		if strings.Contains(s, "g1") || strings.Contains(s, "g3") {
			t.Fatalf("the group ID list must not be printed: %s", s)
		}
	})

	t.Run("Disband", func(t *testing.T) {
		s := summarizeDisbandGroupResult(res.PostDisbandGroupResponseData{GroupID: "group-1", Owner: sentinelMemberPubkey, Disbanded: true})
		assertNoSentinel(t, s)
		assertContains(t, s, "GroupID=group-1", "Disbanded=true")
	})

	t.Run("UpdateNickname", func(t *testing.T) {
		r := res.PostUpdateNicknameResponseData{GroupID: "group-1", MemberList: make([]res.MemberAliasItem, 2)}
		s := summarizeUpdateNicknameResult(r)
		assertContains(t, s, "MemberCount=2")
	})

	t.Run("OwnerTransfer", func(t *testing.T) {
		s := summarizeOwnerTransferRequestParams(req.PostOwnerTransferRequestParams{TargetPubkey: sentinelMemberPubkey, OwnerSig: sentinelSig})
		assertNoSentinel(t, s)
		assertContains(t, s, "Target=aa76...46ee")

		s = summarizeOwnerTransferRequestResult(res.PostOwnerTransferRequestResponseData{GroupID: "group-1", ApplyID: "apply-1", TargetPubkey: sentinelMemberPubkey, Status: "pending"})
		assertNoSentinel(t, s)
		assertContains(t, s, "ApplyID=apply-1", "Status=pending")

		s = summarizeOwnerTransferHandleParams(req.PostOwnerTransferHandleParams{
			Action:           "accept",
			GenPubkey:        sentinelMemberPubkey,
			MemberGenkeyList: []req.EncryptedKey{{Pubkey: sentinelMember2Pubkey, EncryptedKey: sentinelEncryptedKey}},
			EventList:        []string{sentinelEvent},
		})
		assertNoSentinel(t, s)
		assertContains(t, s, "Action=accept", "MemberGenkeyCount=1")
	})
}

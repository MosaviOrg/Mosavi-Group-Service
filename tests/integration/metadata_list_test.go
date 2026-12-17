package integration

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// ============================================================
// metadataList redundantly returns groups the user has left
// ============================================================

// Fixed test IDs (the prefix '6' makes the change_log shard table group_change_log_6)
const (
	mlTestGroupID  = "6aaa000000000000000000000000000000000000000000000000000000002633"
	mlOwnerPubkey  = "aa00000000000000000000000000000000000000000000000000000000002633"
	mlLeftPubkey   = "bb00000000000000000000000000000000000000000000000000000000002633"
	mlActivePubkey = "cc00000000000000000000000000000000000000000000000000000000002633"
)

// mlMetadataListResponse is the response of the metadataList endpoint
type mlMetadataListResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Index        *string                  `json:"index,omitempty"`
		MetadataList []mlMetadataResponseItem `json:"metadataList"`
	} `json:"data"`
}

type mlMetadataResponseItem struct {
	GroupID       string `json:"groupId"`
	VersionNumber struct {
		MemberVer   int64 `json:"memberVer"`
		GenkeyVer   int64 `json:"genkeyVer"`
		MetadataVer int64 `json:"metadataVer"`
	} `json:"versionNumber"`
}

func mlSetup(t *testing.T) {
	t.Helper()
	if otDB == nil {
		t.Skip("SKIP: DB not initialized (TestMain required)")
	}

	now := time.Now().UnixMilli()
	_, _ = otDB.Exec(`SET search_path = ` + otSchema)

	// Clean up leftover data first
	mlCleanup()

	// 1. Create the group: metadata_ver = 7
	if _, err := otDB.Exec(`
		INSERT INTO groups (group_id, seed, founder_pubkey, owner_pubkey,
			member_ver, genkey_ver, metadata_ver, unhandled,
			require_review, disbanded, min_app_version, admin_list, inserted_at, updated_at)
		VALUES ($1, 'seed', $2, $2, 1, 1, 7, false, false, false, '1.0', '[]', $3, $3)`,
		mlTestGroupID, mlOwnerPubkey, now); err != nil {
		t.Fatalf("failed to create the test group: %v", err)
	}

	// 2. Insert group_metadata_history (ver=5 and ver=7)
	for _, ver := range []int64{5, 7} {
		if _, err := otDB.Exec(`
			INSERT INTO group_metadata_history (group_id, ver, name_enc, picture_enc, notice_enc,
				require_review, disbanded, min_app_version, encrypt_pubkey_for_metadata, inserted_at)
			VALUES ($1, $2, 'enc_name', 'enc_pic', 'enc_notice', false, false, '1.0', 'enc_pubkey', $3)`,
			mlTestGroupID, ver, now); err != nil {
			t.Fatalf("failed to insert metadata_history ver=%d: %v", ver, err)
		}
	}

	// 3. Insert the group owner as a member (active)
	if _, err := otDB.Exec(`
		INSERT INTO group_members (group_id, member_pubkey, join_ver, joined_at, inserted_at, updated_at)
		VALUES ($1, $2, 1, $3, $3, $3)`,
		mlTestGroupID, mlOwnerPubkey, now); err != nil {
		t.Fatalf("failed to insert the group owner member: %v", err)
	}

	// 4. Insert the member who left: MetadataVer=5 in left_info
	leftInfo := map[string]any{
		"groupId":     mlTestGroupID,
		"metadataVer": 5,
		"genkeyVer":   1,
		"memberVer":   1,
	}
	leftInfoJSON, _ := json.Marshal(leftInfo)

	if _, err := otDB.Exec(`
		INSERT INTO group_members (group_id, member_pubkey, join_ver, joined_at, left_ver, left_at, left_info, inserted_at, updated_at)
		VALUES ($1, $2, 1, $3, 2, $3, $4, $3, $3)`,
		mlTestGroupID, mlLeftPubkey, now, string(leftInfoJSON)); err != nil {
		t.Fatalf("failed to insert the member who left: %v", err)
	}

	// 5. Insert an active member
	if _, err := otDB.Exec(`
		INSERT INTO group_members (group_id, member_pubkey, join_ver, joined_at, inserted_at, updated_at)
		VALUES ($1, $2, 1, $3, $3, $3)`,
		mlTestGroupID, mlActivePubkey, now); err != nil {
		t.Fatalf("failed to insert the active member: %v", err)
	}
}

func mlCleanup() {
	if otDB == nil {
		return
	}
	_, _ = otDB.Exec(`SET search_path = ` + otSchema)
	_, _ = otDB.Exec(`DELETE FROM group_metadata_history WHERE group_id = $1`, mlTestGroupID)
	_, _ = otDB.Exec(`DELETE FROM group_members WHERE group_id = $1`, mlTestGroupID)
	_, _ = otDB.Exec(`DELETE FROM groups WHERE group_id = $1`, mlTestGroupID)
}

func mlCallMetadataList(t *testing.T, pubkey string, requestID string, groupID string, metadataVer int64) *mlMetadataListResponse {
	t.Helper()

	body := map[string]any{
		"groupList": []map[string]any{
			{
				"groupId": groupID,
				"versionNumber": map[string]int64{
					"memberVer":   0,
					"genkeyVer":   0,
					"metadataVer": metadataVer,
				},
			},
		},
	}

	resp := otDoPost(t, "/v1/groups/metadata/list?requestId="+requestID, pubkey, body)

	var result mlMetadataListResponse
	result.Code = resp.Code
	result.Msg = resp.Msg
	if resp.Data != nil {
		if err := json.Unmarshal(resp.Data, &result.Data); err != nil {
			t.Fatalf("failed to parse the metadataList response: %v", err)
		}
	}
	return &result
}

// TestMetadataList_LeftGroupFilter is the version filter test for groups the user has left
func TestMetadataList_LeftGroupFilter(t *testing.T) {
	mlSetup(t)
	t.Cleanup(mlCleanup)

	t.Run("TC01_left_group_same_version_not_returned", func(t *testing.T) {
		requestID := fmt.Sprintf("ml-tc01-%d", time.Now().UnixNano())
		resp := mlCallMetadataList(t, mlLeftPubkey, requestID, mlTestGroupID, 5) // client ver=5, leftInfo ver=5

		if resp.Code != 0 {
			t.Fatalf("expected code=0, got code=%d, msg=%s", resp.Code, resp.Msg)
		}

		for _, item := range resp.Data.MetadataList {
			if item.GroupID == mlTestGroupID {
				t.Errorf("the group the user has left should not be returned (client metadataVer=%d == leftInfo.MetadataVer=%d), actually returned metadataVer=%d",
					5, 5, item.VersionNumber.MetadataVer)
			}
		}
		t.Logf("passed: left group + same version -> no redundant data returned")
	})

	t.Run("TC02_left_group_old_version_returned", func(t *testing.T) {
		requestID := fmt.Sprintf("ml-tc02-%d", time.Now().UnixNano())
		resp := mlCallMetadataList(t, mlLeftPubkey, requestID, mlTestGroupID, 3) // client ver=3, leftInfo ver=5

		if resp.Code != 0 {
			t.Fatalf("expected code=0, got code=%d, msg=%s", resp.Code, resp.Msg)
		}

		found := false
		for _, item := range resp.Data.MetadataList {
			if item.GroupID == mlTestGroupID {
				found = true
				if item.VersionNumber.MetadataVer != 5 {
					t.Errorf("expected metadataVer=5 (the leftInfo version) to be returned, got=%d", item.VersionNumber.MetadataVer)
				}
			}
		}
		if !found {
			t.Errorf("expected the group the user has left to be returned (client metadataVer=3 < leftInfo.MetadataVer=5)")
		}
	})

	t.Run("TC03_active_member_returns_latest_version", func(t *testing.T) {
		requestID := fmt.Sprintf("ml-tc03-%d", time.Now().UnixNano())
		resp := mlCallMetadataList(t, mlActivePubkey, requestID, mlTestGroupID, 5) // client ver=5, server ver=7

		if resp.Code != 0 {
			t.Fatalf("expected code=0, got code=%d, msg=%s", resp.Code, resp.Msg)
		}

		found := false
		for _, item := range resp.Data.MetadataList {
			if item.GroupID == mlTestGroupID {
				found = true
				if item.VersionNumber.MetadataVer != 7 {
					t.Errorf("expected metadataVer=7 (the latest version) to be returned, got=%d", item.VersionNumber.MetadataVer)
				}
			}
		}
		if !found {
			t.Errorf("expected the group of the active member to be returned (client metadataVer=5 < server metadataVer=7)")
		}
	})
}

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

const (
	// Test service address (the service must be started first: go run .)
	baseURL = "http://localhost:9004"

	// Test data (must match the actual data in the database)
	testGroupID     = "0e50b6670c79f6f085a4bbf8bb48b7b95cea45231f516bd0473e8083bc15e968"
	testActorPubkey = "3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"
	testUserAgent   = "Version/1.8.2 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2"
)

// APIResponse is the generic response structure
type APIResponse struct {
	Code int                    `json:"code"`
	Msg  string                 `json:"msg"`
	Data map[string]interface{} `json:"data"`
}

// UpdateMetadataRequest is the update metadata request
type UpdateMetadataRequest struct {
	VersionNumber         VersionNumber `json:"versionNumber"`
	Name                  string        `json:"name,omitempty"`
	Picture               string        `json:"picture,omitempty"`
	Notice                string        `json:"notice,omitempty"`
	MetadataEncryptPubkey string        `json:"metadataEncryptPubkey"`
	EventList             []string      `json:"eventList"`
}

type VersionNumber struct {
	MemberVer   int `json:"memberVer"`
	GenkeyVer   int `json:"genkeyVer"`
	MetadataVer int `json:"metadataVer"`
}

// TestUpdateMetadata_MissingPubkey tests the case of a missing pubkey
func TestUpdateMetadata_MissingPubkey(t *testing.T) {
	reqBody := UpdateMetadataRequest{
		VersionNumber: VersionNumber{
			MemberVer:   1,
			GenkeyVer:   1,
			MetadataVer: 1,
		},
		MetadataEncryptPubkey: "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		EventList:             []string{},
	}

	resp, err := doRequest(t, testGroupID, "", reqBody) // empty pubkey
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}

	if resp.Code != 6404 {
		t.Errorf("Expected code 6404 (missing pubkey), got %d", resp.Code)
	}
	t.Logf("✓ Missing pubkey returns code %d: %s", resp.Code, resp.Msg)
}

// TestUpdateMetadata_GroupNotFound tests the case where the group does not exist
func TestUpdateMetadata_GroupNotFound(t *testing.T) {
	reqBody := UpdateMetadataRequest{
		VersionNumber: VersionNumber{
			MemberVer:   1,
			GenkeyVer:   1,
			MetadataVer: 1,
		},
		MetadataEncryptPubkey: "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		EventList:             []string{},
	}

	resp, err := doRequest(t, "non-existent-group-id", testActorPubkey, reqBody)
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}

	if resp.Code != 6601 {
		t.Errorf("Expected code 6601 (group not found), got %d", resp.Code)
	}
	t.Logf("✓ Non-existent group returns code %d: %s", resp.Code, resp.Msg)
}

// TestUpdateMetadata_VersionMismatch tests the case of a version number mismatch
func TestUpdateMetadata_VersionMismatch(t *testing.T) {
	reqBody := UpdateMetadataRequest{
		VersionNumber: VersionNumber{
			MemberVer:   999, // deliberately use a wrong version number
			GenkeyVer:   999,
			MetadataVer: 999,
		},
		Name:                  "test-name",
		MetadataEncryptPubkey: "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		EventList:             []string{},
	}

	resp, err := doRequest(t, testGroupID, testActorPubkey, reqBody)
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}

	if resp.Code != 6407 {
		t.Errorf("Expected code 6407 (version mismatch), got %d", resp.Code)
	}
	t.Logf("✓ Version mismatch returns code %d: %s", resp.Code, resp.Msg)
}

// TestUpdateMetadata_Success tests the successful update case
// Note: the correct version numbers must be obtained from the database first
func TestUpdateMetadata_Success(t *testing.T) {
	t.Skip("Skipped: the correct version numbers must be queried from the database first")

	reqBody := UpdateMetadataRequest{
		VersionNumber: VersionNumber{
			MemberVer:   1, // must be replaced with the actual version number
			GenkeyVer:   1,
			MetadataVer: 1,
		},
		Name:                  "test-updated-name",
		MetadataEncryptPubkey: "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		EventList:             []string{},
	}

	resp, err := doRequest(t, testGroupID, testActorPubkey, reqBody)
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}

	if resp.Code != 0 {
		t.Errorf("Expected code 0 (success), got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ Update success, new version: %v", resp.Data["versionNumber"])
}

// TestUpdateMetadata_PermissionDenied verifies that a regular member cannot update
func TestUpdateMetadata_PermissionDenied(t *testing.T) {
	t.Skip("A non-admin member and their version number data must be prepared")

	reqBody := UpdateMetadataRequest{
		VersionNumber:         VersionNumber{MemberVer: 1, GenkeyVer: 1, MetadataVer: 1},
		Name:                  "no-permission",
		MetadataEncryptPubkey: "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		EventList:             []string{},
	}

	resp, err := doRequest(t, testGroupID, "non-admin-pubkey", reqBody)
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}

	if resp.Code != 6604 {
		t.Errorf("Expected code 6604 (permission denied), got %d", resp.Code)
	}
	t.Logf("✓ Non-owner/admin actor receives permission denied: code %d, msg: %s", resp.Code, resp.Msg)
}

// doRequest is the helper function that sends an HTTP request
func doRequest(t *testing.T, groupID, pubkey string, body UpdateMetadataRequest) (*APIResponse, error) {
	t.Helper()

	url := baseURL + "/v1/groups/" + groupID + "/metadata/update"

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", testUserAgent)
	if pubkey != "" {
		req.Header.Set("pubkey", pubkey)
	}

	client := &http.Client{}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = httpResp.Body.Close() }()

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, err
	}

	var apiResp APIResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return nil, err
	}

	return &apiResp, nil
}

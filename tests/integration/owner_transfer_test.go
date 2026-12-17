package integration

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	_ "github.com/jackc/pgx/v5/stdlib"

	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
)

// ============================================================
// DB connection configuration
// The environment variable OT_DB_DSN can override the default (which points to the local DB of env.toml)
// ============================================================
const otSchema = "mosavi_group"

func otGetDBDSN() string {
	if dsn := os.Getenv("OT_DB_DSN"); dsn != "" {
		return dsn
	}
	return "postgres://postgres:postgres@localhost/mosavi_group?sslmode=disable"
}

// ============================================================
// Variables for the test (initialized by TestMain)
// ============================================================
var (
	otOwnerPrivKey    *btcec.PrivateKey
	otOwnerPubKeyHex  string
	otTargetPubKeyHex string // fixed member pubkey taken from the DB (used as the transferee)
	otTestGroupID     string
	otDB              *sql.DB
	otServerPrivKey   string // server private key (read from env.toml, used for the encryption test)
)

func TestMain(m *testing.M) {
	// DB connection
	db, err := sql.Open("pgx", otGetDBDSN())
	if err != nil {
		fmt.Printf("SKIP: DB open failed: %v\n", err)
		os.Exit(0)
	}
	if _, dbErr := db.Exec("SET search_path = " + otSchema); dbErr != nil {
		fmt.Printf("SKIP: set search_path failed: %v\n", dbErr)
		os.Exit(0)
	}
	// Service connectivity check (with a timeout, and make sure resp.Body is closed)
	svcClient := &http.Client{Timeout: 5 * time.Second}
	svcResp, svcErr := svcClient.Get("http://localhost:9004/v1/groups/test/members")
	if svcErr != nil {
		fmt.Printf("SKIP: service not running: err=%v\n", svcErr)
		os.Exit(0)
	}
	_ = svcResp.Body.Close()
	if svcResp.StatusCode != 404 && svcResp.StatusCode != 400 {
		fmt.Printf("SKIP: service not running: unexpected status=%d\n", svcResp.StatusCode)
		os.Exit(0)
	}

	otDB = db

	// Read the server private key (used for the encryption test)
	otServerPrivKey = os.Getenv("OT_SERVER_PRIV_KEY")
	if otServerPrivKey == "" {
		otServerPrivKey = "a5b1d2df64283004310a8a29e50057bb2794603bfc5df418b2183752c365ae08" // default value of env.toml
	}

	// Generate the group owner key pair for the test
	privKey, _ := btcec.NewPrivateKey()
	otOwnerPrivKey = privKey
	otOwnerPubKeyHex = hex.EncodeToString(schnorr.SerializePubKey(privKey.PubKey()))

	// Take an existing owner pubkey from the DB as the transferee (TARGET)
	var existingOwner string
	scanErr := db.QueryRow(`SELECT owner_pubkey FROM groups ORDER BY inserted_at DESC LIMIT 1`).Scan(&existingOwner)
	if scanErr == sql.ErrNoRows || existingOwner == "" {
		fmt.Println("SKIP: no existing owner_pubkey found in groups table")
		os.Exit(0)
	}
	if scanErr != nil {
		fmt.Printf("SKIP: query existing owner_pubkey failed: %v\n", scanErr)
		os.Exit(0)
	}
	otTargetPubKeyHex = existingOwner

	// Insert the test group (group_id starts with '5', to make sure the corresponding group_change_log_5 shard table exists)
	otTestGroupID = "5" + hex.EncodeToString([]byte(otOwnerPubKeyHex[:16]))
	otSetupTestGroup(db)

	code := m.Run()

	// Clean up the test data
	otCleanupTestGroup(db)
	_ = db.Close()
	os.Exit(code)
}

func otSetupTestGroup(db *sql.DB) {
	// search_path must be set before each Exec, otherwise the table does not exist
	_, _ = db.Exec(`SET search_path = ` + otSchema)
	now := time.Now().UnixMilli()
	if _, err := db.Exec(`
		INSERT INTO groups (group_id, seed, founder_pubkey, owner_pubkey,
			member_ver, genkey_ver, metadata_ver, unhandled,
			require_review, disbanded, min_app_version, admin_list, inserted_at, updated_at)
		VALUES ($1,'seed','founder',$2, 1,1,1,false, false,false,'1.0','[]',$3,$3)
		ON CONFLICT (group_id) DO UPDATE SET owner_pubkey=$2`,
		otTestGroupID, otOwnerPubKeyHex, now); err != nil {
		fmt.Printf("WARN: setup groups insert failed: %v\n", err)
	}
	// The group owner as a member
	_, _ = db.Exec(`
		INSERT INTO group_members (group_id, member_pubkey, join_ver, joined_at, inserted_at, updated_at)
		VALUES ($1,$2,1,$3,$3,$3)
		ON CONFLICT DO NOTHING`,
		otTestGroupID, otOwnerPubKeyHex, now)
	// The transferee as a member
	if otTargetPubKeyHex != "" && otTargetPubKeyHex != otOwnerPubKeyHex {
		_, _ = db.Exec(`
			INSERT INTO group_members (group_id, member_pubkey, join_ver, joined_at, inserted_at, updated_at)
			VALUES ($1,$2,1,$3,$3,$3)
			ON CONFLICT DO NOTHING`,
			otTestGroupID, otTargetPubKeyHex, now)
	}
}

func otCleanupTestGroup(db *sql.DB) {
	_, _ = db.Exec(`SET search_path = ` + otSchema)
	_, _ = db.Exec(`DELETE FROM group_owner_transfers WHERE group_id = $1`, otTestGroupID)
	_, _ = db.Exec(`DELETE FROM group_members WHERE group_id = $1`, otTestGroupID)
	_, _ = db.Exec(`DELETE FROM groups WHERE group_id = $1`, otTestGroupID)
}

// ============================================================
// Signing helper function (same logic as the server's verifyOwnerTransferSignature)
// ============================================================

func otLengthPrefixed(s string) string {
	return strconv.Itoa(len(s)) + s
}

func buildOwnerTransferSig(t *testing.T, privKey *btcec.PrivateKey, groupID, targetPubKey string, createdAt int64) string {
	t.Helper()
	createdAtStr := strconv.FormatInt(createdAt, 10)
	msg := otLengthPrefixed("GROUP_OWNER_PUBKEY") + "|" +
		otLengthPrefixed(groupID) +
		otLengthPrefixed(targetPubKey) +
		otLengthPrefixed(createdAtStr)
	hash := sha256.Sum256([]byte(msg))
	sig, err := schnorr.Sign(privKey, hash[:])
	if err != nil {
		t.Fatalf("signing failed: %v", err)
	}
	return hex.EncodeToString(sig.Serialize())
}

// ============================================================
// HTTP helper functions
// ============================================================

type otAPIResponse struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func otDoPost(t *testing.T, path, pubkey string, body any) *otAPIResponse {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	req, err := http.NewRequest("POST", "http://localhost:9004"+path, bytes.NewBuffer(b))
	if err != nil {
		t.Fatalf("http.NewRequest failed: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Version/1.8.0 Build/300 OS/ios OSVersion/18.4 Device/iPhone15,2")
	if pubkey != "" {
		req.Header.Set("pubkey", pubkey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("io.ReadAll failed: %v", err)
	}
	var r otAPIResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("json.Unmarshal failed: %v\nraw: %s", err, raw)
	}
	return &r
}

// ============================================================
// DB helper functions
// ============================================================

func otExecDB(t *testing.T, query string, args ...any) {
	t.Helper()
	_, _ = otDB.Exec(`SET search_path = ` + otSchema)
	if _, err := otDB.Exec(query, args...); err != nil {
		t.Logf("DB exec warning: %v", err)
	}
}

func otGetGroup(t *testing.T) (ownerPubkey string, memberVer, genkeyVer, metadataVer int64) {
	t.Helper()
	_, _ = otDB.Exec(`SET search_path = ` + otSchema)
	row := otDB.QueryRow(`SELECT owner_pubkey, member_ver, genkey_ver, metadata_ver FROM groups WHERE group_id = $1`, otTestGroupID)
	if err := row.Scan(&ownerPubkey, &memberVer, &genkeyVer, &metadataVer); err != nil {
		t.Fatalf("otGetGroup Scan failed (group_id=%s): %v", otTestGroupID, err)
	}
	return
}

func otGetTransfer(t *testing.T, transferID string) (status, fromOwner, toOwner string, acceptedAt sql.NullInt64) {
	t.Helper()
	_, _ = otDB.Exec(`SET search_path = ` + otSchema)
	row := otDB.QueryRow(
		`SELECT status, from_owner_pubkey, to_owner_pubkey, accepted_at FROM group_owner_transfers WHERE transfer_id = $1`,
		transferID)
	if err := row.Scan(&status, &fromOwner, &toOwner, &acceptedAt); err != nil {
		t.Fatalf("otGetTransfer Scan failed (transfer_id=%s): %v", transferID, err)
	}
	return
}

// otCleanupPending cleans up pending transfer requests and resets the group owner
func otCleanupPending(t *testing.T) {
	t.Helper()
	otExecDB(t, `DELETE FROM group_owner_transfers WHERE group_id = $1 AND status = 'pending'`, otTestGroupID)
	otExecDB(t, `UPDATE groups SET owner_pubkey=$1, member_ver=1, genkey_ver=1, metadata_ver=1 WHERE group_id=$2`,
		otOwnerPubKeyHex, otTestGroupID)
}

// ============================================================
// Request body structs
// ============================================================

type otVer struct {
	MemberVer   int64 `json:"memberVer"`
	GenkeyVer   int64 `json:"genkeyVer"`
	MetadataVer int64 `json:"metadataVer"`
}

type otReqBody struct {
	VersionNumber otVer  `json:"versionNumber"`
	TargetPubkey  string `json:"targetPubkey"`
	OwnerSig      string `json:"ownerSig"`
	CreatedAt     int64  `json:"createdAt"`
}

type otHandleBody struct {
	Action           string       `json:"action"`
	VersionNumber    otVer        `json:"versionNumber"`
	GenPubkey        string       `json:"genPubkey,omitempty"`
	MemberGenkeyList []otGenkeyKV `json:"memberGenkeyList,omitempty"`
	Metadata         *otMeta      `json:"metadata,omitempty"`
	EventList        []string     `json:"eventList"`
}

type otGenkeyKV struct {
	Pubkey       string `json:"pubkey"`
	EncryptedKey string `json:"encryptedKey"`
}

type otMeta struct {
	EncryptedMetadata     [][]string `json:"encryptedMetadata"`
	MetadataEncryptPubkey string     `json:"metadataEncryptPubkey"`
}

type otRequestData struct {
	ApplyID   string `json:"applyId"`
	Status    string `json:"status"`
	ExpiredAt int64  `json:"expiredAt"`
}

type otAcceptData struct {
	Owner         string `json:"owner"`
	VersionNumber otVer  `json:"versionNumber"`
}

// randomGenPubkey generates a unique genPubkey (64-character hex)
func randomGenPubkey() string {
	h := sha256.Sum256([]byte(fmt.Sprintf("gen-%d-%d", time.Now().UnixNano(), time.Now().UnixMicro())))
	return hex.EncodeToString(h[:])
}

// dummyAcceptBody builds the body required by accept
// genPubkey is a random value each time, to avoid a uniqueness check failure
func dummyAcceptBody(ver otVer) otHandleBody {
	genPubkey := randomGenPubkey()
	return otHandleBody{
		Action:        "accept",
		VersionNumber: ver,
		GenPubkey:     genPubkey,
		MemberGenkeyList: []otGenkeyKV{
			{
				Pubkey:       otOwnerPubKeyHex,
				EncryptedKey: "0Lbj6cLxEWtfB+qX9Pu9mhmPLAr8Db1ubY5mw0BNMRT4OUuA+nH+wFpe1GBO9p2BjRO7/D96r1OYSvQXjRtIfV3vS/tDHEg9gv/UlPI+X9OtxupXSmLGjGuqpaHe2bSxSGntf3HDBIGEDkW8cGyoCoYgOkIQW2RhY2ewog6zyQnQy7I=",
			},
			{
				Pubkey:       otTargetPubKeyHex,
				EncryptedKey: "1jYqpG8r0FQ79gyRxuY3a3Mi2v5rPoulzxXRpYfU2qElYC+DZjCHLSMlCOW79yOSCNpAQrJImHrLdvPqGW2A5+SDxrabAdHJcphvHP8Lx3CYArUryKKMoGH8c4+7Y6qgWn/UFW2cqotoTlp+UevlO0qYIqYdBUPENrW6Jqk4qHHbYDM=",
			},
		},
		Metadata: &otMeta{
			EncryptedMetadata:     [][]string{{"name", "test"}, {"picture", ""}, {"notice", ""}},
			MetadataEncryptPubkey: genPubkey,
		},
		EventList: []string{},
	}
}

// otRequestTransfer initiates a transfer and returns the applyId and the version numbers at that time
func otRequestTransfer(t *testing.T) (applyID string, ver otVer) {
	t.Helper()
	otCleanupPending(t)

	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	ver = otVer{memberVer, genkeyVer, metadataVer}

	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otTargetPubKeyHex, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex, otReqBody{ver, otTargetPubKeyHex, sig, createdAt})
	if resp.Code != 0 {
		t.Fatalf("failed to initiate the transfer code=%d msg=%s", resp.Code, resp.Msg)
	}
	var data otRequestData
	_ = json.Unmarshal(resp.Data, &data)
	return data.ApplyID, ver
}

func otHandlePath(applyID string) string {
	return fmt.Sprintf("/v1/groups/%s/owner/change/%s", otTestGroupID, applyID)
}

// ============================================================
// Endpoint 1: POST /v1/groups/:group_id/owner/change (initiate a transfer)
// ============================================================

// TC-R01: initiate a transfer normally
func TestOwnerTransfer_R01_RequestSuccess(t *testing.T) {
	otCleanupPending(t)
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	ver := otVer{memberVer, genkeyVer, metadataVer}

	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otTargetPubKeyHex, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex, otReqBody{ver, otTargetPubKeyHex, sig, createdAt})

	if resp.Code != 0 {
		t.Fatalf("R01 expected code=0, got %d: %s", resp.Code, resp.Msg)
	}
	var data otRequestData
	_ = json.Unmarshal(resp.Data, &data)

	// HTTP assertions
	if data.ApplyID == "" {
		t.Error("R01: applyId should not be empty")
	}
	if data.Status != "pending" {
		t.Errorf("R01: status=%s, expected pending", data.Status)
	}
	nowMs := time.Now().UnixMilli()
	if data.ExpiredAt < nowMs || data.ExpiredAt > nowMs+int64(7*24*time.Hour/time.Millisecond)+5000 {
		t.Errorf("R01: expiredAt=%d is not within the expected range", data.ExpiredAt)
	}
	t.Logf("✓ R01 HTTP: applyId=%s status=%s", data.ApplyID, data.Status)

	// DB assertions
	status, fromOwner, toOwner, _ := otGetTransfer(t, data.ApplyID)
	if status != "pending" {
		t.Errorf("R01 DB: status=%s, expected pending", status)
	}
	if fromOwner != otOwnerPubKeyHex {
		t.Errorf("R01 DB: from_owner does not match")
	}
	if toOwner != otTargetPubKeyHex {
		t.Errorf("R01 DB: to_owner does not match")
	}
	t.Logf("✓ R01 DB: status=%s from=%s... to=%s...", status, fromOwner[:8], toOwner[:8])
}

// TC-R02: initiate again (a pending request already exists)
func TestOwnerTransfer_R02_AlreadyPending(t *testing.T) {
	_, _ = otRequestTransfer(t)

	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otTargetPubKeyHex, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex, otReqBody{otVer{memberVer, genkeyVer, metadataVer}, otTargetPubKeyHex, sig, createdAt})

	if resp.Code != 6628 {
		t.Errorf("R02: expected 6628, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ R02: repeated initiation blocked code=%d", resp.Code)
}

// TC-R03: initiated by a non-owner
func TestOwnerTransfer_R03_NotOwner(t *testing.T) {
	otCleanupPending(t)
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otOwnerPubKeyHex, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otTargetPubKeyHex, // TARGET requests as themselves (not the group owner)
		otReqBody{otVer{memberVer, genkeyVer, metadataVer}, otOwnerPubKeyHex, sig, createdAt})

	if resp.Code != 6604 {
		t.Errorf("R03: expected 6604, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ R03: non-owner blocked code=%d", resp.Code)
}

// TC-R04: the transferee is not a group member
func TestOwnerTransfer_R04_TargetNotMember(t *testing.T) {
	otCleanupPending(t)
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	nonMember := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, nonMember, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex,
		otReqBody{otVer{memberVer, genkeyVer, metadataVer}, nonMember, sig, createdAt})

	if resp.Code != 6400 {
		t.Errorf("R04: expected 6400, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ R04: non-member transferee blocked code=%d", resp.Code)
}

// TC-R05: invalid ownerSig
func TestOwnerTransfer_R05_InvalidOwnerSig(t *testing.T) {
	otCleanupPending(t)
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex,
		otReqBody{
			VersionNumber: otVer{memberVer, genkeyVer, metadataVer},
			TargetPubkey:  otTargetPubKeyHex,
			OwnerSig:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			CreatedAt:     time.Now().UnixMilli(),
		})

	if resp.Code != 6400 {
		t.Errorf("R05: expected 6400, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ R05: invalid signature blocked code=%d", resp.Code)
}

// TC-R06: version mismatch
func TestOwnerTransfer_R06_VersionMismatch(t *testing.T) {
	otCleanupPending(t)
	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otTargetPubKeyHex, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex,
		otReqBody{otVer{999999, 999999, 999999}, otTargetPubKeyHex, sig, createdAt})

	if resp.Code != 6621 {
		t.Errorf("R06: expected 6621, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ R06: version mismatch blocked code=%d", resp.Code)
}

// TC-R07: header Pubkey is empty
func TestOwnerTransfer_R07_NoPubkey(t *testing.T) {
	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		"", otReqBody{otVer{1, 1, 1}, otTargetPubKeyHex, "dummy", time.Now().UnixMilli()})
	if resp.Code == 0 {
		t.Error("R07: an empty pubkey should return a non-zero code")
	}
	t.Logf("✓ R07: empty pubkey blocked code=%d", resp.Code)
}

// ============================================================
// Endpoint 2: POST /v1/groups/:group_id/owner/change/:apply_id (handle the transfer)
// ============================================================

// TC-H01: Accept normal flow + DB assertions (genkeyVer/metadataVer +1, memberVer unchanged)
func TestOwnerTransfer_H01_AcceptSuccess(t *testing.T) {
	applyID, ver := otRequestTransfer(t)

	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, dummyAcceptBody(ver))
	if resp.Code != 0 {
		t.Fatalf("H01: expected code=0, got %d: %s", resp.Code, resp.Msg)
	}

	var data otAcceptData
	_ = json.Unmarshal(resp.Data, &data)

	// HTTP assertions
	if data.Owner != otTargetPubKeyHex {
		t.Errorf("H01: owner=%s, expected TARGET", data.Owner)
	}
	if data.VersionNumber.MemberVer != ver.MemberVer {
		t.Errorf("H01: memberVer=%d, expected %d (unchanged)", data.VersionNumber.MemberVer, ver.MemberVer)
	}
	if data.VersionNumber.GenkeyVer != ver.GenkeyVer+1 {
		t.Errorf("H01: genkeyVer=%d, expected %d", data.VersionNumber.GenkeyVer, ver.GenkeyVer+1)
	}
	if data.VersionNumber.MetadataVer != ver.MetadataVer+1 {
		t.Errorf("H01: metadataVer=%d, expected %d", data.VersionNumber.MetadataVer, ver.MetadataVer+1)
	}
	ownerPrefix := data.Owner
	if len(ownerPrefix) > 8 {
		ownerPrefix = ownerPrefix[:8]
	}
	t.Logf("✓ H01 HTTP: owner=%s... ver=[%d,%d,%d]",
		ownerPrefix, data.VersionNumber.MemberVer, data.VersionNumber.GenkeyVer, data.VersionNumber.MetadataVer)

	// existence + type assertions of the adminList / owner fields
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(resp.Data, &rawMap); err != nil {
		t.Fatalf("H01: resp.Data Unmarshal failed: %v", err)
	}
	// adminList: must exist and be a JSON array (not null)
	adminListRaw, exists := rawMap["adminList"]
	if !exists {
		t.Error("H01: the adminList field is missing from the response (an empty array should also be returned)")
	} else if string(adminListRaw) == "null" {
		t.Error("H01: adminList is null, expected an empty array []")
	} else {
		var adminList []string
		if err := json.Unmarshal(adminListRaw, &adminList); err != nil {
			t.Errorf("H01: adminList is not a valid string array: %v", err)
		}
	}
	// owner: must exist
	if _, exists := rawMap["owner"]; !exists {
		t.Error("H01: the owner field is missing from the response")
	}
	t.Logf("✓ H01: adminList and owner fields verified")

	// DB assertions: groups table
	ownerPubkey, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	if ownerPubkey != otTargetPubKeyHex {
		t.Errorf("H01 DB groups: owner=%s..., expected TARGET", ownerPubkey[:8])
	}
	if memberVer != ver.MemberVer {
		t.Errorf("H01 DB groups: memberVer=%d, expected %d (unchanged)", memberVer, ver.MemberVer)
	}
	if genkeyVer != ver.GenkeyVer+1 {
		t.Errorf("H01 DB groups: genkeyVer=%d, expected %d", genkeyVer, ver.GenkeyVer+1)
	}
	if metadataVer != ver.MetadataVer+1 {
		t.Errorf("H01 DB groups: metadataVer=%d, expected %d", metadataVer, ver.MetadataVer+1)
	}
	t.Logf("✓ H01 DB groups: owner=%s... ver=[%d,%d,%d]", ownerPubkey[:8], memberVer, genkeyVer, metadataVer)

	// DB assertions: group_owner_transfers table
	status, _, _, acceptedAt := otGetTransfer(t, applyID)
	if status != "accepted" {
		t.Errorf("H01 DB transfers: status=%s, expected accepted", status)
	}
	if !acceptedAt.Valid {
		t.Error("H01 DB transfers: accepted_at should not be NULL")
	}
	t.Logf("✓ H01 DB transfers: status=%s", status)
}

// TC-H02: Accept - performed by a non-transferee (permission error)
func TestOwnerTransfer_H02_AcceptByWrongUser(t *testing.T) {
	applyID, ver := otRequestTransfer(t)
	defer otCleanupPending(t)

	// The group owner tries to accept (it should be the transferee's action)
	resp := otDoPost(t, otHandlePath(applyID), otOwnerPubKeyHex, dummyAcceptBody(ver))
	if resp.Code != 6604 {
		t.Errorf("H02: expected 6604, got %d: %s", resp.Code, resp.Msg)
	}

	// DB assertion: the status is unchanged
	status, _, _, _ := otGetTransfer(t, applyID)
	if status != "pending" {
		t.Errorf("H02 DB: status=%s, expected pending", status)
	}
	t.Logf("✓ H02: wrong user blocked code=%d, DB status=%s", resp.Code, status)
}

// TC-H03: Reject normal flow + DB assertions
func TestOwnerTransfer_H03_RejectSuccess(t *testing.T) {
	applyID, ver := otRequestTransfer(t)

	body := otHandleBody{Action: "reject", VersionNumber: ver, EventList: []string{}}
	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, body)

	if resp.Code != 0 {
		t.Fatalf("H03: expected code=0, got %d: %s", resp.Code, resp.Msg)
	}
	// data should be {}
	dataStr := string(resp.Data)
	if dataStr != "{}" && dataStr != "null" && dataStr != "" {
		t.Errorf("H03: reject data should be '{}', got '%s'", dataStr)
	}
	t.Logf("✓ H03 HTTP: data=%s", dataStr)

	// DB assertions
	status, _, _, _ := otGetTransfer(t, applyID)
	if status != "rejected" {
		t.Errorf("H03 DB: status=%s, expected rejected", status)
	}
	// The version numbers are unchanged
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	if memberVer != ver.MemberVer || genkeyVer != ver.GenkeyVer || metadataVer != ver.MetadataVer {
		t.Errorf("H03 DB groups: version numbers should not change [%d,%d,%d] -> [%d,%d,%d]",
			ver.MemberVer, ver.GenkeyVer, ver.MetadataVer, memberVer, genkeyVer, metadataVer)
	}
	t.Logf("✓ H03 DB: status=%s version numbers unchanged", status)
}

// TC-H04: Reject - performed by a non-transferee (permission error)
func TestOwnerTransfer_H04_RejectByWrongUser(t *testing.T) {
	applyID, ver := otRequestTransfer(t)
	defer otCleanupPending(t)

	body := otHandleBody{Action: "reject", VersionNumber: ver, EventList: []string{}}
	resp := otDoPost(t, otHandlePath(applyID), otOwnerPubKeyHex, body)

	if resp.Code != 6604 {
		t.Errorf("H04: expected 6604, got %d: %s", resp.Code, resp.Msg)
	}
	status, _, _, _ := otGetTransfer(t, applyID)
	if status != "pending" {
		t.Errorf("H04 DB: status=%s, expected pending", status)
	}
	t.Logf("✓ H04: reject by the wrong user blocked code=%d, DB=%s", resp.Code, status)
}

// TC-H05: Cancel normal flow + DB assertions
func TestOwnerTransfer_H05_CancelSuccess(t *testing.T) {
	applyID, ver := otRequestTransfer(t)

	body := otHandleBody{Action: "cancel", VersionNumber: ver, EventList: []string{}}
	resp := otDoPost(t, otHandlePath(applyID), otOwnerPubKeyHex, body)

	if resp.Code != 0 {
		t.Fatalf("H05: expected code=0, got %d: %s", resp.Code, resp.Msg)
	}
	dataStr := string(resp.Data)
	if dataStr != "{}" && dataStr != "null" && dataStr != "" {
		t.Errorf("H05: cancel data should be '{}', got '%s'", dataStr)
	}
	t.Logf("✓ H05 HTTP: data=%s", dataStr)

	// DB assertions
	status, _, _, _ := otGetTransfer(t, applyID)
	if status != "canceled" {
		t.Errorf("H05 DB: status=%s, expected canceled", status)
	}
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	if memberVer != ver.MemberVer || genkeyVer != ver.GenkeyVer || metadataVer != ver.MetadataVer {
		t.Errorf("H05 DB groups: version numbers should not change")
	}
	t.Logf("✓ H05 DB: status=%s version numbers unchanged", status)
}

// TC-H06: Cancel - performed by someone other than the original group owner (permission error)
func TestOwnerTransfer_H06_CancelByWrongUser(t *testing.T) {
	applyID, ver := otRequestTransfer(t)
	defer otCleanupPending(t)

	body := otHandleBody{Action: "cancel", VersionNumber: ver, EventList: []string{}}
	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, body)

	if resp.Code != 6604 {
		t.Errorf("H06: expected 6604, got %d: %s", resp.Code, resp.Msg)
	}
	status, _, _, _ := otGetTransfer(t, applyID)
	if status != "pending" {
		t.Errorf("H06 DB: status=%s, expected pending", status)
	}
	t.Logf("✓ H06: cancel by the wrong user blocked code=%d, DB=%s", resp.Code, status)
}

// TC-H07: operation on a non-pending status (already processed)
func TestOwnerTransfer_H07_AlreadyProcessed(t *testing.T) {
	applyID, ver := otRequestTransfer(t)

	// Cancel first, to change the status
	cancelBody := otHandleBody{Action: "cancel", VersionNumber: ver, EventList: []string{}}
	r := otDoPost(t, otHandlePath(applyID), otOwnerPubKeyHex, cancelBody)
	if r.Code != 0 {
		t.Fatalf("H07 precondition cancel failed: %d %s", r.Code, r.Msg)
	}

	// Operate again -> the transfer is no longer valid (6629)
	resp := otDoPost(t, otHandlePath(applyID), otOwnerPubKeyHex, cancelBody)
	if resp.Code != 6629 {
		t.Errorf("H07: expected 6629 (transfer no longer valid), got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ H07: no-longer-valid transfer blocked code=%d", resp.Code)
}

// TC-H08: apply_id does not exist
func TestOwnerTransfer_H08_ApplyIDNotFound(t *testing.T) {
	resp := otDoPost(t,
		fmt.Sprintf("/v1/groups/%s/owner/change/00000000-0000-0000-0000-000000000000", otTestGroupID),
		otTargetPubKeyHex,
		otHandleBody{Action: "reject", VersionNumber: otVer{1, 1, 1}, EventList: []string{}})
	if resp.Code != 6622 {
		t.Errorf("H08: expected 6622, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ H08: non-existent applyId returned code=%d", resp.Code)
}

// TC-H09: invalid action enum value
func TestOwnerTransfer_H09_InvalidAction(t *testing.T) {
	resp := otDoPost(t,
		fmt.Sprintf("/v1/groups/%s/owner/change/00000000-0000-0000-0000-000000000000", otTestGroupID),
		otTargetPubKeyHex,
		otHandleBody{Action: "unknown", VersionNumber: otVer{1, 1, 1}, EventList: []string{}})
	if resp.Code == 0 {
		t.Error("H09: an invalid action should return a non-zero code")
	}
	t.Logf("✓ H09: invalid action blocked code=%d", resp.Code)
}

// ============================================================
// DB helper: group_roles query
// ============================================================

type otGroupRole struct {
	MemberPubkey string
	RoleID       int
}

func otGetGroupRoles(t *testing.T, groupID string) []otGroupRole {
	t.Helper()
	if _, err := otDB.Exec(`SET search_path = ` + otSchema); err != nil {
		t.Fatalf("otGetGroupRoles SET search_path failed: %v", err)
	}
	rows, err := otDB.Query(
		`SELECT member_pubkey, role_id FROM group_roles WHERE group_id = $1`, groupID)
	if err != nil {
		t.Fatalf("otGetGroupRoles query failed: %v", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			t.Logf("otGetGroupRoles rows.Close warning: %v", closeErr)
		}
	}()
	var result []otGroupRole
	for rows.Next() {
		var r otGroupRole
		if err := rows.Scan(&r.MemberPubkey, &r.RoleID); err != nil {
			t.Fatalf("otGetGroupRoles Scan failed: %v", err)
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("otGetGroupRoles iteration error: %v", err)
	}
	return result
}

// ============================================================
// regression test
// ============================================================

// otCleanupAcceptData cleans up all related data after the accept test, to avoid unique index conflicts after the version numbers are reset
func otCleanupAcceptData(t *testing.T) {
	t.Helper()
	shardChar := string(otTestGroupID[0])
	otExecDB(t, `DELETE FROM group_owner_transfers WHERE group_id = $1`, otTestGroupID)
	otExecDB(t, `DELETE FROM group_roles WHERE group_id = $1`, otTestGroupID)
	otExecDB(t, `DELETE FROM group_metadata_history WHERE group_id = $1`, otTestGroupID)
	otExecDB(t, `DELETE FROM group_gen_keys WHERE group_id = $1`, otTestGroupID)
	otExecDB(t, `DELETE FROM group_owner_history WHERE group_id = $1`, otTestGroupID)
	otExecDB(t, `DELETE FROM group_change_log_`+shardChar+` WHERE group_id = $1`, otTestGroupID)
	otExecDB(t, `UPDATE groups SET owner_pubkey=$1, member_ver=1, genkey_ver=1, metadata_ver=1 WHERE group_id=$2`,
		otOwnerPubKeyHex, otTestGroupID)
}

// TC-H10: group_roles is updated correctly after Accept (the old group owner role is deleted and the new group owner's owner role is created)
func TestOwnerTransfer_H10_AcceptUpdatesGroupRoles(t *testing.T) {
	otCleanupAcceptData(t) // precondition cleanup: accept tests such as H01 may leave dirty data
	defer otCleanupAcceptData(t)

	// Precondition: insert the owner role of the old group owner A
	otExecDB(t, `DELETE FROM group_roles WHERE group_id = $1`, otTestGroupID)
	otExecDB(t,
		`INSERT INTO group_roles (group_id, member_pubkey, role_id, inserted_at, updated_at) VALUES ($1, $2, 2, extract(epoch from now())*1000, extract(epoch from now())*1000)`,
		otTestGroupID, otOwnerPubKeyHex)

	applyID, ver := otRequestTransfer(t)

	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, dummyAcceptBody(ver))
	if resp.Code != 0 {
		t.Fatalf("H10: accept failed code=%d msg=%s", resp.Code, resp.Msg)
	}

	// DB assertions: group_roles
	roles := otGetGroupRoles(t, otTestGroupID)
	roleMap := make(map[string]int)
	for _, r := range roles {
		roleMap[r.MemberPubkey] = r.RoleID
	}

	// The role record of the old group owner A should have been deleted
	if _, exists := roleMap[otOwnerPubKeyHex]; exists {
		t.Errorf("H10: the group_roles record of the old group owner A should have been deleted, got role_id=%d", roleMap[otOwnerPubKeyHex])
	} else {
		t.Logf("✓ H10: the group_roles record of the old group owner A was deleted")
	}

	// The owner role of the new group owner B should have been created (role_id=2)
	if roleID, exists := roleMap[otTargetPubKeyHex]; !exists {
		t.Error("H10: the group_roles record of the new group owner B should exist")
	} else if roleID != 2 {
		t.Errorf("H10: role_id=%d of the new group owner B, expected 2 (owner)", roleID)
	} else {
		t.Logf("✓ H10: the owner role of the new group owner B was created role_id=%d", roleID)
	}
}

// TC-H11: after Accept, adding the old group owner as an admin does not report duplicate key (core reproduction)
func TestOwnerTransfer_H11_AddOldOwnerAsAdminAfterTransfer(t *testing.T) {
	otCleanupAcceptData(t)
	defer otCleanupAcceptData(t)

	// Precondition: insert the owner role of the old group owner A (simulating the state before the transfer)
	otExecDB(t, `DELETE FROM group_roles WHERE group_id = $1`, otTestGroupID)
	otExecDB(t,
		`INSERT INTO group_roles (group_id, member_pubkey, role_id, inserted_at, updated_at) VALUES ($1, $2, 2, extract(epoch from now())*1000, extract(epoch from now())*1000)`,
		otTestGroupID, otOwnerPubKeyHex)

	// Run the transfer accept (B becomes the new group owner)
	applyID, ver := otRequestTransfer(t)
	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, dummyAcceptBody(ver))
	if resp.Code != 0 {
		t.Fatalf("H11: accept failed code=%d msg=%s", resp.Code, resp.Msg)
	}

	// Get the latest version numbers after accept
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)

	// B calls AddAdmin to add the old group owner A as an admin (this is the reproduction scenario)
	addAdminBody := map[string]any{
		"versionNumber": map[string]int64{
			"memberVer":   memberVer,
			"genkeyVer":   genkeyVer,
			"metadataVer": metadataVer,
		},
		"adminList": []string{otOwnerPubKeyHex},
		"eventList": []string{},
	}
	adminResp := otDoPost(t,
		fmt.Sprintf("/v1/groups/%s/admin/add", otTestGroupID),
		otTargetPubKeyHex, // operated by the new group owner B
		addAdminBody)

	if adminResp.Code != 0 {
		t.Errorf("H11: failed to add the old group owner as an admin code=%d msg=%s (duplicate key reproduction)", adminResp.Code, adminResp.Msg)
	} else {
		t.Logf("✓ H11: the old group owner A was added as an admin successfully, no duplicate key error")
	}
}

// ============================================================
// change_log verification after Accept
// ============================================================

type otChangeLog struct {
	ChangeType          string
	Ver                 int64
	MemberEncryptPubkey sql.NullString
	ActorPubkey         string
}

// otGetChangeLogs queries the change_log records of the given group_id and ver
func otGetChangeLogs(t *testing.T, groupID string, ver int64) []otChangeLog {
	t.Helper()
	if _, err := otDB.Exec(`SET search_path = ` + otSchema); err != nil {
		t.Fatalf("otGetChangeLogs SET search_path failed: %v", err)
	}
	shardChar := string(groupID[0])
	tableName := "group_change_log_" + shardChar
	rows, err := otDB.Query(
		`SELECT change_type, ver, member_encrypt_pubkey, actor_pubkey FROM `+tableName+` WHERE group_id = $1 AND ver = $2 ORDER BY id`, groupID, ver)
	if err != nil {
		t.Fatalf("otGetChangeLogs query failed: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var result []otChangeLog
	for rows.Next() {
		var cl otChangeLog
		if err := rows.Scan(&cl.ChangeType, &cl.Ver, &cl.MemberEncryptPubkey, &cl.ActorPubkey); err != nil {
			t.Fatalf("otGetChangeLogs Scan failed: %v", err)
		}
		result = append(result, cl)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("otGetChangeLogs iteration error: %v", err)
	}
	return result
}

// ============================================================
// AdminList verification of the response after an admin accepts a group transfer (full API call chain)
// ============================================================

// otAcceptFullData is the complete accept response data (including adminList)
type otAcceptFullData struct {
	Owner         string   `json:"owner"`
	VersionNumber otVer    `json:"versionNumber"`
	GroupID       string   `json:"groupId"`
	AdminList     []string `json:"adminList"`
}

// otCreateGroupData is the create response data
type otCreateGroupData struct {
	GroupID       string   `json:"groupId"`
	Owner         string   `json:"owner"`
	VersionNumber otVer    `json:"versionNumber"`
	AdminList     []string `json:"adminList"`
}

// otAdminOpData is the addAdmin response data
type otAdminOpData struct {
	GroupID       string   `json:"groupId"`
	VersionNumber otVer    `json:"versionNumber"`
	AdminList     []string `json:"adminList"`
}

// otGetAdminListByGroupID queries the admin_list of the given group from the DB
func otGetAdminListByGroupID(t *testing.T, groupID string) []string {
	t.Helper()
	if _, err := otDB.Exec(`SET search_path = ` + otSchema); err != nil {
		t.Fatalf("otGetAdminListByGroupID SET search_path failed: %v", err)
	}
	var raw []byte
	if err := otDB.QueryRow(`SELECT admin_list FROM groups WHERE group_id = $1`, groupID).Scan(&raw); err != nil {
		t.Fatalf("otGetAdminListByGroupID query failed: %v", err)
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("otGetAdminListByGroupID Unmarshal failed: %v", err)
	}
	return list
}

// otCleanupGroupByID cleans up all related data of the given group
func otCleanupGroupByID(t *testing.T, groupID string) {
	t.Helper()
	if groupID == "" {
		return
	}
	shardChar := string(groupID[0])
	otExecDB(t, `DELETE FROM group_owner_transfers WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_roles WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_metadata_history WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_gen_keys WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_client_gen_keys WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_owner_history WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_change_log_`+shardChar+` WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_members WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM group_notices WHERE group_id = $1`, groupID)
	otExecDB(t, `DELETE FROM groups WHERE group_id = $1`, groupID)
}

func contains(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

// TC-H13: AdminList verification of the response / DB after admin B accepts a group transfer
// Full API call chain: create -> addAdmin -> requestTransfer -> acceptTransfer
func TestOwnerTransfer_H13_AdminAcceptTransfer_FullAPIChain(t *testing.T) {
	createGenPubkey := randomGenPubkey()
	const dummyEncKeyA = "slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA="
	const dummyEncKeyB = "1jYqpG8r0FQ79gyRxuY3a3Mi2v5rPoulzxXRpYfU2qElYC+DZjCHLSMlCOW79yOSCNpAQrJImHrLdvPqGW2A5+SDxrabAdHJcphvHP8Lx3CYArUryKKMoGH8c4+7Y6qgWn/UFW2cqotoTlp+UevlO0qYIqYdBUPENrW6Jqk4qHHbYDM="

	// A = otOwnerPubKeyHex (has the corresponding private key otOwnerPrivKey, used to sign the transfer)
	// B = otTargetPubKeyHex (an existing pubkey taken from the DB)
	pubkeyA := otOwnerPubKeyHex
	pubkeyB := otTargetPubKeyHex

	var createdGroupID string
	defer func() {
		otCleanupGroupByID(t, createdGroupID)
	}()

	// ============================================================
	// Step 1: A calls the create endpoint to create the group (A is the group owner, B is a member)
	// ============================================================
	seed := fmt.Sprintf("h13_test_%d_%s", time.Now().UnixNano(), pubkeyA[:8])
	createBody := map[string]any{
		"seed":      seed,
		"genPubkey": createGenPubkey,
		"memberGenkeyList": []map[string]string{
			{"pubkey": pubkeyA, "encryptedKey": dummyEncKeyA},
			{"pubkey": pubkeyB, "encryptedKey": dummyEncKeyB},
		},
		"metadata": map[string]any{
			"name":                         "H13 Test Group",
			"picture":                      "",
			"notice":                       "",
			"requireReview":                false,
			"metadataEncryptPubkey":        createGenPubkey,
			"encryptedGenkeyWithClientKey": dummyEncKeyA,
		},
		"eventList": []string{},
	}

	createResp := otDoPost(t, "/v1/groups/create", pubkeyA, createBody)
	if createResp.Code != 0 {
		t.Fatalf("H13 Step1: create failed code=%d msg=%s data=%s", createResp.Code, createResp.Msg, string(createResp.Data))
	}
	var createData otCreateGroupData
	if err := json.Unmarshal(createResp.Data, &createData); err != nil {
		t.Fatalf("H13 Step1: failed to parse the create response: %v, raw=%s", err, string(createResp.Data))
	}
	createdGroupID = createData.GroupID

	t.Logf("H13 Step1: group created")
	t.Logf("  groupId=%s", createdGroupID)
	t.Logf("  owner=%s", createData.Owner)
	t.Logf("  versionNumber=%+v", createData.VersionNumber)
	t.Logf("  adminList=%v", createData.AdminList)

	if createData.Owner != pubkeyA {
		t.Fatalf("H13 Step1: owner should be A")
	}

	// ============================================================
	// Step 2: A calls the addAdmin endpoint to make B an admin
	// ============================================================
	addAdminBody := map[string]any{
		"versionNumber": map[string]int64{
			"memberVer":   createData.VersionNumber.MemberVer,
			"genkeyVer":   createData.VersionNumber.GenkeyVer,
			"metadataVer": createData.VersionNumber.MetadataVer,
		},
		"adminList": []string{pubkeyB},
		"eventList": []string{},
	}
	adminResp := otDoPost(t,
		fmt.Sprintf("/v1/groups/%s/admin/add", createdGroupID),
		pubkeyA, addAdminBody)
	if adminResp.Code != 0 {
		t.Fatalf("H13 Step2: addAdmin failed code=%d msg=%s", adminResp.Code, adminResp.Msg)
	}
	var adminData otAdminOpData
	if err := json.Unmarshal(adminResp.Data, &adminData); err != nil {
		t.Fatalf("H13 Step2: failed to parse the addAdmin response: %v, raw=%s", err, string(adminResp.Data))
	}

	t.Logf("H13 Step2: B was added as an admin")
	t.Logf("  adminList=%v", adminData.AdminList)
	t.Logf("  versionNumber=%+v", adminData.VersionNumber)

	if !contains(adminData.AdminList, pubkeyB) {
		t.Fatalf("H13 Step2: the adminList of the addAdmin response should contain B")
	}

	// ============================================================
	// Step 3: A calls the requestTransfer endpoint to initiate the group transfer to B
	// ============================================================
	transferVer := adminData.VersionNumber
	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, createdGroupID, pubkeyB, createdAt)

	reqBody := otReqBody{
		VersionNumber: transferVer,
		TargetPubkey:  pubkeyB,
		OwnerSig:      sig,
		CreatedAt:     createdAt,
	}
	transferResp := otDoPost(t,
		fmt.Sprintf("/v1/groups/%s/owner/change", createdGroupID),
		pubkeyA, reqBody)
	if transferResp.Code != 0 {
		t.Fatalf("H13 Step3: requestTransfer failed code=%d msg=%s", transferResp.Code, transferResp.Msg)
	}
	var transferData otRequestData
	if err := json.Unmarshal(transferResp.Data, &transferData); err != nil {
		t.Fatalf("H13 Step3: failed to parse the requestTransfer response: %v, raw=%s", err, string(transferResp.Data))
	}

	t.Logf("H13 Step3: transfer initiated")
	t.Logf("  applyId=%s", transferData.ApplyID)
	t.Logf("  status=%s", transferData.Status)

	// ============================================================
	// Step 4: B calls the acceptTransfer endpoint to accept the group transfer
	// ============================================================
	acceptGenPubkey := randomGenPubkey()
	acceptBody := otHandleBody{
		Action:        "accept",
		VersionNumber: transferVer,
		GenPubkey:     acceptGenPubkey,
		MemberGenkeyList: []otGenkeyKV{
			{Pubkey: pubkeyA, EncryptedKey: dummyEncKeyA},
			{Pubkey: pubkeyB, EncryptedKey: dummyEncKeyB},
		},
		Metadata: &otMeta{
			EncryptedMetadata:     [][]string{{"name", "H13 Test Group"}, {"picture", ""}, {"notice", ""}},
			MetadataEncryptPubkey: acceptGenPubkey,
		},
		EventList: []string{},
	}
	acceptResp := otDoPost(t,
		fmt.Sprintf("/v1/groups/%s/owner/change/%s", createdGroupID, transferData.ApplyID),
		pubkeyB, acceptBody)
	if acceptResp.Code != 0 {
		t.Fatalf("H13 Step4: acceptTransfer failed code=%d msg=%s", acceptResp.Code, acceptResp.Msg)
	}

	var acceptData otAcceptFullData
	if err := json.Unmarshal(acceptResp.Data, &acceptData); err != nil {
		t.Fatalf("H13 Step4: failed to parse the acceptTransfer response: %v, raw=%s", err, string(acceptResp.Data))
	}

	t.Logf("H13 Step4: accept succeeded")
	t.Logf("  response owner=%s", acceptData.Owner)
	t.Logf("  response adminList=%v", acceptData.AdminList)
	t.Logf("  response versionNumber=%+v", acceptData.VersionNumber)

	// ============================================================
	// Assertions
	// ============================================================

	// 1. The response owner should be B
	if acceptData.Owner != pubkeyB {
		t.Errorf("H13 assertion 1: response owner=%s, expected B (%s...)", acceptData.Owner, pubkeyB[:8])
	} else {
		t.Logf("  ✓ assertion 1: owner is correct")
	}

	// 2. The response adminList should not contain the new group owner B
	if contains(acceptData.AdminList, pubkeyB) {
		t.Errorf("H13 assertion 2: the response adminList still contains the new group owner B (%s...), it should have been removed", pubkeyB[:8])
	} else {
		t.Logf("  ✓ assertion 2: the response adminList does not contain B")
	}

	// 3. The DB admin_list should not contain B
	dbAdminList := otGetAdminListByGroupID(t, createdGroupID)
	t.Logf("  DB admin_list=%v", dbAdminList)
	if contains(dbAdminList, pubkeyB) {
		t.Errorf("H13 assertion 3: the DB admin_list still contains the new group owner B (%s...), it should have been removed", pubkeyB[:8])
	} else {
		t.Logf("  ✓ assertion 3: the DB admin_list does not contain B")
	}

	// 4. DB group_roles: B should be an owner (role_id=2) and must not have admin (role_id=1)
	roles := otGetGroupRoles(t, createdGroupID)
	t.Logf("  DB group_roles=%+v", roles)
	bHasOwner := false
	for _, r := range roles {
		if r.MemberPubkey == pubkeyB && r.RoleID == 1 {
			t.Errorf("H13 assertion 4: B still has the admin role (role_id=1) in DB group_roles")
		}
		if r.MemberPubkey == pubkeyB && r.RoleID == 2 {
			bHasOwner = true
		}
	}
	if !bHasOwner {
		t.Errorf("H13 assertion 4: B lacks the owner role (role_id=2) in DB group_roles")
	} else {
		t.Logf("  ✓ assertion 4: the owner role of B is correct")
	}

	// 5. Version number assertions: genkeyVer +1, metadataVer +1, memberVer unchanged
	if acceptData.VersionNumber.MemberVer != transferVer.MemberVer {
		t.Errorf("H13 assertion 5: memberVer=%d, expected %d (unchanged)",
			acceptData.VersionNumber.MemberVer, transferVer.MemberVer)
	}
	if acceptData.VersionNumber.GenkeyVer != transferVer.GenkeyVer+1 {
		t.Errorf("H13 assertion 5: genkeyVer=%d, expected %d",
			acceptData.VersionNumber.GenkeyVer, transferVer.GenkeyVer+1)
	}
	if acceptData.VersionNumber.MetadataVer != transferVer.MetadataVer+1 {
		t.Errorf("H13 assertion 5: metadataVer=%d, expected %d",
			acceptData.VersionNumber.MetadataVer, transferVer.MetadataVer+1)
	}
	if acceptData.VersionNumber.MemberVer == transferVer.MemberVer &&
		acceptData.VersionNumber.GenkeyVer == transferVer.GenkeyVer+1 &&
		acceptData.VersionNumber.MetadataVer == transferVer.MetadataVer+1 {
		t.Logf("  ✓ assertion 5: version number changes are correct [member:%d, genkey:%d->%d, metadata:%d->%d]",
			transferVer.MemberVer,
			transferVer.GenkeyVer, acceptData.VersionNumber.GenkeyVer,
			transferVer.MetadataVer, acceptData.VersionNumber.MetadataVer)
	}
}

// TC-H12: after Accept, change_log should contain two records, genkey and metadata (core verification)
// memberVer does not increase: a group owner transfer adds or removes no members, and role changes are synced through metadata
func TestOwnerTransfer_H12_AcceptChangeLogComplete(t *testing.T) {
	defer otCleanupAcceptData(t)

	// Precondition cleanup
	otCleanupAcceptData(t)

	// Run the transfer accept
	applyID, ver := otRequestTransfer(t)
	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, dummyAcceptBody(ver))
	if resp.Code != 0 {
		t.Fatalf("H12: accept failed code=%d msg=%s", resp.Code, resp.Msg)
	}

	// genkeyVer +1 after accept (memberVer unchanged)
	expectedVer := ver.GenkeyVer + 1

	// DB assertion: change_log should contain 2 records (genkey + metadata)
	changeLogs := otGetChangeLogs(t, otTestGroupID, expectedVer)
	t.Logf("H12: change_log record count=%d (ver=%d)", len(changeLogs), expectedVer)
	for _, cl := range changeLogs {
		t.Logf("  change_type=%s ver=%d", cl.ChangeType, cl.Ver)
	}

	// Verify that genkey and metadata exist and member does not
	typeSet := make(map[string]bool)
	for _, cl := range changeLogs {
		typeSet[cl.ChangeType] = true
	}

	if len(changeLogs) != 2 {
		t.Errorf("H12: the change_log record count should be 2, got %d", len(changeLogs))
	}
	if typeSet["member"] {
		t.Error("H12: change_log should not contain a change_type=member record (memberVer does not increase)")
	}
	if !typeSet["genkey"] {
		t.Error("H12: change_log is missing the change_type=genkey record")
	}
	if !typeSet["metadata"] {
		t.Error("H12: change_log is missing the change_type=metadata record")
	}

	if len(changeLogs) == 2 && !typeSet["member"] && typeSet["genkey"] && typeSet["metadata"] {
		t.Logf("✓ H12: after accept, change_log contains only the genkey/metadata records (memberVer did not increase)")
	}

	// member_encrypt_pubkey should be the operator's pubkey (the transferee), not genPubkey
	for _, cl := range changeLogs {
		if !cl.MemberEncryptPubkey.Valid {
			t.Errorf("H12: member_encrypt_pubkey of change_type=%s is NULL", cl.ChangeType)
			continue
		}
		if cl.MemberEncryptPubkey.String != otTargetPubKeyHex {
			t.Errorf("H12: change_type=%s: member_encrypt_pubkey=%s, expected the operator pubkey (%s...)",
				cl.ChangeType, cl.MemberEncryptPubkey.String, otTargetPubKeyHex[:8])
		}
	}
	t.Logf("✓ H12: member_encrypt_pubkey verification finished")
}

// ============================================================
// Encrypted transport helper functions
// ============================================================

// otDoPostEncrypted is the encrypted version of the POST request
// Send the body encrypted with HybridEncryptAES; the response is also received in encrypted form and decrypted
func otDoPostEncrypted(t *testing.T, path, pubkey string, body any) *otAPIResponse {
	t.Helper()

	// Serialize the request body
	plainJSON, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	// Encrypt the request body
	wire, err := commonEncrypt.HybridEncryptAES(plainJSON, pubkey, otServerPrivKey)
	if err != nil {
		t.Fatalf("HybridEncryptAES failed: %v", err)
	}

	req, err := http.NewRequest("POST", "http://localhost:9004"+path, bytes.NewBufferString(wire.Body.CT))
	if err != nil {
		t.Fatalf("http.NewRequest failed: %v", err)
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("User-Agent", "Version/1.8.2 Build/944 OS/ios OSVersion/26.3.1 Device/iPhone13,2 Resolution/1170*2532 Env/187 Language/zh-Hans AppName/MosaviTest BuildConfig/testFlight TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00")
	req.Header.Set("x-content-ek", wire.Header.EK)
	if pubkey != "" {
		req.Header.Set("pubkey", pubkey)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTP request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("io.ReadAll failed: %v", err)
	}

	// Check whether the response is encrypted
	respEK := resp.Header.Get("x-content-ek")
	if respEK == "" {
		t.Fatalf("the response to the encrypted request is missing the x-content-ek header, response body: %s", string(raw))
	}

	// Decrypt the response
	plainResp, err := commonEncrypt.HybridDecryptAES(respEK, string(raw), pubkey, otServerPrivKey)
	if err != nil {
		t.Fatalf("response decryption failed: %v\nraw: %s", err, string(raw))
	}

	var r otAPIResponse
	if err := json.Unmarshal(plainResp, &r); err != nil {
		t.Fatalf("json.Unmarshal failed: %v\nplaintext: %s", err, string(plainResp))
	}
	return &r
}

// ============================================================
// Encrypted transport tests
// ============================================================

// TC-E01: an encrypted request initiates a group owner transfer -> the encrypted response returns normally
func TestOwnerTransfer_E01_EncryptedRequestSuccess(t *testing.T) {
	otCleanupPending(t)
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	ver := otVer{memberVer, genkeyVer, metadataVer}

	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otTargetPubKeyHex, createdAt)

	// Send encrypted
	resp := otDoPostEncrypted(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex, otReqBody{ver, otTargetPubKeyHex, sig, createdAt})

	// Verify the business result
	if resp.Code != 0 {
		t.Fatalf("E01 expected code=0, got %d: %s", resp.Code, resp.Msg)
	}
	var data otRequestData
	_ = json.Unmarshal(resp.Data, &data)

	if data.ApplyID == "" {
		t.Error("E01: applyId should not be empty")
	}
	if data.Status != "pending" {
		t.Errorf("E01: status=%s, expected pending", data.Status)
	}
	t.Logf("✓ E01: encrypted request succeeded applyId=%s status=%s", data.ApplyID, data.Status)

	// DB assertions (same as R01, confirming that encryption / decryption does not affect the business logic)
	status, fromOwner, toOwner, _ := otGetTransfer(t, data.ApplyID)
	if status != "pending" {
		t.Errorf("E01 DB: status=%s, expected pending", status)
	}
	if fromOwner != otOwnerPubKeyHex {
		t.Errorf("E01 DB: from_owner does not match")
	}
	if toOwner != otTargetPubKeyHex {
		t.Errorf("E01 DB: to_owner does not match")
	}
	t.Logf("✓ E01 DB: status=%s from=%s... to=%s...", status, fromOwner[:8], toOwner[:8])
}

// ============================================================
// proactive handling of expired transfers
// ============================================================

// TC-EXP01: accept on an expired transfer request -> returns 6629 + DB status becomes expired
func TestOwnerTransfer_EXP01_ExpiredTransferProcessed(t *testing.T) {
	otCleanupPending(t)

	// Initiate the transfer normally
	applyID, ver := otRequestTransfer(t)

	// Manually set expires_at to a past time (simulating expiry)
	pastMs := time.Now().Add(-1 * time.Hour).UnixMilli()
	otExecDB(t, `UPDATE group_owner_transfers SET expires_at = $1 WHERE transfer_id = $2`, pastMs, applyID)

	// The transferee tries to accept
	resp := otDoPost(t, otHandlePath(applyID), otTargetPubKeyHex, dummyAcceptBody(ver))

	// Should return 6629 (the transfer is no longer valid)
	if resp.Code != 6629 {
		t.Fatalf("EXP01: expected code=6629, got %d: %s", resp.Code, resp.Msg)
	}
	t.Logf("✓ EXP01 HTTP: code=%d (the transfer has expired, 6629 returned correctly)", resp.Code)

	// DB assertion: status should be updated to expired proactively (not still pending)
	status, _, _, _ := otGetTransfer(t, applyID)
	if status != "expired" {
		t.Errorf("EXP01 DB: status=%s, expected expired (should be handled proactively)", status)
	}
	t.Logf("✓ EXP01 DB: status=%s", status)
}

// TC-EXP02: initiating a transfer again while an expired transfer exists -> the old record expires proactively + the new transfer is created successfully
func TestOwnerTransfer_EXP02_RequestAfterExpiredTransfer(t *testing.T) {
	otCleanupPending(t)

	// Initiate the transfer normally
	oldApplyID, _ := otRequestTransfer(t)

	// Manually set expires_at to a past time (simulating expiry)
	pastMs := time.Now().Add(-1 * time.Hour).UnixMilli()
	otExecDB(t, `UPDATE group_owner_transfers SET expires_at = $1 WHERE transfer_id = $2`, pastMs, oldApplyID)

	// The group owner initiates the transfer again (returned 6628 before the change, should succeed after it)
	_, memberVer, genkeyVer, metadataVer := otGetGroup(t)
	ver := otVer{memberVer, genkeyVer, metadataVer}
	createdAt := time.Now().UnixMilli()
	sig := buildOwnerTransferSig(t, otOwnerPrivKey, otTestGroupID, otTargetPubKeyHex, createdAt)

	resp := otDoPost(t, fmt.Sprintf("/v1/groups/%s/owner/change", otTestGroupID),
		otOwnerPubKeyHex, otReqBody{ver, otTargetPubKeyHex, sig, createdAt})

	// Should return success (new transfer created)
	if resp.Code != 0 {
		t.Fatalf("EXP02: expected code=0, got %d: %s (the expired transfer should be cleaned up proactively, allowing a new one)", resp.Code, resp.Msg)
	}
	var data otRequestData
	_ = json.Unmarshal(resp.Data, &data)
	t.Logf("✓ EXP02 HTTP: new transfer created successfully applyId=%s status=%s", data.ApplyID, data.Status)

	// DB assertion: the old record should be updated to expired proactively
	oldStatus, _, _, _ := otGetTransfer(t, oldApplyID)
	if oldStatus != "expired" {
		t.Errorf("EXP02 DB: old record status=%s, expected expired", oldStatus)
	}
	t.Logf("✓ EXP02 DB: old record status=%s", oldStatus)

	// DB assertion: the new record should be pending
	newStatus, _, _, _ := otGetTransfer(t, data.ApplyID)
	if newStatus != "pending" {
		t.Errorf("EXP02 DB: new record status=%s, expected pending", newStatus)
	}
	t.Logf("✓ EXP02 DB: new record status=%s", newStatus)
}

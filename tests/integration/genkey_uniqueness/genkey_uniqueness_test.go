package genkey_uniqueness

import (
	"database/sql"
	"fmt"
	"net"
	"regexp"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/spf13/viper"
)

// ============================================================
// gen_pubkey uniqueness validation test
//
// Verifies the uniqueness query logic of gen_pubkey in the change_log table:
// - different groups in the same sharded table using the same gen_pubkey -> a duplicate should be detected
// - the same group with a different genkeyVer using the same gen_pubkey -> a duplicate should be detected
// - the same group with the same genkeyVer (idempotent retry) -> no duplicate should be detected
// - a different gen_pubkey -> no duplicate should be detected
//
// Needs only a DB connection, not a running service.
// The DB configuration is read from env.toml.
// ============================================================

const (
	gpTestTable    = "group_change_log_5"
	gpTestGroupID  = "5fff_test_genkey_uniqueness"
	gpOtherGroupID = "5aaa_test_genkey_uniqueness_other"
)

func gpGetDB(t *testing.T) *sql.DB {
	t.Helper()

	v := viper.New()
	v.SetConfigName("env")
	v.SetConfigType("toml")
	v.AddConfigPath("../../..") // project root directory
	if err := v.ReadInConfig(); err != nil {
		t.Skipf("SKIP: failed to read env.toml: %v", err)
	}

	host := v.GetString("dbConfig.Host")
	port := v.GetString("dbConfig.Port")
	user := v.GetString("dbConfig.User")
	password := v.GetString("dbConfig.Password")
	database := v.GetString("dbConfig.Database")
	sslMode := v.GetString("dbConfig.SSLMode")
	schema := v.GetString("dbConfig.Schema")

	hostPort := net.JoinHostPort(host, port)
	dsn := fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=%s",
		user, password, hostPort, database, sslMode)
	if schema != "" {
		dsn = fmt.Sprintf("%s&search_path=%s", dsn, schema)
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("SKIP: DB open failed: %v", err)
	}
	if err := db.Ping(); err != nil {
		t.Skipf("SKIP: DB ping failed: %v", err)
	}

	// When Schema in env.toml is empty, use the default schema mosavi_group
	if schema == "" {
		schema = "mosavi_group"
	}
	// Whitelist validation: the schema may only contain letters, digits and underscores, to prevent SQL injection
	if matched, _ := regexp.MatchString(`^[a-zA-Z_][a-zA-Z0-9_]*$`, schema); !matched {
		t.Fatalf("invalid schema name: %s", schema)
	}
	if _, err := db.Exec(`SET search_path TO "` + schema + `"`); err != nil {
		t.Skipf("SKIP: set search_path failed: %v", err)
	}
	return db
}

func gpSetup(t *testing.T, db *sql.DB) string {
	t.Helper()
	now := time.Now().UnixMilli()
	traceID := fmt.Sprintf("gp_trace_%d", now)

	// Clean up possibly leftover test data first
	_, _ = db.Exec(fmt.Sprintf(`DELETE FROM %s WHERE group_id = $1`, gpTestTable), gpTestGroupID)

	// Insert one row with gen_pubkey = 'gp_test_key_A', group = gpTestGroupID, ver = 1
	if _, err := db.Exec(fmt.Sprintf(`
		INSERT INTO %s (trace_id, group_id, ver, change_type, actor_pubkey, gen_pubkey, payload, inserted_at)
		VALUES ($1, $2, 1, 'genkey', 'actor1', 'gp_test_key_A', '{}', $3)
	`, gpTestTable), traceID, gpTestGroupID, now); err != nil {
		t.Fatalf("gpSetup: failed to insert change_log: %v", err)
	}
	return traceID
}

func gpCleanup(t *testing.T, db *sql.DB) {
	t.Helper()
	_, _ = db.Exec(fmt.Sprintf(`DELETE FROM %s WHERE group_id = $1`, gpTestTable), gpTestGroupID)
}

// gpCheckDuplicate simulates the query logic of CheckGenPubkeyUniquenessWithTx
func gpCheckDuplicate(t *testing.T, db *sql.DB, genPubkey, excludeGroupID string, excludeVer int64) bool {
	t.Helper()
	var count int
	err := db.QueryRow(fmt.Sprintf(`
		SELECT COUNT(*) FROM %s
		WHERE gen_pubkey = $1 AND change_type = 'genkey'
		AND NOT (group_id = $2 AND ver = $3)
	`, gpTestTable), genPubkey, excludeGroupID, excludeVer).Scan(&count)
	if err != nil {
		t.Fatalf("gpCheckDuplicate: query failed: %v", err)
	}
	return count > 0
}

func TestGenPubkeyUniqueness_SameGroupDifferentVer(t *testing.T) {
	db := gpGetDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("db.Close error: %v", err)
		}
	}()
	gpSetup(t, db)
	defer gpCleanup(t, db)

	// gpTestGroupID ver=1 already has gen_pubkey='gp_test_key_A'
	// Try ver=2 with the same gen_pubkey -> a duplicate should be detected
	dup := gpCheckDuplicate(t, db, "gp_test_key_A", gpTestGroupID, 2)
	if !dup {
		t.Error("expected a duplicate to be detected (same group, different ver), but none was detected")
	}
}

func TestGenPubkeyUniqueness_DifferentGroup(t *testing.T) {
	db := gpGetDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("db.Close error: %v", err)
		}
	}()
	gpSetup(t, db)
	defer gpCleanup(t, db)

	// A different group (same sharded table) using the same gen_pubkey -> a duplicate should be detected
	dup := gpCheckDuplicate(t, db, "gp_test_key_A", gpOtherGroupID, 1)
	if !dup {
		t.Error("expected a duplicate to be detected (different group), but none was detected")
	}
}

func TestGenPubkeyUniqueness_SameGroupSameVer(t *testing.T) {
	db := gpGetDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("db.Close error: %v", err)
		}
	}()
	gpSetup(t, db)
	defer gpCleanup(t, db)

	// Same group and same ver (idempotent retry) -> no duplicate should be detected
	dup := gpCheckDuplicate(t, db, "gp_test_key_A", gpTestGroupID, 1)
	if dup {
		t.Error("an idempotent retry should not detect a duplicate (same group, same ver), but one was detected")
	}
}

func TestGenPubkeyUniqueness_DifferentKey(t *testing.T) {
	db := gpGetDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("db.Close error: %v", err)
		}
	}()
	gpSetup(t, db)
	defer gpCleanup(t, db)

	// A different gen_pubkey -> no duplicate should be detected
	dup := gpCheckDuplicate(t, db, "gp_test_key_B", gpTestGroupID, 2)
	if dup {
		t.Error("a different gen_pubkey should not detect a duplicate, but one was detected")
	}
}

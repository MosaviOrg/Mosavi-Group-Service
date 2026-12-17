// Package pgtest provides isolated temporary schemas for tests that need a real PostgreSQL.
// Runs only when the environment variable GS_TEST_PG_DSN (a dedicated test database, such as postgres://postgres@127.0.0.1:55433/postgres?sslmode=disable) is set,
// otherwise t.Skip. Each test creates a new schema and runs DROP ... CASCADE at the end. It must not point to a stage / prod database.
package pgtest

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const EnvDSN = "GS_TEST_PG_DSN"

// Schema is a temporary schema for a test
type Schema struct {
	Name     string
	DSN      string         // connection string with search_path
	DBConfig model.DBConfig // for use by infra.NewClient
}

// New creates a temporary schema; the test is skipped when GS_TEST_PG_DSN is not set
func New(t *testing.T, prefix string) Schema {
	t.Helper()
	base := strings.TrimSpace(os.Getenv(EnvDSN))
	if base == "" {
		t.Skipf("%s is not set, skipping the test that needs PostgreSQL", EnvDSN)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("failed to parse %s", EnvDSN)
	}
	// Lowercase: the schema is created with a quoted name, but search_path in the DSN is unquoted and PostgreSQL folds it to lowercase.
	name := strings.ToLower(fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()))

	admin, err := gorm.Open(postgres.Open(base), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("failed to connect to the test database: %v", err)
	}
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, name)).Error; err != nil {
		t.Fatalf("failed to create the schema: %v", err)
	}
	t.Cleanup(func() {
		_ = admin.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, name)).Error
		if sqlDB, err := admin.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	q := u.Query()
	q.Set("search_path", name)
	withSchema := *u
	withSchema.RawQuery = q.Encode()

	password, _ := u.User.Password()
	sslmode := u.Query().Get("sslmode")
	if sslmode == "" {
		sslmode = "disable"
	}
	return Schema{
		Name: name,
		DSN:  withSchema.String(),
		DBConfig: model.DBConfig{
			Host:     u.Hostname(),
			Port:     u.Port(),
			User:     u.User.Username(),
			Password: password,
			Database: strings.TrimPrefix(u.Path, "/"),
			Schema:   name,
			SSLMode:  sslmode,
			Timezone: "Asia/Tokyo",
		},
	}
}

// Open opens gorm with a connection string that carries search_path
func (s Schema) Open(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(s.DSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("failed to connect to the test schema: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

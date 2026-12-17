package infra

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

const testDBPassword = `p@ss/w?rd%:x#y&z=1`

func testDBEnv(host, port string) model.Env {
	return model.Env{DBConfig: model.DBConfig{
		Host:     host,
		Port:     port,
		User:     "svc@user:x",
		Password: testDBPassword,
		Database: "groups db",
		Schema:   "mosavi_group",
		SSLMode:  "disable",
		Timezone: "Asia/Tokyo",
	}}
}

// Every part of the configuration reaches pgx unchanged, whatever characters the password and user name contain.
func TestBuildDSNRoundTrip(t *testing.T) {
	dsn := buildDSN(testDBEnv("db.example.internal", "6543"))
	// the GORM postgres driver reads the timezone from the raw DSN
	if !strings.Contains(dsn, "timezone=Asia/Tokyo") {
		t.Errorf("timezone must stay unescaped in the DSN")
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig: %s", log.SafeErr(err))
	}
	if cfg.Password != testDBPassword || cfg.User != "svc@user:x" || cfg.Host != "db.example.internal" ||
		cfg.Port != 6543 || cfg.Database != "groups db" {
		t.Errorf("unexpected config: user=%q host=%q port=%d database=%q password ok=%t",
			cfg.User, cfg.Host, cfg.Port, cfg.Database, cfg.Password == testDBPassword)
	}
	if cfg.RuntimeParams["search_path"] != "mosavi_group" || cfg.RuntimeParams["timezone"] != "Asia/Tokyo" {
		t.Errorf("unexpected runtime params: %v", cfg.RuntimeParams)
	}
	if cfg.TLSConfig != nil {
		t.Error("sslmode=disable must not configure TLS")
	}
}

func assertNoSecrets(t *testing.T, got string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(got, s) {
			t.Errorf("%q must not contain %q", got, s)
		}
	}
}

// A connection string pgx cannot parse (here: a bad port) and a refused connection are logged without the password,
// the user name or the host.
func TestDSNErrorsAreSanitised(t *testing.T) {
	_, err := pgconn.ParseConfig(buildDSN(testDBEnv("db.example.internal", "notaport")))
	if err == nil {
		t.Fatal("want a parse error")
	}
	got := log.SafeErr(err)
	if !strings.HasPrefix(got, "cannot parse the database connection string") {
		t.Errorf("SafeErr(parse error) = %q", got)
	}
	assertNoSecrets(t, got, "p@ss", "svc@user", "svc%40user", "db.example.internal")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// port 1 on loopback: refused at once, nothing listens there
	_, err = pgconn.Connect(ctx, buildDSN(testDBEnv("localhost", "1")))
	if err == nil {
		t.Skip("something accepted a connection on localhost:1")
	}
	got = log.SafeErr(err)
	if !strings.HasPrefix(got, "failed to connect to the database") {
		t.Errorf("SafeErr(connect error) = %q", got)
	}
	assertNoSecrets(t, got, "p@ss", "svc@user", "svc%40user", "localhost", "127.0.0.1", "groups db")
}

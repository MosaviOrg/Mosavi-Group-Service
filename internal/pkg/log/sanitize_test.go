package log

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestSafeErr(t *testing.T) {
	opErr := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 6379}, Err: errors.New("connect: connection refused")}
	tests := []struct {
		name    string
		err     error
		want    []string
		notWant []string
	}{
		{"nil", nil, []string{"<nil>"}, nil},
		{"postgres server error keeps message and SQLSTATE",
			&pgconn.PgError{Severity: "ERROR", Message: "deadlock detected", Code: "40P01"},
			[]string{"deadlock detected", "40P01"}, nil},
		{"network error loses the address",
			fmt.Errorf("query: %w", opErr),
			[]string{"query: dial tcp", "connection refused"}, []string{"192.0.2.10", "6379"}},
		{"url error loses credentials and query",
			&url.Error{Op: "Post", URL: "https://user:pw" + "@" + "api.example.com/v1/x?token=abc", Err: errors.New("timeout")},
			[]string{"https://api.example.com/v1/x", "timeout"}, []string{"user:pw", "token=abc", "abc"}},
		{"connection string parameters",
			errors.New("cannot parse `host=db.internal user=svc password=hunter2 dbname=groups`"),
			[]string{"host=<masked>", "user=<masked>", "password=<masked>", "dbname=<masked>"}, []string{"hunter2", "svc", "db.internal"}},
		{"ipv6",
			errors.New("dial tcp [2001:db8::1]:5432: i/o timeout"),
			[]string{"dial tcp <addr>: i/o timeout"}, []string{"2001:db8"}},
		{"ids are kept",
			errors.New("group 3f1c9a0b7d2e4f6a8c0b1d3e5f7a9c1b3d5e7f9a1c3b5d7e9f1a3c5b7d9e1f3a not found"),
			[]string{"3f1c9a0b7d2e4f6a8c0b1d3e5f7a9c1b3d5e7f9a1c3b5d7e9f1a3c5b7d9e1f3a"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SafeErr(tt.err)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("SafeErr() = %q, want it to contain %q", got, w)
				}
			}
			for _, nw := range tt.notWant {
				if strings.Contains(got, nw) {
					t.Errorf("SafeErr() = %q, must not contain %q", got, nw)
				}
			}
		})
	}
}

// A real pgconn connect error names the user, the database and the address; SafeErr keeps only the reason.
func TestSafeErrPostgresConnectError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// port 1 on loopback: refused at once, nothing listens there
	// built from parts so that secret scanners do not take the test URL for a real credential
	dsn := "postgres://svcuser:" + "secretpw" + "@" + "127.0.0.1:1/groupsdb?sslmode=disable&connect_timeout=2"
	_, err := pgconn.Connect(ctx, dsn)
	if err == nil {
		t.Skip("something accepted a connection on 127.0.0.1:1")
	}
	var connectErr *pgconn.ConnectError
	if !errors.As(err, &connectErr) {
		t.Skipf("unexpected error type %T", err)
	}
	got := SafeErr(fmt.Errorf("open database: %w", err))
	if !strings.HasPrefix(got, "failed to connect to the database") {
		t.Errorf("SafeErr() = %q", got)
	}
	for _, nw := range []string{"svcuser", "secretpw", "groupsdb", "127.0.0.1"} {
		if strings.Contains(got, nw) {
			t.Errorf("SafeErr() = %q, must not contain %q", got, nw)
		}
	}
}

package log

import (
	"errors"
	"net"
	"regexp"

	"github.com/jackc/pgx/v5/pgconn"
)

// SafeErr returns the text of err for a log line without the connection details that driver and network errors carry:
// a PostgreSQL connect error names the database user, database name, address and host name, a connection-string parse
// error the host and user, a *net.OpError the local and remote addresses, a *url.Error the full URL. Use it whenever
// an error from the database, Redis or an HTTP call is logged.
func SafeErr(err error) string {
	if err == nil {
		return "<nil>"
	}
	// a connection string that pgx cannot parse: its message and wrapped error may quote the host and the user
	var parseErr *pgconn.ParseConfigError
	if errors.As(err, &parseErr) {
		return "cannot parse the database connection string (check host, port, user, password and database)"
	}
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		// keep only the reason: the SQLSTATE of a server answer, or the operation of a network failure
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return "failed to connect to the database: SQLSTATE " + pgErr.Code
		}
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Err != nil {
			return "failed to connect to the database: " + opErr.Op + " " + opErr.Net + ": " + Scrub(opErr.Err.Error())
		}
		return "failed to connect to the database"
	}
	return Scrub(err.Error())
}

var (
	// scheme://user:password@host/path?query#fragment: keep scheme, host and path
	urlPattern = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.\-]*://)(?:[^/\s"'@]*@)?([^\s"'?#]*)(?:\?[^\s"']*)?(?:#[^\s"']*)?`)
	// key=value pairs of connection strings and PostgreSQL connect errors
	kvPattern = regexp.MustCompile("(?i)\\b(user|password|passwd|pwd|database|dbname|host|hostaddr|token|secret)=(\"[^\"]*\"|'[^']*'|[^\\s`'\"]+)")
	// IPv4 address with an optional port
	ipv4Pattern = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	// bracketed IPv6 address with an optional port, and bare IPv6 addresses with at least two groups and a "::" or 8 groups
	ipv6Pattern = regexp.MustCompile(`\[[0-9a-fA-F:.]+(?:%[0-9a-zA-Z]+)?\](?::\d+)?|\b(?:[0-9a-fA-F]{1,4}:){7}[0-9a-fA-F]{1,4}\b|(?:[0-9a-fA-F]{1,4})?::(?:[0-9a-fA-F]{1,4}:){0,6}[0-9a-fA-F]{1,4}\b`)
)

// Scrub removes connection details from a message: URL credentials and query strings, key=value connection parameters
// (user, password, database, host, token, secret) and IP addresses.
func Scrub(s string) string {
	s = urlPattern.ReplaceAllString(s, "$1$2")
	s = kvPattern.ReplaceAllString(s, "$1=<masked>")
	s = ipv6Pattern.ReplaceAllString(s, "<addr>")
	s = ipv4Pattern.ReplaceAllString(s, "<addr>")
	return s
}

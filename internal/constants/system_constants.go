package constants

import "time"

// ========== Environment ==========
const (
	EnvProduction      = "release"
	EnvDevelopment     = "debug"
	EnvTest            = "test"
	EnvProductionTask  = "releaseTask"
	EnvDevelopmentTask = "debugTask"
	EnvTestTask        = "testTask"
)

// ========== HTTP Headers ==========
const (
	HeaderTraceID       = "Trace-Id"
	HeaderRootTraceID   = "Root-Trace-Id"
	HeaderAuthorization = "Authorization"
	HeaderOrigin        = "Origin"
	HeaderContentType   = "Content-Type"
	HeaderAccept        = "Accept"
	HeaderPubkey        = "Pubkey"
	HeaderCustom        = "X-Custom-Header"
	HeaderContentLength = "Content-Length"
	HeaderUserAgent     = "User-Agent"
	HeaderDeviceID      = "Device-Id"
	HeaderContentEK     = "x-content-ek" // encrypted transport: AES key wrapped with NIP-44
)

// ========== Database ==========
const (
	RelaySchema = "relay" // schema holding the relay's event table (used when DBConfig.RelaySchema is not configured)
)

// ========== User-Agent Keys ==========
const (
	UAKeyVersion     = "Version"
	UAKeyBuild       = "Build"
	UAKeyOS          = "OS"
	UAKeyOSVersion   = "OSVersion"
	UAKeyDevice      = "Device"
	UAKeyResolution  = "Resolution"
	UAKeyEnv         = "Env"
	UAKeyLanguage    = "Language"
	UAKeyAppName     = "AppName"
	UAKeyBuildConfig = "BuildConfig"
	UAKeyTimeZoneID  = "TimeZoneID"
	UAKeyTimeZone    = "TimeZone"
)

// ========== Request Parsing ==========
const (
	// Parse types
	RequestParseTypeBody  = "Body"
	RequestParseTypeQuery = "Query"
	RequestParseTypePath  = "Path"

	// Error types
	RequestErrorTypeParseFailed    = "Parse failed"
	RequestErrorTypeValidateFailed = "Validation failed"

	// Delimiters
	RequestUADelimiter     = " " // User-Agent field delimiter
	RequestUAKeyValueDelim = "/" // User-Agent key-value delimiter

	// Struct tags
	RequestTagParam = "param"

	// Error messages
	RequestErrorNonStructType       = "requires a struct type"
	RequestErrorAPIContextNil       = "apiContext is nil"
	RequestErrorInvalidVersionCount = "invalid version format"
)

// ========== HTTP Methods ==========
const (
	MethodGET     = "GET"
	MethodPost    = "POST"
	MethodPut     = "PUT"
	MethodPatch   = "PATCH"
	MethodDelete  = "DELETE"
	MethodOptions = "OPTIONS"
)

// ========== CORS ==========
const (
	CORSAllowAllOrigins = "*"
)

// ========== Redis ==========
const (
	RedisLockValue = "locked"
)

// ========== Timeouts and Durations ==========
const (
	HTTPReadHeaderTimeout = 10 * time.Second
	HTTPShutdownTimeout   = 5 * time.Second
	CORSMaxAge            = 12 * time.Hour
)

// ========== Database ==========
const (
	// Database connection and initialization
	DBConnectionError = "failed to open the database"
	DBInitSuccess     = "database ready"

	// Database migration logs
	DBMigrationShardComplete  = "sharded table migration finished in %v"
	DBMigrationShardStats     = "sharded table migration: succeeded %d, failed %d, total %d"
	DBMigrationNormalStart    = "migrating tables"
	DBMigrationNormalComplete = "all %d tables migrated (took %v)"
	DBMigrationNormalFailed   = "table migration failed (took %v): %v"
	DBMigrationTableCount     = "tables to migrate: %d"
	DBMigrationPluginRegister = "registering the sharding plugin"
	DBMigrationPluginFailed   = "failed to register the sharding plugin: %v"
	DBCallbackRegistered      = "timestamp callbacks registered"

	// Sharded table migration logs
	DBShardMigrationStart        = "migrating %d sharded tables"
	DBShardMigrationTableSuccess = "[%d/%d] table %s migrated (took %v)"
	DBShardMigrationTableFailed  = "[%d/%d] table %s migration failed (took %v): %v"
	DBShardConstraintSuccess     = "unique constraint created on %s"
	DBShardConstraintFailed      = "failed to create unique constraint on %s: %v"
	DBShardMigrationErrors       = "%d of %d sharded tables failed to migrate (see the lines above)"

	// View migration logs
	DBViewMigrationStart    = "migrating views"
	DBViewCreated           = "view %s created"
	DBViewAlreadyExists     = "view %s already exists (skipped)"
	DBViewCreationFailed    = "failed to create view %s: %v"
	DBViewMigrationComplete = "views migrated"
)

// ========== Server Messages ==========
const (
	ServerStarting         = "HTTP server listening, Address: %s"
	ServerListenError      = "HTTP server failed: %v"
	ServerShuttingDown     = "shutting down the HTTP server"
	ServerShutdownComplete = "HTTP server stopped"
	ServerShutdownError    = "HTTP server shutdown failed: %v"
)

// ========== Log Prefixes ==========
const (
	LogPrefixController = "[Controller]"
	LogPrefixService    = "[Service]"
	LogPrefixRepo       = "[Repo]"
	LogPrefixMiddleware = "[Middleware]"
	LogPrefixCron       = "[Cron]"
)

// ========== Task Suffix ==========
const (
	TaskSuffix = "Task"
)

// ========== OpenTelemetry ==========
const (
	OtelTraceIDKey     = "trace.id"
	OtelRootTraceIDKey = "root.trace.id"
)

// ========== ShardChars ==========
const (
	ShardChars = "abcdef0123456789"
)

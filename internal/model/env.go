package model

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

var EnvConfig = Env{}

type Env struct {
	Basic       Basic
	DBConfig    DBConfig
	RedisConfig RedisConfig
	NostrConfig NostrConfig
	Switchboard Switchboard
	PushServer  PushServer
}

type Basic struct {
	Env                          string
	HttpAddress                  string
	LogLevel                     string // log level: debug, info (default), warn, error; env LOG_LEVEL overrides it
	LogFormat                    string // log format: json (default) or console (local development)
	MosaviServiceNesc            string
	MossGatewayBaseUrl           string // Mosavi-Gateway-Service base URL (timestamp for signed Mosavi-Api-Service requests)
	MossApiBaseURL               string // Mosavi-Api-Service base URL (optional burn-after-reading lookup in group upgrade)
	MossGroupEphemeralConfigPath string
	MossApiRequestPubkey         string
	MossApiRequestPrikey         string
	MossApiRequestToken          string
	MossApiTimeStampPath         string
	OwnerTransferExpirationSec   int    // group owner transfer validity time (seconds); no default, set it (e.g. 604800 = 7 days)
	MinAppVersion                string // value of the "version" field (minimum app version) written into the metadata of new groups; when empty it is constants.MinAppVersion, read it with GetMinAppVersion(). The service never compares it with the client version
	// NoReviewJoinDisabled disables joining without review. Default false.
	// When not configured / false, all behaviour is exactly as before the change. When true: group creation / metadata update do not allow requireReview=false (6631),
	// encryptedGenkeyWithClientKey is no longer saved, member/join of no-review groups writes a review request instead (state="applied"),
	// member/join/genkey is rejected, and an admin leaving the group no longer requires encryptedGenkeyWithClientKey.
	NoReviewJoinDisabled bool
	// GroupSyncMemberCheckDisabled turns off the caller membership check of /v1/groups/metadata/list and /v1/groups/member/list.
	// Default false = check enabled (fix in effect): only groups the caller is currently in, or was in and has left (with the original "left" semantics), are returned;
	// groupIds the caller never joined are silently skipped. Use only as an emergency fallback: set to true to restore the behaviour before the change.
	// In production it can be overridden by the environment variable GROUP_SYNC_MEMBER_CHECK_DISABLED (takes precedence over ENV_CONTENTS).
	GroupSyncMemberCheckDisabled bool
	// GroupUpgradeAuthCheckDisabled turns off the caller check of POST /v1/groups/upgrade.
	// Default false = check enabled (fix in effect): the caller must be a current member of the group and hold the genkey of the reported genkeyVer generation;
	// isDisbanded is accepted only when the metadata of that version is being backfilled (the disband state of a version that already has metadata cannot be changed through upgrade).
	// Use only as an emergency fallback: set to true to restore the behaviour before the change.
	// In production it can be overridden by the environment variable GROUP_UPGRADE_AUTH_CHECK_DISABLED (takes precedence over ENV_CONTENTS).
	GroupUpgradeAuthCheckDisabled bool
	// JoinGenkeyTicketDisabled turns off the join ticket check of POST /v1/groups/{id}/member/join/genkey.
	// Default false = check enabled: a new member may report the genkey only within 30 minutes after member/join verified
	// the invitation signature and returned state="pending"; otherwise 6610 is returned (the same as an expired invitation).
	// Retries of members already in the group are not affected.
	// Use only as an emergency fallback: set to true to restore the behaviour before the change.
	// Can be overridden by the environment variable GROUP_JOIN_GENKEY_TICKET_DISABLED (takes precedence over ENV_CONTENTS).
	JoinGenkeyTicketDisabled bool
	// JoinRateLimitDisabled turns off the join rate limit. Default false = enabled. The environment variable
	// GROUP_JOIN_RATE_LIMIT_DISABLED overrides it.
	JoinRateLimitDisabled bool
	// JoinRateLimitPerPubkeyHourly is the maximum number of distinct groups one pubkey may try to join per hour.
	// 0 = default (constants.DefaultJoinRatePerPubkeyHourly), negative = unlimited.
	JoinRateLimitPerPubkeyHourly int
	// JoinRateLimitPerIPHourly is the maximum number of distinct groups one source IP may try to join per hour.
	// 0 / negative = unlimited (default).
	// Behind the gateway the ClientIP this service sees is usually the address of the gateway or a load balancer;
	// enable it only when the real client IP reaches this service reliably, otherwise all users share one counter.
	JoinRateLimitPerIPHourly int
	// InviteRateLimitDisabled turns off the invite rate limit (the inviter / invitee counts of member/invite, and the
	// per-sharer count of member/join for no-review groups). Default false = enabled. The group owner / admins are not
	// limited. The environment variable GROUP_INVITE_RATE_LIMIT_DISABLED overrides it (takes precedence over ENV_CONTENTS).
	InviteRateLimitDisabled bool
	// InviteRateGroupsPerInviterHourly is the number of distinct groups one regular member may be involved in per hour as
	// inviter (operator of member/invite), and, counted separately with the same limit, as sharer (signer of the
	// invitation used by member/join of a no-review group).
	// 0 = default (constants.DefaultInviteRateGroupsPerInviterHourly), negative = unlimited.
	InviteRateGroupsPerInviterHourly int
	// InviteRateInviteesPerInviterHourly is the number of people one regular member may add through member/invite per
	// hour (deduplicated by "group + invitee"). 0 = default (constants.DefaultInviteRateInviteesPerInviterHourly), negative = unlimited.
	InviteRateInviteesPerInviterHourly int
	// InviteRateGroupsPerInviteeHourly is the number of distinct groups one pubkey may be added to through member/invite
	// per hour. 0 = default (constants.DefaultInviteRateGroupsPerInviteeHourly), negative = unlimited.
	InviteRateGroupsPerInviteeHourly int
	// CreateRateLimitDisabled turns off the per-creator limit of POST /v1/groups/create. Default false = enabled. The
	// environment variable GROUP_CREATE_RATE_LIMIT_DISABLED overrides it (takes precedence over ENV_CONTENTS).
	CreateRateLimitDisabled bool
	// CreateRateGroupsPerCreatorHourly is the number of groups one pubkey may create per hour.
	// 0 = default (constants.DefaultCreateRateGroupsPerCreatorHourly), negative = unlimited.
	CreateRateGroupsPerCreatorHourly int
	// CreateMaxInitialMembers is the number of members (creator included) one create may list; above it 6625 is returned.
	// 0 = default (constants.DefaultCreateMaxInitialMembers), negative = only the group member limit (3000) applies.
	CreateMaxInitialMembers int
	// MaxRequestBodyBytes is the largest request body accepted; a larger one is refused with 6400 before it is read
	// completely. 0 = default (constants.DefaultMaxRequestBodyBytes, 16 MiB), negative = unlimited.
	MaxRequestBodyBytes int64
	// MaxSyncGroupListItems is the longest groupList accepted by genkey/list, metadata/list and member/list (6400 above it).
	// 0 = default (constants.DefaultMaxSyncGroupListItems), negative = unlimited.
	MaxSyncGroupListItems int
	// MaxUpgradeGroupListItems is the longest groupList accepted by upgrade (6400 above it).
	// 0 = default (constants.DefaultMaxUpgradeGroupListItems), negative = unlimited.
	MaxUpgradeGroupListItems int
	// MaxOwnedGroupsPerPubkey is the number of active groups one pubkey may own; creating a group or accepting an owner
	// transfer beyond it returns 6616. 0 = default (constants.UserMaxOwnedGroupCount), negative = unlimited.
	MaxOwnedGroupsPerPubkey int
	// EventListCheckMode is the check of the eventList that clients submit with group requests: off / report / enforce,
	// not set = enforce.
	//   - off: no check;
	//   - report: check id, signature, kind, recipient, count and size of every event; a failing event is only logged
	//     (warning) and the events are stored and broadcast as before;
	//   - enforce: when one event fails the whole request is rejected (6400); the transaction is rolled back, nothing is
	//     stored or broadcast.
	// The environment variable GROUP_EVENTLIST_CHECK_MODE overrides it (takes precedence over ENV_CONTENTS). Startup fails
	// on any other value.
	EventListCheckMode string
}

// GetEventListCheckMode returns the eventList check mode; enforce when not set
func (b Basic) GetEventListCheckMode() string {
	if b.EventListCheckMode == "" {
		return constants.EventListCheckEnforce
	}
	return b.EventListCheckMode
}

// validEventListCheckMode reports whether mode is a valid value (empty = default)
func validEventListCheckMode(mode string) bool {
	switch mode {
	case "", constants.EventListCheckOff, constants.EventListCheckReport, constants.EventListCheckEnforce:
		return true
	}
	return false
}

// GetInviteRateGroupsPerInviterHourly returns the limit of distinct groups per inviter per hour; <= 0 means unlimited
func (b Basic) GetInviteRateGroupsPerInviterHourly() int {
	return intOrDefault(b.InviteRateGroupsPerInviterHourly, constants.DefaultInviteRateGroupsPerInviterHourly)
}

// GetInviteRateInviteesPerInviterHourly returns the limit of people one inviter adds through member/invite per hour; <= 0 means unlimited
func (b Basic) GetInviteRateInviteesPerInviterHourly() int {
	return intOrDefault(b.InviteRateInviteesPerInviterHourly, constants.DefaultInviteRateInviteesPerInviterHourly)
}

// GetInviteRateGroupsPerInviteeHourly returns the limit of distinct groups one invitee is added to through member/invite per hour; <= 0 means unlimited
func (b Basic) GetInviteRateGroupsPerInviteeHourly() int {
	return intOrDefault(b.InviteRateGroupsPerInviteeHourly, constants.DefaultInviteRateGroupsPerInviteeHourly)
}

// GetCreateRateGroupsPerCreatorHourly returns the number of groups one pubkey may create per hour; <= 0 means unlimited
func (b Basic) GetCreateRateGroupsPerCreatorHourly() int {
	return intOrDefault(b.CreateRateGroupsPerCreatorHourly, constants.DefaultCreateRateGroupsPerCreatorHourly)
}

// GetCreateMaxInitialMembers returns the number of members one create may list; <= 0 means only the group member limit
func (b Basic) GetCreateMaxInitialMembers() int {
	return intOrDefault(b.CreateMaxInitialMembers, constants.DefaultCreateMaxInitialMembers)
}

// GetMaxRequestBodyBytes returns the largest request body accepted; <= 0 means unlimited
func (b Basic) GetMaxRequestBodyBytes() int64 {
	if b.MaxRequestBodyBytes == 0 {
		return constants.DefaultMaxRequestBodyBytes
	}
	return b.MaxRequestBodyBytes
}

// GetMaxSyncGroupListItems returns the longest groupList of the sync lists; <= 0 means unlimited
func (b Basic) GetMaxSyncGroupListItems() int {
	return intOrDefault(b.MaxSyncGroupListItems, constants.DefaultMaxSyncGroupListItems)
}

// GetMaxUpgradeGroupListItems returns the longest groupList of upgrade; <= 0 means unlimited
func (b Basic) GetMaxUpgradeGroupListItems() int {
	return intOrDefault(b.MaxUpgradeGroupListItems, constants.DefaultMaxUpgradeGroupListItems)
}

// GetMaxOwnedGroupsPerPubkey returns the number of active groups one pubkey may own; <= 0 means unlimited
func (b Basic) GetMaxOwnedGroupsPerPubkey() int {
	return intOrDefault(b.MaxOwnedGroupsPerPubkey, constants.UserMaxOwnedGroupCount)
}

func intOrDefault(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// GetJoinRatePerPubkeyHourly returns the maximum number of distinct groups one pubkey may try to join per hour; <= 0 means unlimited
func (b Basic) GetJoinRatePerPubkeyHourly() int {
	if b.JoinRateLimitPerPubkeyHourly == 0 {
		return constants.DefaultJoinRatePerPubkeyHourly
	}
	return b.JoinRateLimitPerPubkeyHourly
}

// GetMinAppVersion is the value of the "version" field (minimum app version) of new group metadata, stored with the group
// and delivered to clients as group data: Basic.MinAppVersion in env takes precedence; when not configured it is
// constants.MinAppVersion. The service does not read the client version and handles every client the same way.
func (b Basic) GetMinAppVersion() string {
	if v := strings.TrimSpace(b.MinAppVersion); v != "" {
		return v
	}
	return constants.MinAppVersion
}

type DBConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	Database string
	Schema   string
	SSLMode  string
	Timezone string
	// RelaySchema is the schema holding the relay's event table; when empty it is constants.RelaySchema, read it with GetRelayEventTable()
	RelaySchema string
}

// GetRelayEventTable is the full name of the relay's event table (schema.event): DBConfig.RelaySchema in env takes precedence,
// when not configured it is constants.RelaySchema (mosavi behaviour unchanged). Deployments that keep the relay table in another schema specify it in env.
func (d DBConfig) GetRelayEventTable() string {
	schema := strings.TrimSpace(d.RelaySchema)
	if schema == "" {
		schema = constants.RelaySchema
	}
	return schema + ".event"
}

type RedisConfig struct {
	Host          string
	Port          int
	Password      string
	DB            int
	SwitchboardDB int
	TLS           bool
}

type NostrConfig struct {
	RelayURL           string `toml:"RelayURL"`           // Nostr relay server URL
	MaxConnsPerRelay   int    `toml:"MaxConnsPerRelay"`   // maximum number of connections per relay
	ConnTimeoutSec     int    `toml:"ConnTimeoutSec"`     // connection timeout (seconds)
	SendTimeoutSec     int    `toml:"SendTimeoutSec"`     // send timeout (seconds)
	EnableAutoScale    bool   `toml:"EnableAutoScale"`    // whether to enable auto scaling
	AutoScaleThreshold int    `toml:"AutoScaleThreshold"` // auto scaling trigger threshold (percentage)
}

type Switchboard struct {
	// SwitchboardCategory is required. Presence / client_message sent by SB are read from the go-common svcstream stream
	// gwsvc:stream:{SwitchboardCategory}, and pushes to clients are written to the ws-gateway shard streams with this category;
	// both live in RedisConfig.SwitchboardDB.
	SwitchboardCategory string
}

type PushServer struct {
	BaseUrl          string
	PushGroupMessage string
}

// logLevelEnv is the environment variable that overrides Basic.LogLevel; every service of the stack accepts it.
const logLevelEnv = "LOG_LEVEL"

// applyLogLevelEnv sets Basic.LogLevel from LOG_LEVEL when that variable is set and not blank.
func applyLogLevelEnv(b *Basic) {
	if v := strings.TrimSpace(os.Getenv(logLevelEnv)); v != "" {
		b.LogLevel = v
	}
}

func NewEnv() Env {
	if envContents := strings.TrimSpace(os.Getenv("ENV_CONTENTS")); envContents != "" {
		viper.SetConfigType("json")
		if err := viper.ReadConfig(strings.NewReader(envContents)); err != nil {
			log.Errorf("failed to read config from ENV_CONTENTS: %v", log.SafeErr(err))
			panic(err)
		}
	} else {
		viper.SetConfigName("env")
		viper.SetConfigType("toml")
		viper.AddConfigPath(".")
		if err := viper.ReadInConfig(); err != nil {
			log.Errorf("failed to read env.toml: %v", log.SafeErr(err))
			panic(err)
		}
	}
	if err := viper.Unmarshal(&EnvConfig); err != nil {
		log.Errorf("failed to decode the configuration: %v", log.SafeErr(err))
		panic(err)
	}
	applyLogLevelEnv(&EnvConfig.Basic)
	// Rebuild the logger with the configured level and format (until here: info, json)
	if err := log.InitLogger(EnvConfig.Basic.LogLevel, EnvConfig.Basic.LogFormat); err != nil {
		log.Warnf("logger configuration: %v", log.SafeErr(err))
	}
	envBool(&EnvConfig.Basic.GroupSyncMemberCheckDisabled, "GROUP_SYNC_MEMBER_CHECK_DISABLED")
	envBool(&EnvConfig.Basic.GroupUpgradeAuthCheckDisabled, "GROUP_UPGRADE_AUTH_CHECK_DISABLED")
	envBool(&EnvConfig.Basic.JoinGenkeyTicketDisabled, "GROUP_JOIN_GENKEY_TICKET_DISABLED")
	envBool(&EnvConfig.Basic.JoinRateLimitDisabled, "GROUP_JOIN_RATE_LIMIT_DISABLED")
	envBool(&EnvConfig.Basic.InviteRateLimitDisabled, "GROUP_INVITE_RATE_LIMIT_DISABLED")
	envBool(&EnvConfig.Basic.CreateRateLimitDisabled, "GROUP_CREATE_RATE_LIMIT_DISABLED")
	// the no-review join switch can also be turned on by an environment variable (when it is not set nothing changes)
	envBool(&EnvConfig.Basic.NoReviewJoinDisabled, "GROUP_NO_REVIEW_JOIN_DISABLED")
	// check mode of the client eventList
	if s, ok := os.LookupEnv("GROUP_EVENTLIST_CHECK_MODE"); ok {
		EnvConfig.Basic.EventListCheckMode = s
	}
	EnvConfig.Basic.EventListCheckMode = strings.ToLower(strings.TrimSpace(EnvConfig.Basic.EventListCheckMode))
	if !validEventListCheckMode(EnvConfig.Basic.EventListCheckMode) {
		err := fmt.Errorf("invalid EventListCheckMode %q (want off, report or enforce)", EnvConfig.Basic.EventListCheckMode)
		log.Errorf("invalid configuration: %v", log.SafeErr(err))
		panic(err)
	}

	configSource := "env.toml"
	if strings.TrimSpace(os.Getenv("ENV_CONTENTS")) != "" {
		configSource = "ENV_CONTENTS"
	}
	effectiveLevel, _ := log.ParseLevel(EnvConfig.Basic.LogLevel)
	log.Infof("configuration loaded, Source: %s, Env: %s, HttpAddress: %s, LogLevel: %s",
		configSource, EnvConfig.Basic.Env, EnvConfig.Basic.HttpAddress, effectiveLevel)

	// print one line only when enabled, to confirm after release; when not enabled (Mosavi) the logs are the same as before the change
	if EnvConfig.Basic.NoReviewJoinDisabled {
		log.Infof("Basic.NoReviewJoinDisabled=true: this deployment has disabled joining without review")
	}
	// print only when the check is turned off (emergency fallback), for confirmation
	if EnvConfig.Basic.GroupSyncMemberCheckDisabled {
		log.Warnf("Basic.GroupSyncMemberCheckDisabled=true: metadata/list, member/list caller membership check is OFF")
	}
	// print only when the check is turned off (emergency fallback), for confirmation
	if EnvConfig.Basic.GroupUpgradeAuthCheckDisabled {
		log.Warnf("Basic.GroupUpgradeAuthCheckDisabled=true: groups/upgrade caller check is OFF")
	}
	if EnvConfig.Basic.JoinGenkeyTicketDisabled {
		log.Warnf("Basic.JoinGenkeyTicketDisabled=true: member/join/genkey join ticket check is OFF")
	}
	if EnvConfig.Basic.JoinRateLimitDisabled {
		log.Warnf("Basic.JoinRateLimitDisabled=true: join rate limit is OFF")
	}
	if EnvConfig.Basic.InviteRateLimitDisabled {
		log.Warnf("Basic.InviteRateLimitDisabled=true: invite rate limit is OFF")
	}
	// print only when the check is not enforced, for confirmation
	if mode := EnvConfig.Basic.GetEventListCheckMode(); mode != constants.EventListCheckEnforce {
		log.Warnf("Basic.EventListCheckMode=%s: client eventList events are not rejected", mode)
	}

	return EnvConfig
}

// envBool overrides *dst with the environment variable name when it exists; startup fails when the value is not a boolean, so that a misspelled switch is not silently ignored.
func envBool(dst *bool, name string) {
	s, ok := os.LookupEnv(name)
	if !ok {
		return
	}

	b, err := strconv.ParseBool(strings.TrimSpace(s))
	if err != nil {
		log.Errorf("invalid %s=%q: %v", name, s, log.SafeErr(err))
		panic(err)
	}

	*dst = b
}

func (b *Basic) IsRelease() bool {
	return b.Env == gin.ReleaseMode
}

func (b *Basic) IsDebug() bool {
	return b.Env == gin.DebugMode
}

func (b *Basic) IsTest() bool {
	return b.Env == gin.TestMode
}

func (b *Basic) IsReleaseTask() bool {
	return b.Env == fmt.Sprintf("%s%s", gin.ReleaseMode, constants.TaskSuffix)
}

func (b *Basic) IsDebugTask() bool {
	return b.Env == fmt.Sprintf("%s%s", gin.DebugMode, constants.TaskSuffix)
}

func (b *Basic) IsTestTask() bool {
	return b.Env == fmt.Sprintf("%s%s", gin.TestMode, constants.TaskSuffix)
}

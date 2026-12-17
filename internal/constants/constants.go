package constants

// ========== logic ==========
const (
	MinAppVersion              = "1.8.0" // default "version" field (minimum app version) of new group metadata; group data only, never compared with the client version
	InitialVersion             = 1       // initial version number
	JoinQRCodeTTLSeconds int64 = 604800  // validity period of joining by QR code (seconds)
)

// ========== Metadata Fields ==========
const (
	MetadataFieldName    = "name"    // metadata field: group name
	MetadataFieldPicture = "picture" // metadata field: group picture
	MetadataFieldNotice  = "notice"  // metadata field: group notice
)

// ========== Version Number Fields ==========
const (
	VersionFieldMember   = "memberVer"   // version field: member version
	VersionFieldGenkey   = "genkeyVer"   // version field: generated key version
	VersionFieldMetadata = "metadataVer" // version field: metadata version
)

// ========== Actions ==========
const (
	ActionCreate               = "create"               // action: create group
	ActionAddAdmin             = "addAdmin"             // action: add admin
	ActionRemoveAdmin          = "removeAdmin"          // action: remove admin
	ActionAddMember            = "addMember"            // action: add member
	ActionRemoveMember         = "removeMember"         // action: remove member
	ActionMemberJoin           = "memberJoin"           // action: member joins
	ActionMemberJoinGenkey     = "memberJoinGenkey"     // action: member reports genkey
	ActionMemberQuit           = "memberQuit"           // action: member leaves the group voluntarily
	ActionUpdateMetadata       = "updateMetadata"       // action: update metadata
	ActionGenkeyUpdate         = "genkeyUpdate"         // action: update genkey
	ActionDelete               = "delete"               // action: delete (generic)
	ActionMemberInviteNoReview = "memberInviteNoReview" // action: member invitation (no review)
	ActionAcceptJoinRequest    = "acceptJoinRequest"    // action: approve join request
	ActionUpdateApplyInfo      = "updateApplyInfo"      // action: update join request summary
	ActionUpdateApplyInfoList  = "updateApplyInfoList"  // action: update join request summary list
	ActionDisbandGroup         = "disbandGroup"         // action: disband group
	ActionUpdateNickname       = "updateAlias"          // action: update member nickname
	ActionApplyOwner           = "applyOwner"           // action: apply to transfer group owner
	ActionChangeOwner          = "changeOwner"          // action: apply to transfer group owner
	ActionGroupNotification    = "groupNotification"    // action: group notification red-dot snapshot
	ActionUpgradeGroup         = "UpgradeGroup"
)

// ========== Group Notice Constants ==========
const (
	GroupNoticeTypeOwnerTransfer = "owner_transfer"
	GroupNoticeStatusPending     = "pending"
	GroupNoticeStatusAccepted    = "accepted"
	GroupNoticeStatusRejected    = "rejected"
	GroupNoticeStatusCanceled    = "canceled"
	GroupNoticeStatusExpired     = "expired"
	GroupNoticeMaxPerUser        = 100
)

// ========== Owner Transfer Constants ==========
const (
	// Owner transfer actions
	OwnerTransferActionAccept = "accept" // accept the transfer
	OwnerTransferActionReject = "reject" // reject the transfer
	OwnerTransferActionCancel = "cancel" // cancel the transfer

	// Owner transfer signature purpose
	OwnerTransferSignaturePurposeGroupOwnerPubkey = "GROUP_OWNER_PUBKEY"
)

// ========== Owner Transfer Error Messages ==========
const (
	// Permission errors
	ErrMsgOnlyOwnerCanTransfer  = "only owner can transfer group"
	ErrMsgTargetNotMember       = "target is not a group member"
	ErrMsgPendingTransferExists = "pending transfer request exists, please handle it first"
	ErrMsgOnlyTargetCanAccept   = "only target can accept transfer"
	ErrMsgOnlyTargetCanReject   = "only target can reject transfer"
	ErrMsgOnlyOwnerCanCancel    = "only original owner can cancel transfer"
	ErrMsgInvalidAction         = "invalid action, must be accepted/rejected/cancel"

	// Validation errors
	ErrMsgGenPubkeyRequired        = "genPubkey is required for accepted action"
	ErrMsgMemberGenkeyListRequired = "memberGenkeyList is required for accepted action"
	ErrMsgMetadataRequired         = "metadata is required for accepted action"
	ErrMsgTransferNotFound         = "transfer request not found"
	ErrMsgTransferAlreadyProcessed = "transfer request already processed"
	ErrMsgTransferExpired          = "transfer request has expired"
	ErrMsgGroupIDMismatch          = "groupID mismatch"
	ErrMsgTransferIDExists         = "transfer ID already exists"
	ErrMsgInvalidOwnerTransferSig  = "invalid owner transfer signature"
)

// ========== Batch Operation Settings ==========
const (
	BatchInsertSize = 100 // chunk size for batch inserts (100 records per batch, applies to all batch insert scenarios)
)

// ========== Metadata Fields ==========
const (
	MemberActionAdd    = "add"
	MemberActionRemove = "remove"

	MemberActionJoin        = "join"
	MemberActionLeft        = "left"
	MemberActionAliasRename = "aliasRename" // action: rename alias
	MemberActionRoleChange  = "roleChange"  // action: change member role

	MemberActionUnhandled = "unhandled" // status: the member still has to update the genkey during group key rotation (unhandled)
)

// ========== Redis Keys ==========
const (
	RedisGenkeySnapshotPrefix   = "genkey_snapshot:"   // Redis group key snapshot prefix
	RedisMetadataSnapshotPrefix = "metadata_snapshot:" // Redis group metadata snapshot prefix
	RedisMemberSnapshotPrefix   = "member_snapshot:"   // Redis group member snapshot prefix
)

// ========== Join protection ==========
const (
	// RedisJoinTicketPrefix is the join ticket issued when member/join returns pending for a no-review group;
	// key = prefix + groupID + ":" + pubkey. member/join/genkey accepts only new members holding a ticket.
	RedisJoinTicketPrefix = "gs:join:ticket:"
	// JoinTicketTTLSeconds is the validity of a join ticket. All Mosavi clients report the genkey right after they receive
	// pending; a retry after a version conflict (6407 / 6621) and a sync also completes within this time.
	JoinTicketTTLSeconds int64 = 1800

	// RedisJoinRatePubkeyPrefix / RedisJoinRateIPPrefix are the sets of distinct groups a subject tried to join in one hour;
	// key = prefix + subject + ":" + hour index
	RedisJoinRatePubkeyPrefix = "gs:join:rate:pk:"
	RedisJoinRateIPPrefix     = "gs:join:rate:ip:"
	// JoinRateWindowSeconds is the counting window (bucketed by whole hours)
	JoinRateWindowSeconds int64 = 3600
	// DefaultJoinRatePerPubkeyHourly is the maximum number of distinct groups one pubkey may try to join per hour
	// (when Basic.JoinRateLimitPerPubkeyHourly is not configured)
	DefaultJoinRatePerPubkeyHourly = 10

	// Invite rate limit (member/invite and the sharer of member/join for no-review groups; the group owner / admins are not limited).
	// key = prefix + subject + ":" + hour index; the value is a set (a repeated element does not count again).
	// RedisInviteRateInviterGroupsPrefix: distinct groups an inviter (operator of member/invite) is involved in
	RedisInviteRateInviterGroupsPrefix = "gs:invite:rate:inviter:grp:"
	// RedisInviteRateSharerGroupsPrefix: distinct groups in which the invitation of a sharer was used by member/join of a
	// no-review group (separate from the inviter count, so that joins through a shared invitation cannot block the
	// sharer's own member/invite calls)
	RedisInviteRateSharerGroupsPrefix = "gs:invite:rate:sharer:grp:"
	// RedisInviteRateInviterInviteesPrefix: "group:invitee" pairs an inviter added through member/invite
	RedisInviteRateInviterInviteesPrefix = "gs:invite:rate:inviter:inv:"
	// RedisInviteRateInviteeGroupsPrefix: distinct groups an invitee was added to through member/invite
	RedisInviteRateInviteeGroupsPrefix = "gs:invite:rate:invitee:grp:"
	// DefaultInviteRateGroupsPerInviterHourly: distinct groups one regular member is involved in per hour as inviter, and
	// separately as sharer
	DefaultInviteRateGroupsPerInviterHourly = 10
	// DefaultInviteRateInviteesPerInviterHourly: people one regular member adds through member/invite per hour
	DefaultInviteRateInviteesPerInviterHourly = 50
	// DefaultInviteRateGroupsPerInviteeHourly: distinct groups one pubkey is added to through member/invite per hour
	DefaultInviteRateGroupsPerInviteeHourly = 10

	// RedisCreateRateCreatorGroupsPrefix: distinct groups a pubkey created (POST /v1/groups/create) in one hour
	RedisCreateRateCreatorGroupsPrefix = "gs:create:rate:creator:"
	// DefaultCreateRateGroupsPerCreatorHourly: groups one pubkey may create per hour
	DefaultCreateRateGroupsPerCreatorHourly = 20
	// DefaultCreateMaxInitialMembers: members (creator included) one create may list. The Mosavi apps let the creator pick
	// at most 50 people per batch (remote config batch_member_max_count); the rest join through member/add / invitations.
	DefaultCreateMaxInitialMembers = 200
)

// Request size limits (Basic.MaxRequestBodyBytes, Basic.MaxSyncGroupListItems, Basic.MaxUpgradeGroupListItems)
const (
	// DefaultMaxRequestBodyBytes is the largest request body accepted (16 MiB). It covers everything the other limits
	// allow (3000 members with their keys plus 10 events of up to 1 MiB each, encrypted); the apps send far less.
	DefaultMaxRequestBodyBytes int64 = 16 << 20
	// DefaultMaxSyncGroupListItems is the longest groupList of genkey/list, metadata/list and member/list: the apps list
	// every group they hold a key for, including groups they have left
	DefaultMaxSyncGroupListItems = 10000
	// DefaultMaxUpgradeGroupListItems is the longest groupList of upgrade: the apps build it from latestGenkey/list,
	// which also returns groups the caller has left (those items fail, the others are upgraded)
	DefaultMaxUpgradeGroupListItems = 10000
)

// Check of the client-supplied eventList (Basic.EventListCheckMode / environment variable GROUP_EVENTLIST_CHECK_MODE)
const (
	// EventListCheckOff: no check
	EventListCheckOff = "off"
	// EventListCheckReport: check, log a warning for every rejected event, but store and broadcast as before
	EventListCheckReport = "report"
	// EventListCheckEnforce: check, reject the whole request (6400) when one event fails; nothing is stored or broadcast (default)
	EventListCheckEnforce = "enforce"

	// EventListMaxCount is the maximum number of events in one request (the clients send 0 to 2)
	EventListMaxCount = 10
	// EventListMaxEventBytes is the maximum size of one event JSON
	EventListMaxEventBytes = 1 << 20
	// EventListKindGiftWrap is the only kind allowed in eventList: a gift wrap (NIP-59) addressed to a group key
	EventListKindGiftWrap = 1059
)

// RedisSnapshotPrefixList is the Redis snapshot prefix list, used to process the different snapshot types in batch
var RedisSnapshotPrefixList = []string{
	RedisGenkeySnapshotPrefix,
	RedisMetadataSnapshotPrefix,
	RedisMemberSnapshotPrefix,
}

// ========== Batch Types ==========
const (
	BatchTypeSmall = "small" // batch type: small batch (several groups merged)
	BatchTypeLarge = "large" // batch type: large batch (a single group, paged)
)

// ========== TTL Settings ==========
const (
	GenkeySnapshotTTL = 5 * 60 // group key snapshot cache time: 5 minutes (in seconds)
)

// ========== Pagination Settings ==========
const (
	GenkeyPageSize              = 20  // group key page size
	GenkeyMaxPageIndex          = 999 // maximum page index
	GenkeyMaxGroupsPerBatch     = 20  // number of groups processed per batch in concurrent queries
	GenkeyHighPageThreshold     = 50  // high page threshold; concurrent queries are considered above this value
	GenkeyDynamicBatchThreshold = 100 // dynamic batching threshold; dynamic batching is used when the total number of genkeys exceeds it
	GenkeyDynamicBatchSize      = 50  // target number of genkeys per batch when using dynamic batching

	// Incremental query batch size settings
	GenkeyIncrementalMinBatchSize = 100 // minimum batch size of incremental queries
	GenkeyIncrementalMaxBatchSize = 200 // maximum batch size of incremental queries

	// Member incremental query batch size settings (members change less often than genkeys, so larger batches can be used)
	MemberIncrementalMinBatchSize = 200 // minimum batch size of member incremental queries
	MemberIncrementalMaxBatchSize = 500 // maximum batch size of member incremental queries
)

// ========== Group Limits ==========
const (
	// Group member limits
	GroupMemberLimit     = 3000 // member limit of a single group (including owner and admins)
	GroupAdminLimit      = 3    // admin limit of a single group (excluding the owner)
	GroupOwnerCount      = 1    // each group has exactly one owner
	GroupMinMemberCount  = 2    // minimum number of group members (members required at creation, including the creator)
	GroupMaxPendingJoins = 100  // maximum number of pending join requests of a single group

	// User limits
	UserMaxGroupCount      = 5000 // maximum number of groups a single user can join
	UserMaxOwnedGroupCount = 5000 // default maximum number of groups a single user can own (create / accept a transfer); Basic.MaxOwnedGroupsPerPubkey overrides it
	UserMaxAdminGroupCount = 200  // maximum number of groups a single user can be admin of
	UserMaxPendingRequests = 50   // maximum number of join requests a single user can have pending at the same time

	// Group name and description limits
	GroupNameMaxLength        = 100  // maximum group name length (characters)
	GroupNoticeMaxLength      = 1000 // maximum group notice length (characters)
	GroupMemberAliasMaxLength = 50   // maximum group member alias length (characters)

	// Batch operation limits
	GroupBatchAddMemberLimit    = GroupMemberLimit // maximum number when adding members in batch
	GroupBatchRemoveMemberLimit = GroupMemberLimit // maximum number when removing members in batch
	GroupBatchAddAdminLimit     = GroupAdminLimit  // maximum number when adding admins in batch
	GroupBatchRemoveAdminLimit  = GroupAdminLimit  // maximum number when removing admins in batch
)

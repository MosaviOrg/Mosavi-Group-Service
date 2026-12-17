package constants

// ========== Role definitions ==========
const (
	RoleAdmin = 1 // admin
	RoleOwner = 2 // owner

	RoleAdminName    = "Admin"  // admin
	RoleOwnerName    = "Owner"  // owner
	RoleMemberName   = "Member" // member
	RoleAdminNameEn  = "admin"  // admin
	RoleOwnerNameEn  = "owner"  // owner
	RoleMemberNameEn = "member" // member
)

// ========== Transfer status ==========
const (
	TransferStatusPending  = "pending"
	TransferStatusAccepted = "accepted"
	TransferStatusRejected = "rejected"
	TransferStatusCanceled = "canceled"
	TransferStatusExpired  = "expired"
)

// ========== Join request status ==========
const (
	JoinRequestStatusPending  = "pending"
	JoinRequestStatusApproved = "approved"
	JoinRequestStatusRejected = "rejected"
	JoinRequestStatusCanceled = "canceled"
)

// ========== Change Log Actions ==========
const (
	ChangeTypeMember   = "member"   // change log action: member change
	ChangeTypeGenkey   = "genkey"   // change log action: genkey change
	ChangeTypeMetadata = "metadata" // change log action: metadata change
)

// ========== Decryption types ==========
const (
	DecryptTypeNormal = 0 // a regular member decrypts with their own private key
	DecryptTypeClient = 1 // decrypt with the client key
)

// ========== Table names ==========
const (
	TableNameGroups                  = "groups"
	TableNameGroupChangeLog          = "group_change_log"
	TableNameGroupMembers            = "group_members"
	TableNameGroupOwnerTransfers     = "group_owner_transfers"
	TableNameGroupOwnerHistory       = "group_owner_history"
	TableNameRoleDefs                = "role_defs"
	TableNameGroupRoles              = "group_roles"
	TableNameGroupGenKeys            = "group_gen_keys"
	TableNameGroupClientGenKeys      = "group_client_gen_keys"
	TableNameGroupMetadataHistory    = "group_metadata_history"
	TableNameGroupMetadataEventIndex = "group_metadata_event_index"
	TableNameGroupJoinRequests       = "group_join_requests"
	TableNameGroupNotices            = "group_notices"
	TableNameGroupNoticeReadStatuses = "group_notice_read_status"
	TableNameGroupDecryptionErrors   = "group_decryption_errors" // group decryption error record table
)

// ========== View names ==========
const (
	ViewNameGroupCurrentMembers = "v_group_current_members" // current active members view
	ViewNameUserLeftGroups      = "v_user_left_groups"      // groups the user has left view
)

// ========== Index names ==========
const (
	IndexNameClientGenkey = "idx_client_genkey" // unique index of the group_client_gen_keys table
)

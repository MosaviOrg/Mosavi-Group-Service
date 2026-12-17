package constants

// ========== HTTP Routes ==========
const (
	// API Prefixes
	APIV1Prefix         = "/v1"
	APIV2Prefix         = "/v2"
	InternalAPIV1Prefix = "/internal/v1"

	// Health Check
	HealthCheckPath = "/health"
	HealthCheckOK   = "ok"

	// RootPath
	RouteGroupRootPathGroup = "groups"

	// SubPath
	RouteGroupRootSubPathCreate                = "/create"
	RouteGroupRootSubPathUpdateMetadata        = "/:group_id/metadata/update"
	RouteGroupRootSubPathAdminRemove           = "/:group_id/admin/remove"
	RouteGroupRootSubPathAdminAdd              = "/:group_id/admin/add"
	RouteGroupRootSubPathMemberAdd             = "/:group_id/member/add"
	RouteGroupRootSubPathMemberRemove          = "/:group_id/member/remove"
	RouteGroupRootSubPathMemberInvite          = "/:group_id/member/invite"
	RouteGroupRootSubPathMemberJoin            = "/:group_id/member/join"
	RouteGroupRootSubPathMemberJoinGenkey      = "/:group_id/member/join/genkey"
	RouteGroupRootSubPathUpgrade               = "/upgrade"
	RouteGroupRootSubPathGenkeyList            = "/genkey/list"             // get group key list
	RouteGroupRootSubPathLatestGenkeyList      = "/latestGenkey/list"       // get the latest GenKey of the user's non-upgraded groups
	RouteGroupRootSubPathGenkeyUpdate          = "/:group_id/genkey/update" // group owner / admin gets the latest genkey
	RouteGroupRootSubPathMetadataList          = "/metadata/list"           // get group metadata list
	RouteGroupRootSubPathGroupMemberList       = "/member/list"             // get group member list
	RouteGroupRootSubPathGroupSync             = "/:group_id/sync"          // sync single-group data when versions do not match
	RouteGroupRootSubPathJoinRequests          = "/:group_id/joinRequests"
	RouteGroupRootSubPathJoinRequestsHandle    = "/:group_id/joinRequests/handle"
	RouteGroupRootSubPathMemberQuit            = "/:group_id/member/quit"
	RouteGroupRootSubPathMemberAlias           = "/:group_id/member/alias"           // change own nickname
	RouteGroupRootSubPathDisband               = "/:group_id/disband"                // disband group
	RouteGroupRootSubPathOwnerTransferReq      = "/:group_id/owner/change"           // group transfer request
	RouteGroupRootSubPathOwnerTransferHandle   = "/:group_id/owner/change/:apply_id" // transferee handles the transfer
	RouteGroupRootSubPathDecryptionErrorReport = "/decryption/error/report"          // decryption error report
	RouteGroupRootSubPathGetGroupNotices       = "/notices"                          // get group notice list
	RouteGroupRootSubPathRemoveGroupNotices    = "/removeNotices"                    // delete / clear the group notice list

	// Internal Cron Routes
	RouteCronOwnerTransferExpire = "/cron/owner-transfer-expire" // scan for expired group owner transfers (triggered by an external scheduler)

	// Internal Service-to-Service Routes (between services in the same VPC, no pubkey / version validation)
	// /:group_id/members uses a path param, consistent with owner-change above
	RouteInternalGroupMembers = "/:group_id/members" // get the pubkey list of active group members (for internal consumers such as a push server)

	// Path Params
	ParamGroupID = "group_id" // path parameter: group ID
	ParamApplyID = "apply_id" // path parameter: request ID
)

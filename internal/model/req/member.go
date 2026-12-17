package req

// GroupMemberVersion is the group member version information (used for data synchronization)
type GroupMemberVersion struct {
	GroupID       string                      `json:"groupId" binding:"required" example:"group123"` // Group ID
	VersionNumber AdminOperationVersionNumber `json:"versionNumber"`
}

// GroupMemberListQueryParams are the URL query parameters of getting the group member list
type GroupMemberListQueryParams struct {
	RequestID string  `form:"requestId" binding:"required" example:"xxx-aaa-yyy"` // Request ID
	Index     *string `form:"index" example:""`                                   // Pagination index (optional, used for subsequent pages)
}

// GroupMemberListBodyParams are the request body parameters of getting the group member list
type GroupMemberListBodyParams struct {
	GroupList []GroupMemberVersion `json:"groupList,omitempty"` // Group list (required on the first request, may be empty when paging)
}

// PostGroupMemberListParams are the complete request parameters of getting the group member list (kept for compatibility)
type PostGroupMemberListParams struct {
	RequestID string               `json:"requestId" binding:"required" example:"xxx-aaa-yyy"` // Request ID
	Index     *string              `json:"index,omitempty" example:""`                         // Pagination index (optional, used for subsequent pages)
	GroupList []GroupMemberVersion `json:"groupList,omitempty"`                                // Group list (required on the first request)
}

// GetCurrentMembersParams are the path parameters of getting the current members of a group (for testing)
type GetCurrentMembersParams struct {
	GroupID string `uri:"group_id" binding:"required"` // Group ID
}

package req

// GroupMetadataVersion is the group metadata version information (used for data synchronization)
type GroupMetadataVersion struct {
	GroupID       string                      `json:"groupId" binding:"required" example:"group123"` // Group ID
	VersionNumber AdminOperationVersionNumber `json:"versionNumber"`                                 // Version information
}

// MetadataListQueryParams are the URL query parameters of getting the group metadata list
type MetadataListQueryParams struct {
	RequestID string  `form:"requestId" binding:"required" example:"xxx-aaa-yyy"` // Request ID
	Index     *string `form:"index" example:""`                                   // Pagination index (optional, used for subsequent pages)
}

// MetadataListBodyParams are the request body parameters of getting the group metadata list
type MetadataListBodyParams struct {
	GroupList []GroupMetadataVersion `json:"groupList,omitempty"` // Group list (required on the first request, may be empty when paging)
}

// PostMetadataListParams are the complete request parameters of getting the group metadata list (kept for compatibility)
type PostMetadataListParams struct {
	RequestID string                 `json:"requestId" binding:"required" example:"xxx-aaa-yyy"` // Request ID
	Index     *string                `json:"index,omitempty" example:""`                         // Pagination index (optional, used for subsequent pages)
	GroupList []GroupMetadataVersion `json:"groupList,omitempty"`                                // Group list (required on the first request)
}

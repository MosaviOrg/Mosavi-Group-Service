package req

// GroupGenkey is the group version information
type GroupGenkey struct {
	GroupID       string                      `json:"groupId" binding:"required" example:"group123"` // Group ID
	VersionNumber AdminOperationVersionNumber `json:"versionNumber"`
}

// GenkeyListQueryParams are the URL query parameters of getting the group key list
type GenkeyListQueryParams struct {
	RequestID string  `form:"requestId" binding:"required" example:"xxx-aaa-yyy"` // Request ID
	Index     *string `form:"index" example:""`                                   // Pagination index (optional, used for subsequent pages)
}

// GenkeyListBodyParams are the request body parameters of getting the group key list
type GenkeyListBodyParams struct {
	GroupList []GroupGenkey `json:"groupList,omitempty"` // Group list (required on the first request, may be empty when paging)
}

// PostGenkeyListParams are the complete request parameters of getting the group key list (kept for compatibility)
type PostGenkeyListParams struct {
	RequestID string        `json:"requestId" binding:"required" example:"xxx-aaa-yyy"` // Request ID
	Index     *string       `json:"index,omitempty" example:""`                         // Pagination index (optional, used for subsequent pages)
	GroupList []GroupGenkey `json:"groupList,omitempty"`                                // Group list (required on the first request)
}

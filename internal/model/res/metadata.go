package res

// MetadataListResponse is the get metadata list response
type MetadataListResponse struct {
	Index        *string                       `json:"index,omitempty"` // Index for the next request (absent when the end has been reached)
	MetadataList []PostCreateGroupResponseData `json:"metadataList"`    // Returned in descending order of update time; full pagination of the differences between versions
}

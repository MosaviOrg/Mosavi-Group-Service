package res

// GroupSyncResponseData is the single-group version difference sync response
type GroupSyncResponseData struct {
	VersionNumber VersionNumber          `json:"versionNumber"`        // Latest server version number
	GroupID       string                 `json:"groupId"`              // Group ID
	GenkeyList    *[]GenkeyItem          `json:"genkeyList,omitempty"` // Returned when the genkey version does not match
	Owner         *string                `json:"owner,omitempty"`      // Returned when the metadata version does not match
	Metadata      *GroupMetadataResponse `json:"metadata,omitempty"`   // Returned when the metadata version does not match
	AdminList     *[]string              `json:"adminList,omitempty"`  // Returned when the metadata version does not match
	MemberList    *[]MemberGenkeyItem    `json:"memberList,omitempty"` // Returned when the member version does not match
}

package res

// PostGenkeyUpdateResponseData is the Genkey update response data (does not include memberList)
type PostGenkeyUpdateResponseData struct {
	VersionNumber VersionNumber         `json:"versionNumber"` // Version information
	GroupID       string                `json:"groupId"`       // Group ID
	Owner         string                `json:"owner"`         // Group owner public key
	Metadata      GroupMetadataResponse `json:"metadata"`      // Metadata information
	Genkey        *GenkeyResponse       `json:"genkey"`        // Encrypted key information
}

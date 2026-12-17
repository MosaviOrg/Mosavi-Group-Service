package req

// GroupSyncVersionNumber is the version number in a single-group sync request
type GroupSyncVersionNumber struct {
	MemberVer   *int64 `json:"memberVer" binding:"required,gte=0"`   // Member version, 0 is allowed (meaning full sync)
	GenkeyVer   *int64 `json:"genkeyVer" binding:"required,gte=0"`   // Group key version
	MetadataVer *int64 `json:"metadataVer" binding:"required,gte=0"` // Metadata version
}

// GetMemberVer gets the member version (nil safe)
func (v GroupSyncVersionNumber) GetMemberVer() int64 {
	if v.MemberVer == nil {
		return 0
	}
	return *v.MemberVer
}

// GetGenkeyVer gets the group key version (nil safe)
func (v GroupSyncVersionNumber) GetGenkeyVer() int64 {
	if v.GenkeyVer == nil {
		return 0
	}
	return *v.GenkeyVer
}

// GetMetadataVer gets the metadata version (nil safe)
func (v GroupSyncVersionNumber) GetMetadataVer() int64 {
	if v.MetadataVer == nil {
		return 0
	}
	return *v.MetadataVer
}

// PostGroupSyncParams are the single-group version difference sync parameters
type PostGroupSyncParams struct {
	VersionNumber GroupSyncVersionNumber `json:"versionNumber" binding:"required"` // Client current version number
}

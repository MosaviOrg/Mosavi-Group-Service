package req

// PostGenkeyUpdateParams are the Genkey update request parameters
type PostGenkeyUpdateParams struct {
	VersionNumber    GenkeyUpdateVersionNumber  `json:"versionNumber" binding:"required"`    // Version information
	GenPubkey        string                     `json:"genPubkey" binding:"required"`        // Generated public key
	MemberGenkeyList []GenkeyUpdateMemberGenkey `json:"memberGenkeyList" binding:"required"` // Member genkey list (no action field)
	Metadata         GenkeyUpdateMetadata       `json:"metadata" binding:"required"`         // Metadata information
	EventList        []string                   `json:"eventList"`                           // Nostr event list
}

// GenkeyUpdateVersionNumber is the version number information
type GenkeyUpdateVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"3"`   // Member version number
	GenkeyVer   int64 `json:"genkeyVer" example:"3"`   // Generated key version number
	MetadataVer int64 `json:"metadataVer" example:"3"` // Metadata version number
}

// GenkeyUpdateMemberGenkey is a member genkey (no action field)
type GenkeyUpdateMemberGenkey struct {
	Pubkey       string `json:"pubkey" binding:"required" example:"14d0b912a897cf015b02fe6c3c3d76355e7bf0299e2f98478fd806ec24b98b6f"` // Member public key
	EncryptedKey string `json:"encryptedKey" binding:"required" example:"slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6..."`        // Encryption key
}

// GenkeyUpdateMetadata is the metadata information
type GenkeyUpdateMetadata struct {
	EncryptedMetadata            [][]string     `json:"encryptedMetadata" binding:"required"`                        // Encrypted metadata (two-dimensional array)
	MetadataEncryptPubkey        string         `json:"metadataEncryptPubkey" binding:"required"`                    // Metadata encryption public key
	EncryptedGenkeyWithClientKey string         `json:"encryptedGenkeyWithClientKey" binding:"omitempty" example:""` // Generated key encrypted with the client key
	BurnAfterRead                *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"`                           // Burn-after-reading configuration
}

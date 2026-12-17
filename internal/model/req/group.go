package req

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// EncryptedKey is the encrypted key information
type EncryptedKey struct {
	Pubkey       string `json:"pubkey" binding:"required" example:"14d0b912a897cf015b02fe6c3c3d76355e7bf0299e2f98478fd806ec24b98b6f"`                                                                                                                       // member public key
	EncryptedKey string `json:"encryptedKey" binding:"required" example:"slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA="` // encrypted key
	Action       string `json:"action"  binding:"omitempty" example:"add"`
}

// GroupMetadata is the group metadata
type GroupMetadata struct {
	Name                         string         `json:"name" binding:"required" example:"Biggest group ever ☺️🙃😘🥰😍😌"`                                                                                                                                                                                                                     // Group name
	Picture                      string         `json:"picture" binding:"omitempty" example:"https://example.com/api/v1/download/3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0/da6fd9ac4a00ab7531c4088e67637b1393b3a83c70a20748cb255ee33b76f6b1/fca483a8f7c3eb0e6345f14e516782a1668615da3ab491ab4db46e6382fe8423.PNG"` // Group picture URL
	Notice                       string         `json:"notice" binding:"omitempty" example:""`                                                                                                                                                                                                                                            // notice
	BurnAfterRead                *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"`                                                                                                                                                                                                                                                // Burn-after-reading configuration
	RequireReview                bool           `json:"requireReview" binding:"omitempty" example:"false"`                                                                                                                                                                                                                                // Whether review is required
	EncryptedGenkeyWithClientKey string         `json:"encryptedGenkeyWithClientKey" binding:"omitempty" validate:"require_key_when_no_review,no_key_when_review" example:""`                                                                                                                                                             // Generated key encrypted with the client key
	MetadataEncryptPubkey        string         `json:"metadataEncryptPubkey" binding:"omitempty" example:"d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c"`                                                                                                                                                             // Public key used to encrypt the metadata
}

// GroupUpgradeMetadata is the group upgrade metadata
type GroupUpgradeMetadata struct {
	Name                  string         `json:"name" binding:"required"`                  // Group name (encrypted)
	Picture               string         `json:"picture" binding:"omitempty"`              // Group picture (encrypted)
	Notice                string         `json:"notice" binding:"omitempty"`               // Group notice (encrypted)
	BurnAfterRead         *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"`        // Burn-after-reading configuration
	RequireReview         *bool          `json:"requireReview" binding:"required"`         // Whether review is required
	MetadataEncryptPubkey string         `json:"metadataEncryptPubkey" binding:"required"` // Metadata encryption public key
	IsDisbanded           *bool          `json:"isDisbanded" binding:"required"`
	CreatedAt             int64          `json:"createdAt" binding:"omitempty"` // Creation time (second timestamp)
}

// GroupUpgradeItem is a group upgrade item
type GroupUpgradeItem struct {
	GroupID   string               `json:"groupId" binding:"required"` // Group ID
	Seed      string               `json:"seed" binding:"required"`    // Group seed
	Metadata  GroupUpgradeMetadata `json:"metadata" binding:"required"`
	GenkeyVer int64                `json:"genkeyVer" binding:"required"`
}

// PostGroupUpgradeParams are the group upgrade request parameters
type PostGroupUpgradeParams struct {
	GroupList []GroupUpgradeItem `json:"groupList" binding:"required"`
}

// MemberOperationMetadata is the member operation metadata (same structure as the response body)
type MemberOperationMetadata struct {
	EncryptedMetadata            [][]string     `json:"encryptedMetadata" binding:"required"`     // Encrypted metadata (two-dimensional array: [[key, value], ...])
	MetadataEncryptPubkey        string         `json:"metadataEncryptPubkey" binding:"required"` // Public key used to encrypt the metadata
	EncryptedGenkeyWithClientKey string         `json:"encryptedGenkeyWithClientKey"`             // Generated key encrypted with the client key
	BurnAfterRead                *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"`        // Burn-after-reading configuration
}

// PostCreateGroupParams are the create group request parameters
type PostCreateGroupParams struct {
	Seed             string         `json:"seed" binding:"required" example:"pm70h9j8cyymnil9veo9pmubsdxd6b08e7o6ne5aiuuk29bj1x9c7r0trgx8wh70"`      // Seed key
	GenPubkey        string         `json:"genPubkey" binding:"required" example:"d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c"` // Generated public key
	MemberGenkeyList []EncryptedKey `json:"memberGenkeyList" binding:"required"`                                                                     // Member generated key list
	Metadata         GroupMetadata  `json:"metadata" binding:"required"`                                                                             // Group metadata
	EventList        []string       `json:"eventList" binding:"required"`                                                                            // Event list
}

// BurnAfterRead is the burn-after-reading configuration
type BurnAfterRead struct {
	Type int   `json:"type" example:"0"`   // Type: 0=disabled, 1=enabled
	TTL  int64 `json:"ttl" example:"3600"` // Time to live (seconds)
}

// UpdateMetadataVersionNumber is the version number information of the update metadata request
type UpdateMetadataVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenKeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version number, used to determine whether the app has the latest metadata (0 is a valid initial value, so required cannot be used)
}

// PostUpdateMetadataParams are the update group metadata request parameters
type PostUpdateMetadataParams struct {
	VersionNumber                UpdateMetadataVersionNumber `json:"versionNumber" binding:"required"`                                                                                          // Version information
	Name                         *string                     `json:"name" example:"New Group Name"`                                                                                             // Encrypted group name (optional)
	Picture                      *string                     `json:"picture" example:"https://example.com/new-avatar.png"`                                                                      // Encrypted group picture URL (optional)
	Notice                       *string                     `json:"notice" example:"jsonString"`                                                                                               // Encrypted group notice (optional)
	MetadataEncryptPubkey        *string                     `json:"metadataEncryptPubkey" binding:"required,min=2" example:"d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c"` // Current generation public key of the group (public key of the genKey used to encrypt the encrypted metadata fields)
	BurnAfterRead                *BurnAfterRead              `json:"burnAfterRead"`                                                                                                             // Burn-after-reading configuration (optional)
	EventList                    []string                    `json:"eventList" binding:"required"`                                                                                              // Event list
	RequireReview                *bool                       `json:"requireReview"`                                                                                                             // Review switch (optional, the old value is kept when omitted)
	EncryptedGenKeyWithClientKey *string                     `json:"encryptedGenkeyWithClientKey"`                                                                                              // genKey encrypted with the group owner / admin private key and the client public key (required when review is disabled)
}

// AdminOperationVersionNumber is the admin operation version number
type AdminOperationVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// PostAdminOperationParams are the add / remove admin request parameters
type PostAdminOperationParams struct {
	VersionNumber AdminOperationVersionNumber `json:"versionNumber" binding:"required"` // Version information
	AdminList     []string                    `json:"adminList" binding:"required"`     // Admin list
	EventList     []string                    `json:"eventList" binding:"required"`     // Event list
}

// MemberOperationVersionNumber is the member operation version number
type MemberOperationVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// PostMemberOperationParams are the add / remove member request parameters
type PostMemberOperationParams struct {
	VersionNumber    MemberOperationVersionNumber `json:"versionNumber" binding:"required"`    // Version information
	GenPubkey        string                       `json:"genPubkey" binding:"required"`        // Generated public key
	MemberGenkeyList []EncryptedKey               `json:"memberGenkeyList" binding:"required"` // Member generated key list
	Metadata         MemberOperationMetadata      `json:"metadata" binding:"required"`         // Group metadata (two-dimensional array format)
	EventList        []string                     `json:"eventList" binding:"required"`        // Event list
}

// PostMemberInviteNoReviewParams are the invite members without review request parameters
type PostMemberInviteNoReviewParams struct {
	VersionNumber     MemberOperationVersionNumber `json:"versionNumber" binding:"required"`     // Version information
	GenPubkey         string                       `json:"genPubkey" binding:"required"`         // Inviter public key
	InviteeGenkeyList []MemberGenkey               `json:"inviteeGenkeyList" binding:"required"` // Encrypted key list of the invited members
	EventList         []string                     `json:"eventList" binding:"required"`         // Event list
}

// MemberQuitVersionNumber is the member leave version number
type MemberQuitVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// MemberQuitMetadata is the metadata used when an admin leaves the group
type MemberQuitMetadata struct {
	EncryptedMetadata            [][]string     `json:"encryptedMetadata" binding:"required"`      // Encrypted metadata (two-dimensional array: [[key, value], ...])
	MetadataEncryptPubkey        string         `json:"metadataEncryptPubkey" binding:"omitempty"` // Metadata encryption public key
	EncryptedGenkeyWithClientKey string         `json:"encryptedGenkeyWithClientKey" binding:"omitempty"`
	BurnAfterRead                *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"` // Burn-after-reading configuration
}

// PostMemberQuitParams are the member leave request parameters
type PostMemberQuitParams struct {
	VersionNumber    MemberQuitVersionNumber `json:"versionNumber" binding:"required"` // Version information
	EventList        []string                `json:"eventList" binding:"required"`     // Event list
	GenPubkey        string                  `json:"genPubkey" binding:"omitempty"`    // Generated public key (admin leaving the group)
	MemberGenkeyList []MemberGenkey          `json:"memberGenkeyList" binding:"omitempty"`
	Metadata         *MemberQuitMetadata     `json:"metadata" binding:"omitempty"` // Required when an admin leaves the group
}

type MemberGenkey struct {
	EncryptedKey string `json:"encryptedKey" binding:"required"` // Encrypted group key ciphertext
	Pubkey       string `json:"pubkey" binding:"required"`
}

// PostMemberJoinParams are the outsider join request parameters
type PostMemberJoinParams struct {
	SharedPubkey string `json:"sharedPubkey" binding:"omitempty"` // Sharer public key (join by QR code)
	CreatedAt    int64  `json:"createdAt" binding:"omitempty"`    // Creation time (seconds, join by QR code)
	Sig          string `json:"sig" binding:"omitempty"`          // Sharer signature (join by QR code)
	Version      string `json:"version" binding:"omitempty"`      // Client version number
}

// PostMemberJoinGenkeyParams are the outsider report genkey request parameters
type PostMemberJoinGenkeyParams struct {
	VersionNumber MemberOperationVersionNumber `json:"versionNumber" binding:"required"` // Version information
	GenPubkey     string                       `json:"genPubkey" binding:"required"`
	MemberGenkey  MemberGenkey                 `json:"memberGenkey" binding:"required"` // genkey information
	EventList     []string                     `json:"eventList" binding:"required"`    // Event list
}

// GetJoinRequestsParams are the get join request list request parameters
type GetJoinRequestsParams struct {
	Page     int `form:"page" binding:"omitempty,min=1"`               // Page number, starting from 1, default 1
	PageSize int `form:"pageSize" binding:"omitempty,min=20,max=1000"` // Items per page, default 20, maximum 1000
}

// GetPage gets the page number, returning the default value if not set
func (p *GetJoinRequestsParams) GetPage() int {
	if p.Page <= 0 {
		return 1
	}
	return p.Page
}

// GetPageSize gets the items per page, returning the default value if not set
func (p *GetJoinRequestsParams) GetPageSize() int {
	if p.PageSize <= 0 {
		return 20
	}
	return p.PageSize
}

// MemberGenkeyItem is a member genkey item (supports the action field)
type MemberGenkeyItem struct {
	Pubkey       string `json:"pubkey" binding:"required"`       // Member public key
	EncryptedKey string `json:"encryptedKey" binding:"required"` // Encrypted key
	Action       string `json:"action" binding:"omitempty"`      // "add" means a new member
}

// OwnerTransferVersionNumber is the group owner transfer version number information
type OwnerTransferVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// PostOwnerTransferRequestParams are the group transfer request parameters
type PostOwnerTransferRequestParams struct {
	VersionNumber OwnerTransferVersionNumber `json:"versionNumber" binding:"required"`                                                                           // Version information
	TargetPubkey  string                     `json:"targetPubkey" binding:"required" example:"2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7"` // Transferee public key
	OwnerSig      string                     `json:"ownerSig" binding:"required" example:"sig"`                                                                  // Group owner signature
	CreatedAt     int64                      `json:"createdAt" binding:"required" example:"1234567890123"`                                                       // Creation time (millisecond timestamp)
}

// OwnerTransferMetadata is the group owner transfer metadata
type OwnerTransferMetadata struct {
	EncryptedMetadata            [][]string     `json:"encryptedMetadata" binding:"required"`                                                                                        // Encrypted metadata (two-dimensional array: [[key, value], ...])
	MetadataEncryptPubkey        string         `json:"metadataEncryptPubkey" binding:"required" example:"1be9ca2182e6e377a8b57854eed6846784a1866f2a6172c4ca0933ddeaff56d5"`         // Public key used to encrypt the metadata
	EncryptedGenkeyWithClientKey string         `json:"encryptedGenkeyWithClientKey" binding:"omitempty" example:"305597b7d24f88f66f2671f3f6f691470bbb69bb6b5d36c7817020fbda0b7ed7"` // Generated key encrypted with the client key
	BurnAfterRead                *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"`                                                                                           // Burn-after-reading configuration
}

// PostOwnerTransferHandleParams are the transferee's handle transfer request parameters
type PostOwnerTransferHandleParams struct {
	VersionNumber    OwnerTransferVersionNumber `json:"versionNumber" binding:"required"`                                                                         // Version information
	Action           string                     `json:"action" binding:"required,oneof=accept reject cancel" example:"accept"`                                    // Action type: accepted - accept, rejected - reject, cancel - cancel
	GenPubkey        string                     `json:"genPubkey" binding:"omitempty" example:"d618a87017da38116302134625721a72d5a6befa90d5cfde0eacf8493a698e08"` // Generated public key (required when accepted)
	MemberGenkeyList []EncryptedKey             `json:"memberGenkeyList" binding:"omitempty"`                                                                     // Member generated key list (required when accepted)
	Metadata         *OwnerTransferMetadata     `json:"metadata" binding:"omitempty"`                                                                             // Group metadata (required when accepted)
	EventList        []string                   `json:"eventList" binding:"omitempty"`                                                                            // Event list (optional)
}

// HandleJoinRequestsVersionNumber is the version number information for the group owner / admins handling join requests
type HandleJoinRequestsVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// HandleJoinRequestsMetadata is the metadata for handling join requests
type HandleJoinRequestsMetadata struct {
	EncryptedMetadata            [][]string     `json:"encryptedMetadata" binding:"required"`             // Encrypted metadata
	MetadataEncryptPubkey        string         `json:"metadataEncryptPubkey" binding:"required"`         // Public key used to encrypt the metadata
	EncryptedGenkeyWithClientKey string         `json:"encryptedGenkeyWithClientKey" binding:"omitempty"` // Generated key encrypted with the client key (conditionally required)
	BurnAfterRead                *BurnAfterRead `json:"burnAfterRead" binding:"omitempty"`                // Burn-after-reading configuration
}

// HandleJoinRequestsParams are the handle join requests request parameters
type HandleJoinRequestsParams struct {
	VersionNumber    HandleJoinRequestsVersionNumber `json:"versionNumber" binding:"required"`     // Version information
	RejectList       []string                        `json:"rejectList" binding:"omitempty"`       // List of rejected pubkeys
	GenPubkey        string                          `json:"genPubkey" binding:"omitempty"`        // Generated public key (required when approving)
	MemberGenkeyList []MemberGenkeyItem              `json:"memberGenkeyList" binding:"omitempty"` // Member generated key list (when approving, action="add" means approving the join)
	Metadata         *HandleJoinRequestsMetadata     `json:"metadata" binding:"omitempty"`         // Group metadata (required when approving)
	EventList        []string                        `json:"eventList" binding:"omitempty"`        // Event list
}

// GetAcceptList extracts the pubkey list with action="add" from MemberGenkeyList
func (p *HandleJoinRequestsParams) GetAcceptList() []string {
	var acceptList []string
	for _, item := range p.MemberGenkeyList {
		if item.Action == constants.MemberActionAdd {
			acceptList = append(acceptList, item.Pubkey)
		}
	}
	return acceptList
}

// DisbandGroupVersionNumber is the disband group version number
type DisbandGroupVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// PostDisbandGroupParams are the disband group request parameters
type PostDisbandGroupParams struct {
	VersionNumber DisbandGroupVersionNumber `json:"versionNumber" binding:"required"` // Version information
	EventList     []string                  `json:"eventList" binding:"required"`     // Event list
}

// UpdateNicknameVersionNumber is the change nickname version number
type UpdateNicknameVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version (0 is a valid initial value, so required cannot be used)
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version (0 is a valid initial value, so required cannot be used)
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version (0 is a valid initial value, so required cannot be used)
}

// PostUpdateNicknameParams are the change own nickname request parameters
type PostUpdateNicknameParams struct {
	VersionNumber UpdateNicknameVersionNumber `json:"versionNumber" binding:"required"` // Version information (required, the server does not validate the value)
	Alias         string                      `json:"alias"`                            // New nickname
}

// PostDecryptionErrorReportParams are the decryption error report request parameters
type PostDecryptionErrorReportParams struct {
	TraceID   string `json:"traceId" binding:"omitempty" example:"2f973c2b-89ab-4c2d-9768-1f07f3b665d7"`                             // Trace ID (optional)
	GroupID   string `json:"groupId" binding:"omitempty" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID (optional)
	ErrorType string `json:"type" binding:"required" example:"groupMetadata"`                                                        // Error type (groupMetadata, groupGenkey, etc.)
	ErrorData string `json:"data" binding:"required"`                                                                                // Detailed error data (JSON string)
}

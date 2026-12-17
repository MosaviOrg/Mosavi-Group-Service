package res

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/dto"

// VersionNumber is the version number information
type VersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version
	MetadataVer int64 `json:"metadataVer" example:"1"` // Metadata version
}

// BurnAfterReadResponse is the burn-after-reading configuration response
type BurnAfterReadResponse struct {
	Type int   `json:"type" example:"0"`   // Type
	TTL  int64 `json:"ttl" example:"3600"` // Time to live (seconds)
}

// RemovedMemberNotification is the push notification for removed members (concise version)
type RemovedMemberNotification struct {
	VersionNumber VersionNumber `json:"versionNumber"`
	GroupID       string        `json:"groupId" example:"8635392527527e711ca88954ef1543223763d45e5f4f1cecd30c3711f72fc854"` // Group ID
}

// GroupMetadataResponse is the group metadata response
type GroupMetadataResponse struct {
	EncryptedMetadata            [][]string             `json:"encryptedMetadata"`                                                                                // Encrypted metadata
	RequireReview                bool                   `json:"requireReview" example:"false"`                                                                    // Whether review is required
	Disbanded                    bool                   `json:"disbanded" example:"false"`                                                                        // Whether the group is disbanded
	Version                      string                 `json:"version" example:"1.7.3"`                                                                          // Minimum app version
	MetadataEncryptPubkey        string                 `json:"metadataEncryptPubkey" example:"d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c"` // Metadata encryption public key
	CreatedAt                    int64                  `json:"createdAt" example:"1766475654"`                                                                   // Creation time (second timestamp)
	BurnAfterRead                *BurnAfterReadResponse `json:"burnAfterRead,omitempty"`                                                                          // Burn-after-reading configuration
	EncryptedGenKeyWithClientKey string                 `json:"encryptedGenkeyWithClientKey,omitempty"`                                                           // genKey encrypted with the client key (returned when review is disabled)
}

// GenkeyResponse is the genkey response
type GenkeyResponse struct {
	EncryptedKey string `json:"encryptedKey" example:"slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA="` // Encrypted key
	// EncryptPubkey is the group owner's pubkey when the group is created
	EncryptPubkey string `json:"encryptPubkey" example:"3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"` // Public key used for encryption
}

// PostCreateGroupResponseData is the create group response data
type PostCreateGroupResponseData struct {
	VersionNumber VersionNumber         `json:"versionNumber"`                                                                      // Version information
	GroupID       string                `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	Owner         string                `json:"owner" example:"3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"`   // Owner
	Metadata      GroupMetadataResponse `json:"metadata"`                                                                           // Metadata
	MemberList    []dto.MemberItem      `json:"memberList,omitempty"`                                                               // Member list
	AdminList     []string              `json:"adminList"`                                                                          // Admin list
	Genkey        *GenkeyResponse       `json:"genkey,omitempty"`                                                                   // genkey
}

// UpdateMetadataVersionNumber is the version number information of the update metadata response
type UpdateMetadataVersionNumber struct {
	MemberVer   int64 `json:"memberVer" example:"1"`   // Member version
	GenkeyVer   int64 `json:"genkeyVer" example:"1"`   // Generated key version
	MetadataVer int64 `json:"metadataVer" example:"2"` // Metadata version
}

// PostUpdateMetadataResponseData is the update group metadata response data
type PostUpdateMetadataResponseData struct {
	GroupID       string                      `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	VersionNumber UpdateMetadataVersionNumber `json:"versionNumber"`                                                                      // Version information
	Metadata      GroupMetadataResponse       `json:"metadata"`                                                                           // Metadata (same format as CreateGroup)
}

// PostAdminOperationResponseData is the add / remove admin response data
type PostAdminOperationResponseData struct {
	GroupID       string        `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	VersionNumber VersionNumber `json:"versionNumber"`                                                                      // Version information
	AdminList     []string      `json:"adminList"`                                                                          // Admin list
}

// PostMemberOperationResponseData is the add / remove member response data
type PostMemberOperationResponseData struct {
	VersionNumber VersionNumber         `json:"versionNumber"`
	GroupID       string                `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	Owner         string                `json:"owner" example:"3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"`   // Owner
	Metadata      GroupMetadataResponse `json:"metadata"`                                                                           // Metadata
	AdminList     []string              `json:"adminList"`                                                                          // Admin list
	MemberList    []dto.MemberItem      `json:"memberList"`                                                                         // Member list (members that were actually processed successfully)
	Genkey        *GenkeyResponse       `json:"genkey"`                                                                             // genkey
}

// PostMemberInviteNoReviewResponseData is the invite members without review response data
type PostMemberInviteNoReviewResponseData struct {
	GroupID       string           `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	VersionNumber VersionNumber    `json:"versionNumber"`                                                                      // Version information
	MemberList    []dto.MemberItem `json:"memberList"`                                                                         // Member list (members that were actually processed successfully)
}

// PostMemberQuitResponseData is the member leave response data
type PostMemberQuitResponseData struct{}

// PostMemberJoinGenkeyResponseData is the outsider report genkey response data
type PostMemberJoinGenkeyResponseData struct {
	VersionNumber VersionNumber     `json:"versionNumber"`                                                                      // Version information
	GroupID       string            `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	Seed          string            `json:"seed" example:"pm70h9j8cyymnil9veo9pmubsdxd6b08e7o6ne5aiuuk29bj1x9c7r0trgx8wh70"`    // Seed
	Owner         string            `json:"owner" example:"3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"`   // Owner
	Metadata      dto.GroupMetadata `json:"metadata"`                                                                           // Metadata
	MemberList    []dto.MemberItem  `json:"memberList"`                                                                         // Member list
	AdminList     []string          `json:"adminList"`                                                                          // Admin list
	Genkey        *GenkeyResponse   `json:"genkey"`                                                                             // genkey
}

// PostMemberJoinResponseData is the outsider join response data
type PostMemberJoinResponseData struct {
	State string `json:"state"`

	*PostMemberJoinApiResponseDataPendingBlock
	*PostMemberJoinApiResponseDataJoinedBlock
}

// PostMemberJoinApiResponseDataPendingBlock is the data block returned when an outsider's join is pending; it contains the version information, the group ID and the genkey information to be generated
type PostMemberJoinApiResponseDataPendingBlock struct {
	VersionNumber *VersionNumber  `json:"versionNumber"`
	GroupID       string          `json:"groupId"`
	Genkey        *GenkeyResponse `json:"genkey"`
}

// PostMemberJoinApiResponseDataJoinedBlock is the outsider join response data
type PostMemberJoinApiResponseDataJoinedBlock struct {
	Owner     string                 `json:"owner"`
	Metadata  *GroupMetadataResponse `json:"metadata"`
	AdminList []string               `json:"adminList"`
}

// JoinRequestItem is a join request item
type JoinRequestItem struct {
	GroupID         string `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	ApplicantPubkey string `json:"applicantPubkey" example:"pubkey_user456"`                                           // Applicant pubkey
	SharedPubkey    string `json:"sharedPubkey" example:"pubkey_inviter789"`                                           // Sharer pubkey, reserved field
	ApplicationAt   int64  `json:"applicationAt" example:"1705680000000"`                                              // Application time (millisecond timestamp)
}

// GetJoinRequestsResponseData is the get join request list response data
type GetJoinRequestsResponseData struct {
	Page     int               `json:"page" example:"1"`       // Current page number
	PageSize int               `json:"pageSize" example:"20"`  // Items per page
	HasMore  bool              `json:"hasMore" example:"true"` // Whether there are more
	List     []JoinRequestItem `json:"list"`                   // Join request list
}

// PostGroupUpgradeResponseData is the group upgrade response data
type PostGroupUpgradeResponseData struct {
	UpgradeResult string   `json:"upgradeResult"`
	SuccessList   []string `json:"successList"`
	FailedList    []string `json:"failedList"`
}

// PostDisbandGroupResponseData is the disband group response data
type PostDisbandGroupResponseData struct {
	GroupID       string        `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	VersionNumber VersionNumber `json:"versionNumber"`                                                                      // Version information
	Owner         string        `json:"owner" example:"3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"`   // Group owner public key
	Disbanded     bool          `json:"disbanded" example:"true"`                                                           // Disband status
	DisbandedAt   int64         `json:"disbandedAt" example:"1705680000"`                                                   // Disband time (second timestamp)
}

// MemberAliasItem is a member nickname item (used by the updateAlias response)
type MemberAliasItem struct {
	SortID int64  `json:"sortId" example:"1375"`                                                             // Sort ID
	Pubkey string `json:"pubkey" example:"a3a1e540387ee5b90aacee83bec5eabe38a79bcee38ff1c83b1b82251afaae91"` // Member public key
	Alias  string `json:"alias" example:"new nickname"`                                                      // Nickname
}

// PostUpdateNicknameResponseData is the change nickname response data
type PostUpdateNicknameResponseData struct {
	GroupID       string            `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	VersionNumber VersionNumber     `json:"versionNumber"`                                                                      // Version information
	Alias         string            `json:"alias" example:"new name"`                                                           // New nickname
	MemberList    []MemberAliasItem `json:"memberList"`                                                                         // Member list
}

// PostOwnerTransferRequestResponseData is the group transfer request response data
type PostOwnerTransferRequestResponseData struct {
	GroupID       string        `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"`      // Group ID
	VersionNumber VersionNumber `json:"versionNumber"`                                                                           // Version information
	ApplyID       string        `json:"applyId" example:"b1db8bc5-cbd3-43a7-8ee4-41d3fd1d24eb"`                                  // Request ID
	TargetPubkey  string        `json:"targetPubkey" example:"2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7"` // Transferee public key
	ExpiredAt     int64         `json:"expiredAt"`
	Status        string        `json:"status" example:"pending"` // Status: pending - waiting to be handled

}

// PostOwnerTransferHandleResponseData is the transferee's handle transfer response data
type PostOwnerTransferHandleResponseData struct {
	VersionNumber VersionNumber         `json:"versionNumber"`                                                                      // Version information
	GroupID       string                `json:"groupId" example:"4c6f21493eb1d0806ad394deb156dd9ff6d257edab623aac154d4125c3eb24ca"` // Group ID
	Owner         string                `json:"owner" example:"3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0"`   // New group owner public key
	Metadata      GroupMetadataResponse `json:"metadata,omitempty"`                                                                 // Metadata
	AdminList     []string              `json:"adminList"`                                                                          // Admin list
	Genkey        *GenkeyResponse       `json:"genkey,omitempty"`                                                                   // genkey
}

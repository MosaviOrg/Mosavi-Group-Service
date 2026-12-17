package dto

// Member is the encrypted key information
type Member struct {
	Pubkey       string `json:"pubkey" binding:"required" example:"14d0b912a897cf015b02fe6c3c3d76355e7bf0299e2f98478fd806ec24b98b6f"`                                                                                                                       // member public key
	EncryptedKey string `json:"encryptedKey" binding:"required" example:"slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA="` // encrypted key
	Action       string `json:"action" example:"add"`
}

// MemberLeftInfo is the snapshot of the group metadata when a member leaves
type MemberLeftInfo struct {
	GroupID     string `json:"groupId"`
	MetadataVer int64  `json:"metadataVer"`
	GenkeyVer   int64  `json:"genkeyVer"`
	MemberVer   int64  `json:"memberVer"`
}

// GroupMemberStats is the statistics of group member changes
type GroupMemberStats struct {
	GroupID string // group ID
	Count   int64  // number of member changes
}

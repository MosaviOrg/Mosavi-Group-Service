package dto

// Message is the generic message structure (recommended)
// T can be any response data type, such as:
//   - res.PostCreateGroupResponseData
//   - res.PostMemberOperationResponseData
//   - AdminOperationData
//   - DisbandOperationData
//   - UpdateMetadataOperationData
//     and so on
type Message[T any] struct {
	Action string `json:"action"` // action type: create/update/delete/addMember/removeMember/addAdmin/removeAdmin/disband/updateMetadata/updateAlias, etc.
	Data   T      `json:"data"`   // message data (flexible type, supports any response data structure)
}

// MemberItem is a member item
type MemberItem struct {
	SortID int64  `json:"sortId" example:"1"`                                                                // Member ID (used for sorting)
	Pubkey string `json:"pubkey" example:"14d0b912a897cf015b02fe6c3c3d76355e7bf0299e2f98478fd806ec24b98b6f"` // member public key
}

// GroupMessageData is the group message data
type GroupMessageData struct {
	IsAdminQuit   *bool         `json:"isAdminQuit,omitempty"`
	LeftPubkey    *string       `json:"leftPubkey,omitempty"`
	VersionNumber VersionNumber `json:"versionNumber"` // version number information
	GroupID       string        `json:"groupId"`       // group ID
	Owner         string        `json:"owner"`         // group owner
	Seed          string        `json:"seed"`          // seed key
	Metadata      GroupMetadata `json:"metadata"`      // group metadata
	MemberList    []MemberItem  `json:"memberList"`    // member list (same structure as the response body, reuses res.MemberItem)
	AdminList     []string      `json:"adminList"`     // admin list
	Genkey        *Genkey       `json:"genkey"`        // generated key (optional)
}

// VersionNumber is the version number information
type VersionNumber struct {
	MemberVer   int64 `json:"memberVer"`   // member version
	GenkeyVer   int64 `json:"genkeyVer"`   // generated key version
	MetadataVer int64 `json:"metadataVer"` // metadata version
}

// Genkey is the generated key information
type Genkey struct {
	EncryptedKey  string `json:"encryptedKey"`  // encrypted key
	EncryptPubkey string `json:"encryptPubkey"` // encryption public key
}

// BurnAfterReadDTO is the burn-after-reading configuration
type BurnAfterReadDTO struct {
	Type int   `json:"type"` // type
	TTL  int64 `json:"ttl"`  // time to live (seconds)
}

// GroupMetadata is the group metadata
type GroupMetadata struct {
	EncryptedMetadata            [][]string        `json:"encryptedMetadata"`                      // encrypted metadata
	RequireReview                bool              `json:"requireReview"`                          // whether review is required
	Disbanded                    bool              `json:"disbanded"`                              // whether the group is disbanded
	Version                      string            `json:"version"`                                // app version
	MetadataEncryptPubkey        string            `json:"metadataEncryptPubkey"`                  // metadata encryption public key
	CreatedAt                    int64             `json:"createdAt"`                              // creation timestamp (milliseconds)
	BurnAfterRead                *BurnAfterReadDTO `json:"burnAfterRead,omitempty"`                // burn-after-reading configuration
	EncryptedGenKeyWithClientKey string            `json:"encryptedGenkeyWithClientKey,omitempty"` // genKey encrypted with the client key
}

// AdminOperationMessage is the admin operation data
type AdminOperationMessage struct {
	Action string             `json:"action"` // action type: addAdmin/removeAdmin
	Data   AdminOperationData `json:"data"`   // response data (same as the response body)
}

// AdminOperationData is the admin operation data
type AdminOperationData struct {
	VersionNumber VersionNumber `json:"versionNumber"` // version number information
	GroupID       string        `json:"groupId"`       // group ID
	AdminList     []string      `json:"adminList"`     // admin list
}

// DisbandOperationMessage is the disband group operation message
type DisbandOperationMessage struct {
	Action string               `json:"action"` // action type: disband
	Data   DisbandOperationData `json:"data"`   // response data
}

// DisbandOperationData is the disband group operation data
type DisbandOperationData struct {
	VersionNumber VersionNumber `json:"versionNumber"`
	GroupID       string        `json:"groupId"`     // group ID
	Owner         string        `json:"owner"`       // group owner public key
	Disbanded     bool          `json:"disbanded"`   // disband status
	DisbandedAt   int64         `json:"disbandedAt"` // disband time (second timestamp)
}

// ApplyInfoItem is a join request summary item
type ApplyInfoItem struct {
	LatestApplyAt int64 `json:"latestApplyAt"` // latest application time (milliseconds)
	PendingCount  int64 `json:"pendingCount"`  // number of pending requests
}

// UpdateApplyInfoMessage is the push message of the join request summary
type UpdateApplyInfoMessage struct {
	Action string                   `json:"action"` // updateApplyInfo / updateApplyInfoList
	Data   map[string]ApplyInfoItem `json:"data"`   // key=groupId
}

// MemberAliasItem is a member nickname item (used by the updateAlias message)
type MemberAliasItem struct {
	SortID int64  `json:"sortId"` // sort ID
	Pubkey string `json:"pubkey"` // member public key
	Alias  string `json:"alias"`  // nickname
}

// UpdateAliasOperationMessage is the update nickname operation message
type UpdateAliasOperationMessage struct {
	Action string                   `json:"action"` // action type: updateAlias
	Data   UpdateAliasOperationData `json:"data"`   // response data
}

// UpdateAliasOperationData is the update nickname operation data
type UpdateAliasOperationData struct {
	GroupID       string            `json:"groupId"`       // group ID
	VersionNumber VersionNumber     `json:"versionNumber"` // version number information
	MemberList    []MemberAliasItem `json:"memberList"`    // member list
}

// UpdateMetadataOperationMessage is the update metadata operation message
type UpdateMetadataOperationMessage struct {
	Action string                      `json:"action"` // action type: updateMetadata
	Data   UpdateMetadataOperationData `json:"data"`   // response data
}

// UpdateMetadataOperationData is the update metadata operation data
type UpdateMetadataOperationData struct {
	GroupID       string        `json:"groupId"`       // group ID
	VersionNumber VersionNumber `json:"versionNumber"` // version number information
	Metadata      GroupMetadata `json:"metadata"`      // metadata
}

// OwnerTransferApplyMessage is the group owner transfer request message
type OwnerTransferApplyMessage struct {
	Action string                   `json:"action"` // action type: applyOwner
	Data   []OwnerTransferApplyItem `json:"data"`   // transfer request list
}

// OwnerTransferApplyItem is a group owner transfer request item
type OwnerTransferApplyItem struct {
	GroupID      string `json:"groupId"`      // group ID
	ApplyID      string `json:"applyId"`      // request ID (the ID of the transfer request, used by the transferee to accept the transfer)
	TargetPubkey string `json:"targetPubkey"` // transferee public key
	ExpiredAt    int64  `json:"expiredAt"`    // expiry time (millisecond timestamp)
	Status       string `json:"status"`       // status: pending - waiting to be handled
}

// GroupNotificationSnapshotData is the group notification red-dot snapshot data.
type GroupNotificationSnapshotData struct {
	UnreadCount    int64 `json:"unreadCount"`    // current number of unread notices
	HasUnread      bool  `json:"hasUnread"`      // whether there are unread notices
	LatestNoticeAt int64 `json:"latestNoticeAt"` // creation time of the latest notice among the current unread ones
	SyncAt         int64 `json:"syncAt"`         // time at which the server generated the snapshot
}

// GroupNotificationMessage is the group notification red-dot snapshot message.
type GroupNotificationMessage struct {
	Action string                        `json:"action"` // action type: groupNotification
	Data   GroupNotificationSnapshotData `json:"data"`   // red-dot snapshot
}

type OwnerChangeApplyMessage struct {
	Action string      `json:"action"` // action type: applyOwner
	Data   interface{} `json:"data"`   // transfer request list
}

type QuitGroupMessageData struct {
	VersionNumber VersionNumber `json:"versionNumber"` // version number information
	IsAdminQuit   bool          `json:"isAdminQuit"`
	GroupID       string        `json:"groupId"` // group ID
	LeftPubkey    string        `json:"leftPubkey"`
	AdminList     []string      `json:"adminList"` // admin list
	Metadata      GroupMetadata `json:"metadata"`  // group metadata
	Genkey        *Genkey       `json:"genkey"`    // generated key (optional)
}

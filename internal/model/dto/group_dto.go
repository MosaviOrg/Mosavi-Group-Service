package dto

// CreateGroupDTO is the data passed internally when creating a group
type CreateGroupDTO struct {
	GroupID       string   // group ID
	FounderPubkey string   // creator public key
	AdminListStr  string   // admin list as a JSON string
	AdminList     []string // admin list JSON
	MemberVer     int64    // member version (same as the DB field name)
	GenkeyVer     int64    // generated key version (same as the DB field name)
	MetadataVer   int64    // metadata version
	MinAppVersion string   // admin list as a JSON string
}

// AcceptJoinRequestDTO is the data passed internally when handling a join request
type AcceptJoinRequestDTO struct {
	GroupID     string   // group ID
	OwnerPubkey string   // group owner public key
	AdminList   []string // admin list
	MemberVer   int64    // member version
	GenkeyVer   int64    // generated key version
	MetadataVer int64    // metadata version
}

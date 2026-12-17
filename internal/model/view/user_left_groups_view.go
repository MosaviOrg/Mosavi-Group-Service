package view

import "gorm.io/datatypes"

// VUserLeftGroups VIEW: v_user_left_groups
// View of the groups a user has left, used to query the groups the user has left and not rejoined
// Logic: find the last leave record that has no rejoin after it
type VUserLeftGroups struct {
	// GroupID is the group ID, one of the primary keys
	GroupID string `gorm:"column:group_id;primaryKey"`
	// MemberPubkey is the member public key, one of the primary keys
	MemberPubkey string `gorm:"column:member_pubkey;primaryKey"`
	// LeftVer is the version number at the time of leaving, i.e. the version of the last leave operation
	LeftVer int64 `gorm:"column:left_ver"`
	// LeftAt is the leave timestamp, i.e. the time of the last leave operation
	LeftAt int64 `gorm:"column:left_at"`
	// LeftInfo is the snapshot (JSON) of the group information at the time of leaving, containing groupId and metadataVer
	LeftInfo datatypes.JSON `gorm:"column:left_info"`
}

// TableName specifies the view name as the table name
func (VUserLeftGroups) TableName() string {
	return "v_user_left_groups"
}

package gorm

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"gorm.io/datatypes"
)

// GroupMember is the group member table
// Note: the same member may have several records in the same group, used to record the join / leave history of the member
// join_ver and left_ver store the value of groups.member_ver at the time of the operation
type GroupMember struct {
	ID           uint           `gorm:"primaryKey;autoIncrement" json:"id"`                                                          // primary key id, auto increment
	GroupID      string         `gorm:"column:group_id;type:varchar(255);not null;index:idx_group_member" json:"group_id"`           // group ID (normal index, duplicates allowed)
	MemberPubkey string         `gorm:"column:member_pubkey;type:varchar(255);not null;index:idx_group_member" json:"member_pubkey"` // member public key (normal index, duplicates allowed)
	JoinVer      int64          `gorm:"column:join_ver;type:bigint;not null" json:"join_ver"`                                        // value of groups.member_ver when joining
	LeftVer      *int64         `gorm:"column:left_ver;type:bigint" json:"left_ver"`                                                 // value of groups.member_ver when leaving (null means still in the group)
	JoinedAt     int64          `gorm:"column:joined_at;type:bigint;not null" json:"joined_at"`                                      // join time (millisecond timestamp)
	LeftAt       *int64         `gorm:"column:left_at;type:bigint" json:"left_at"`                                                   // leave time (millisecond timestamp, null means still in the group)
	LeftInfo     datatypes.JSON `gorm:"column:left_info;type:jsonb" json:"left_info"`                                                // leave-related information (JSON, records the reason, operator, remarks, etc. of leaving; may be null meaning no extra information)
	Alias        *string        `gorm:"column:alias;type:varchar(255)" json:"alias"`                                                 // member alias / nickname

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
	UpdatedAt  int64 `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`   // millisecond timestamp
}

// TableName specifies the table name
func (GroupMember) TableName() string {
	return constants.TableNameGroupMembers
}

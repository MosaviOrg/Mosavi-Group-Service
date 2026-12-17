package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// RoleDef is the role definition table
type RoleDef struct {
	ID       uint   `gorm:"primaryKey;autoIncrement" json:"id"`                          // primary key id, auto increment
	RoleID   int    `gorm:"column:role_id;type:int;uniqueIndex" json:"role_id"`          // role ID
	RoleName string `gorm:"column:role_name;type:varchar(50);not null" json:"role_name"` // role name
	Priority int    `gorm:"column:priority;type:int;not null" json:"priority"`           // priority
}

// TableName specifies the table name
func (RoleDef) TableName() string {
	return constants.TableNameRoleDefs
}

// GroupRole is the group role table
type GroupRole struct {
	ID           uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                                              // primary key id, auto increment
	GroupID      string `gorm:"column:group_id;type:varchar(255);not null;uniqueIndex:idx_group_role" json:"group_id"`           // group ID
	MemberPubkey string `gorm:"column:member_pubkey;type:varchar(255);not null;uniqueIndex:idx_group_role" json:"member_pubkey"` // member public key
	RoleID       int    `gorm:"column:role_id;type:int;not null;index" json:"role_id"`                                           // role ID (1=admin, 2=owner)

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
	UpdatedAt  int64 `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`   // millisecond timestamp
}

// TableName specifies the table name
func (GroupRole) TableName() string {
	return constants.TableNameGroupRoles
}

package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupOwnerHistory is the group owner history table
type GroupOwnerHistory struct {
	ID                uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                                             // primary key id, auto increment
	GroupID           string `gorm:"column:group_id;type:varchar(255);not null;uniqueIndex:idx_group_owner_history" json:"group_id"` // group ID
	Ver               int64  `gorm:"column:ver;type:bigint;not null;uniqueIndex:idx_group_owner_history" json:"ver"`                 // version number
	OwnerPubkey       string `gorm:"column:owner_pubkey;type:varchar(255);not null" json:"owner_pubkey"`                             // owner public key
	ChangedFromPubkey string `gorm:"column:changed_from_pubkey;type:varchar(255)" json:"changed_from_pubkey"`                        // the owner it was changed from
	TraceID           string `gorm:"column:trace_id;type:varchar(255);not null" json:"trace_id"`                                     // associated change ID (trace_id UUID)

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
}

// TableName specifies the table name
func (GroupOwnerHistory) TableName() string {
	return constants.TableNameGroupOwnerHistory
}

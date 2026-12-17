package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupMetadataEventIndex is the index cache recording whether a 3040 event exists for a genkey version
type GroupMetadataEventIndex struct {
	GroupID string `gorm:"column:group_id;type:varchar(255);not null;primaryKey" json:"group_id"`
	Ver     int64  `gorm:"column:ver;type:bigint;not null;primaryKey" json:"ver"`

	GenPubkey string `gorm:"column:gen_pubkey;type:varchar(255)" json:"gen_pubkey"`
	Has3040   bool   `gorm:"column:has_3040;type:boolean;not null;default:false" json:"has_3040"`
	EventID   string `gorm:"column:event_id;type:text" json:"event_id"`

	CheckedAt int64 `gorm:"column:checked_at;type:bigint;not null" json:"checked_at"`
	UpdatedAt int64 `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`
}

// TableName specifies the table name
func (GroupMetadataEventIndex) TableName() string {
	return constants.TableNameGroupMetadataEventIndex
}

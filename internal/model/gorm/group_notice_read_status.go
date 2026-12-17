package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupNoticeReadStatus is the group notice read watermark table.
// This table maintains only a per-user watermark and does not store is_read for each notice.
type GroupNoticeReadStatus struct {
	ID               uint    `gorm:"primaryKey;autoIncrement" json:"id"`
	UserPubkey       string  `gorm:"column:user_pubkey;type:varchar(255);not null;uniqueIndex" json:"user_pubkey"` // one record per user.
	LastReadNoticeID *string `gorm:"column:last_read_notice_id;type:varchar(64)" json:"last_read_notice_id"`       // business notice ID last read.
	LastReadAt       int64   `gorm:"column:last_read_at;type:bigint;not null" json:"last_read_at"`                 // time the user last entered the notice page.
	InsertedAt       int64   `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"`                   // time inserted into the database.
	UpdatedAt        int64   `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`                     // last update time.
}

// TableName returns the read watermark table name.
func (GroupNoticeReadStatus) TableName() string {
	return constants.TableNameGroupNoticeReadStatuses
}

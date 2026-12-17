package gorm

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"gorm.io/datatypes"
)

// GroupNotice is the group notice table.
// It keeps both the physical primary key ID and the business primary key NoticeID.
// ID is used for sorting inside the database.
// NoticeID is used by client endpoints and delete operations.
type GroupNotice struct {
	ID         uint           `gorm:"primaryKey;autoIncrement" json:"id"`
	NoticeID   string         `gorm:"column:notice_id;type:varchar(64);uniqueIndex" json:"notice_id"`                               // business notice ID.
	UserPubkey string         `gorm:"column:user_pubkey;type:varchar(255);not null;index:idx_group_notice_user" json:"user_pubkey"` // user who receives the notice.
	GroupID    string         `gorm:"column:group_id;type:varchar(255);not null;index" json:"group_id"`                             // group it belongs to.
	NoticeType string         `gorm:"column:notice_type;type:varchar(50);not null" json:"notice_type"`                              // notice type.
	Content    datatypes.JSON `gorm:"column:content;type:jsonb;not null" json:"content"`                                            // snapshot of the notice content.
	StatusInfo datatypes.JSON `gorm:"column:status_info;type:jsonb" json:"status_info"`                                             // notice status information.

	CreatedAt  int64  `gorm:"column:created_at;type:bigint;not null;index:idx_group_notice_user,sort:desc" json:"created_at"` // business creation time.
	DeletedAt  *int64 `gorm:"column:deleted_at;type:bigint;index:idx_group_notice_user" json:"deleted_at"`                    // soft delete time.
	InsertedAt int64  `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"`                                     // time inserted into the database.
	UpdatedAt  int64  `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`                                       // last update time.
	ExpiredAt  int64  `gorm:"column:expired_at;type:bigint;not null" json:"expired_at"`
}

// TableName returns the group notice table name.
func (GroupNotice) TableName() string {
	return constants.TableNameGroupNotices
}

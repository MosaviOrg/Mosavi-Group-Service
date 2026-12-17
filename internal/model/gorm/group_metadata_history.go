package gorm

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

	"gorm.io/datatypes"
)

// GroupMetadataHistory is the group metadata history table
type GroupMetadataHistory struct {
	ID                       uint           `gorm:"primaryKey;autoIncrement" json:"id"`                                                          // primary key id, auto increment
	GroupID                  string         `gorm:"column:group_id;type:varchar(255);not null;uniqueIndex:idx_metadata_history" json:"group_id"` // group ID
	Ver                      int64          `gorm:"column:ver;type:bigint;not null;uniqueIndex:idx_metadata_history" json:"ver"`                 // version number
	NameEnc                  string         `gorm:"column:name_enc;type:text" json:"name_enc"`                                                   // encrypted group name
	PictureEnc               string         `gorm:"column:picture_enc;type:text" json:"picture_enc"`                                             // encrypted group picture URL
	NoticeEnc                string         `gorm:"column:notice_enc;type:text" json:"notice_enc"`                                               // encrypted group notice
	RequireReview            bool           `gorm:"column:require_review;type:boolean;default:false" json:"require_review"`                      // whether review is required
	Disbanded                bool           `gorm:"column:disbanded;type:boolean;default:false" json:"disbanded"`                                // whether the group is disbanded
	MinAppVersion            string         `gorm:"column:min_app_version;type:varchar(50)" json:"min_app_version"`                              // group version, the minimum app version this group requires
	EncryptPubkeyForMetadata string         `gorm:"column:encrypt_pubkey_for_metadata;type:varchar(255)" json:"encrypt_pubkey_for_metadata"`     // public key used to encrypt the metadata (not necessarily the same as GenPubkey)
	BurnAfterRead            datatypes.JSON `gorm:"column:burn_after_read;type:jsonb" json:"burn_after_read"`                                    // burn-after-reading configuration
	TraceID                  *string        `gorm:"column:trace_id;type:varchar(255)" json:"trace_id"`                                           // optional: the trace_id UUID of the genkey_change that produced this

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
}

// TableName specifies the table name
func (GroupMetadataHistory) TableName() string {
	return constants.TableNameGroupMetadataHistory
}

package gorm

import (
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"gorm.io/datatypes"
)

// Group is the main group table
type Group struct {
	ID            uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                     // primary key id, auto increment
	GroupID       string `gorm:"column:group_id;type:varchar(255);uniqueIndex" json:"group_id"`          // group ID
	Seed          string `gorm:"column:seed;type:varchar(255);not null" json:"seed"`                     // seed key
	FounderPubkey string `gorm:"column:founder_pubkey;type:varchar(255);not null" json:"founder_pubkey"` // creator public key
	OwnerPubkey   string `gorm:"column:owner_pubkey;type:varchar(255);not null" json:"owner_pubkey"`     // owner public key

	// Version numbers
	MemberVer   int64 `gorm:"column:member_ver;type:bigint;not null;default:0" json:"member_ver"`     // member version
	GenkeyVer   int64 `gorm:"column:genkey_ver;type:bigint;not null;default:0" json:"genkey_ver"`     // generated key version
	MetadataVer int64 `gorm:"column:metadata_ver;type:bigint;not null;default:0" json:"metadata_ver"` // metadata version

	Unhandled bool `gorm:"column:unhandled;type:boolean;default:false" json:"unhandled"` // whether any member needs to update the genkey (generation change flag)
	// Group configuration
	RequireReview bool   `gorm:"column:require_review;type:boolean;default:false" json:"require_review"` // whether review is required
	Disbanded     bool   `gorm:"column:disbanded;type:boolean;default:false" json:"disbanded"`           // whether the group is disbanded
	MinAppVersion string `gorm:"column:min_app_version;type:varchar(50)" json:"min_app_version"`         // group version, the minimum app version this group requires

	// Current admin list (moved over from GROUP_ROLE_SIGNATURES)
	AdminList datatypes.JSON `gorm:"column:admin_list;type:jsonb;default:'[]'" json:"admin_list"` // current admin list (roles_string/admin_list), generated with the same sorting rule as the App

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
	UpdatedAt  int64 `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`   // millisecond timestamp
}

// TableName specifies the table name
func (Group) TableName() string {
	return constants.TableNameGroups
}

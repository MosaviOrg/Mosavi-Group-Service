package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupGenKey is the group generated key table
type GroupGenKey struct {
	ID           uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                                                                      // primary key id, auto increment
	TraceID      string `gorm:"column:trace_id;type:varchar(255);not null;uniqueIndex:idx_genkey" json:"trace_id"`                                       // change ID (trace_id UUID)
	GroupID      string `gorm:"column:group_id;type:varchar(255);not null;uniqueIndex:idx_genkey" json:"group_id"`                                       // group ID
	Ver          int64  `gorm:"column:ver;type:bigint;not null" json:"ver"`                                                                              // version number
	MemberPubkey string `gorm:"column:member_pubkey;type:varchar(255);not null;uniqueIndex:idx_genkey;index:idx_ggk_member_pubkey" json:"member_pubkey"` // public key of each member (single-column index: reverse lookup of the key versions a member holds)
	EncryptedKey string `gorm:"column:encrypted_key;type:text;not null" json:"encrypted_key"`                                                            // encrypted symmetric key

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
}

// TableName specifies the table name
func (GroupGenKey) TableName() string {
	return constants.TableNameGroupGenKeys
}

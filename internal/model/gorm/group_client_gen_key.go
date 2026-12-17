package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupClientGenKey is the group client generated key table
type GroupClientGenKey struct {
	ID            uint    `gorm:"primaryKey;autoIncrement" json:"id"`                                                                   // primary key id, auto increment
	GroupID       string  `gorm:"column:group_id;type:varchar(255);not null;uniqueIndex:idx_client_genkey" json:"group_id"`             // group ID
	Ver           int64   `gorm:"column:ver;type:bigint;not null" json:"ver"`                                                           // corresponding genkeys version (latest generation)
	EncryptPubkey string  `gorm:"column:encrypt_pubkey;type:varchar(255);not null;uniqueIndex:idx_client_genkey" json:"encrypt_pubkey"` // client public key used for decryption (receiver)
	EncryptedKey  string  `gorm:"column:encrypted_key;type:varchar(255);not null;uniqueIndex:idx_client_genkey" json:"encrypted_key"`   // genkey ciphertext encrypted with client_pubkey
	TraceID       *string `gorm:"column:trace_id;type:varchar(255)" json:"trace_id"`                                                    // optional: the trace_id UUID of the genkey_change that produced this generation

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
	UpdatedAt  int64 `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`   // millisecond timestamp
}

// TableName specifies the table name
func (GroupClientGenKey) TableName() string {
	return constants.TableNameGroupClientGenKeys
}

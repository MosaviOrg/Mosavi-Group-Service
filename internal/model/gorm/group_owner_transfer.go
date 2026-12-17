package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupOwnerTransfer is the group owner transfer table
type GroupOwnerTransfer struct {
	ID              uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                           // primary key id, auto increment
	TransferID      string `gorm:"column:transfer_id;type:varchar(64);uniqueIndex" json:"transfer_id"`           // transfer ID (UUID)
	GroupID         string `gorm:"column:group_id;type:varchar(255);not null;index" json:"group_id"`             // group ID
	FromOwnerPubkey string `gorm:"column:from_owner_pubkey;type:varchar(255);not null" json:"from_owner_pubkey"` // previous owner public key
	ToOwnerPubkey   string `gorm:"column:to_owner_pubkey;type:varchar(255);not null" json:"to_owner_pubkey"`     // new owner public key

	// Signature and request time
	OwnerSig    string `gorm:"column:owner_sig;type:text;not null" json:"owner_sig"`         // from_owner signature (purpose, groupId, to_owner_pubkey, createdAt)
	RequestedAt int64  `gorm:"column:requested_at;type:bigint;not null" json:"requested_at"` // request time (millisecond timestamp)

	// Status management
	Status     string `gorm:"column:status;type:varchar(50);not null" json:"status"` // status: pending/accepted/rejected/canceled/expired
	AcceptedAt *int64 `gorm:"column:accepted_at;type:bigint" json:"accepted_at"`     // accept time (millisecond timestamp)
	RejectedAt *int64 `gorm:"column:rejected_at;type:bigint" json:"rejected_at"`     // reject time (millisecond timestamp)
	CanceledAt *int64 `gorm:"column:canceled_at;type:bigint" json:"canceled_at"`     // cancel time (millisecond timestamp)
	ExpiresAt  *int64 `gorm:"column:expires_at;type:bigint" json:"expires_at"`       // expiry time (millisecond timestamp)

	// Associated change records (trace_id)
	RequestTraceID *string `gorm:"column:request_trace_id;type:varchar(255)" json:"request_trace_id"` // trace_id UUID at request time
	AcceptTraceID  *string `gorm:"column:accept_trace_id;type:varchar(255)" json:"accept_trace_id"`   // trace_id UUID at accept time
	RejectTraceID  *string `gorm:"column:reject_trace_id;type:varchar(255)" json:"reject_trace_id"`   // trace_id UUID at reject time

	// Compatible with data of old versions
	LegacyCompatPayload map[string]interface{} `gorm:"column:legacy_compat_payload;type:jsonb" json:"legacy_compat_payload"`

	// Timestamps
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
}

// TableName specifies the table name
func (GroupOwnerTransfer) TableName() string {
	return constants.TableNameGroupOwnerTransfers
}

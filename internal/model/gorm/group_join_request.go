package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupJoinRequest is the group join request table
type GroupJoinRequest struct {
	ID              uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                         // primary key id, auto increment
	RequestID       int64  `gorm:"column:request_id;type:bigint;uniqueIndex" json:"request_id"`                // request ID
	GroupID         string `gorm:"column:group_id;type:varchar(255);not null;index" json:"group_id"`           // group ID
	ApplicantPubkey string `gorm:"column:applicant_pubkey;type:varchar(255);not null" json:"applicant_pubkey"` // applicant pubkey
	SharedPubkey    string `gorm:"column:shared_pubkey;type:varchar(255);not null" json:"shared_pubkey"`       // inviter pubkey
	Sig             string `gorm:"column:sig;type:text;not null" json:"sig"`                                   // applicant signature
	Status          string `gorm:"column:status;type:varchar(50);not null" json:"status"`                      // status: pending/approved/rejected/canceled
	ApplicationAt   int64  `gorm:"column:application_at;type:bigint;not null" json:"application_at"`           // time the joiner applied (millisecond timestamp)
	HandledAt       *int64 `gorm:"column:handled_at;type:bigint" json:"handled_at"`                            // time the group owner / admin handled it (millisecond timestamp)

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
	UpdatedAt  int64 `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`   // millisecond timestamp
}

// TableName specifies the table name
func (GroupJoinRequest) TableName() string {
	return constants.TableNameGroupJoinRequests
}

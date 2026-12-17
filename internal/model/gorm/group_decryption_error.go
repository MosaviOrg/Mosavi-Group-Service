package gorm

import "github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"

// GroupDecryptionError is the group decryption error record table
// Used to collect client failures to decrypt metadata, for analysis and resolution
type GroupDecryptionError struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                               // primary key id, auto increment
	TraceID    string `gorm:"column:trace_id;type:varchar(255);index" json:"trace_id"`          // request trace ID
	GroupID    string `gorm:"column:group_id;type:varchar(255);index" json:"group_id"`          // group ID
	Pubkey     string `gorm:"column:pubkey;type:varchar(255);index" json:"pubkey"`              // user public key (taken from the header)
	ErrorType  string `gorm:"column:error_type;type:varchar(100);index" json:"error_type"`      // error type (groupMetadata, groupGenkey, etc.)
	ErrorData  string `gorm:"column:error_data;type:text" json:"error_data"`                    // detailed error data (JSON string)
	UserAgent  string `gorm:"column:user_agent;type:text" json:"user_agent"`                    // client User-Agent (complete information including version, platform, etc.)
	Resolved   bool   `gorm:"column:resolved;type:boolean;default:false" json:"resolved"`       // whether resolved
	Notes      string `gorm:"column:notes;type:text" json:"notes"`                              // handling notes (filled in by operators)
	InsertedAt int64  `gorm:"column:inserted_at;type:bigint;not null;index" json:"inserted_at"` // record creation time (millisecond timestamp)
	UpdatedAt  int64  `gorm:"column:updated_at;type:bigint;not null" json:"updated_at"`         // record update time (millisecond timestamp)
}

// TableName specifies the table name
func (GroupDecryptionError) TableName() string {
	return constants.TableNameGroupDecryptionErrors
}

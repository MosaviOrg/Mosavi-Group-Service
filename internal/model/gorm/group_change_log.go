package gorm

import (
	"fmt"
	"strings"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"gorm.io/datatypes"
)

// GroupChangeLog is the group change log table (sharded)
type GroupChangeLog struct {
	ID      uint   `gorm:"primaryKey;autoIncrement" json:"id"`                         // primary key id, auto increment
	TraceID string `gorm:"column:trace_id;type:varchar(255);not null" json:"trace_id"` // change ID (unique index, stores the trace-id UUID of the header)

	// Group and version information
	GroupID string `gorm:"column:group_id;type:varchar(255);not null" json:"group_id"` // group ID
	Ver     int64  `gorm:"column:ver;type:bigint;not null;default:1" json:"ver"`       // member version

	ChangeType  string `gorm:"column:change_type;type:varchar(50);not null" json:"change_type"`    // change type: create/addAdmin/removeAdmin/addMember/removeMember/updateMetadata
	ActorPubkey string `gorm:"column:actor_pubkey;type:varchar(255);not null" json:"actor_pubkey"` // pubkey of the user who performed the change

	// Optional fields (some records have values depending on the change type)
	GenPubkey           *string `gorm:"column:gen_pubkey;type:varchar(255)" json:"gen_pubkey"`                       // generated public key, only not null for create/genkey_change
	MemberEncryptPubkey *string `gorm:"column:member_encrypt_pubkey;type:varchar(255)" json:"member_encrypt_pubkey"` // member encryption public key, the public key used to encrypt the genkey for the member

	// Payload is a remark that stores the details of the change (same as the response data pushed to clients)
	Payload datatypes.JSON `gorm:"column:payload;type:jsonb" json:"payload"`

	// Timestamps (milliseconds)
	InsertedAt int64 `gorm:"column:inserted_at;type:bigint;not null" json:"inserted_at"` // millisecond timestamp
}

// TableName returns the sharded table name dynamically (based on the first character of GroupID)
func (g GroupChangeLog) TableName() string {
	if g.GroupID == "" {
		// By default returns the base table name (used to create all sharded tables during migration)
		return constants.TableNameGroupChangeLog
	}
	return GetChangeLogTableName(g.GroupID)
}

// GetChangeLogTableName gets the sharded table name from GroupID
// GroupID is hex-encoded, so its first character can only be 0-9 or a-f
func GetChangeLogTableName(groupID string) string {
	if groupID == "" {
		return constants.TableNameGroupChangeLog
	}

	// Get the first character of the groupID and convert it to lower case
	firstChar := strings.ToLower(string(groupID[0]))

	// GroupID is hex-encoded, so its first character can only be 0-9 or a-f
	if (firstChar >= "0" && firstChar <= "9") || (firstChar >= "a" && firstChar <= "f") {
		return fmt.Sprintf("%s_%s", constants.TableNameGroupChangeLog, firstChar)
	}

	// Fallback: this should not be reached; the _0 table is used by default
	return fmt.Sprintf("%s_0", constants.TableNameGroupChangeLog)
}

// GetAllChangeLogTableNames gets all sharded table names (used for migration)
// GroupID is hex-encoded, the shard range is 0-9, a-f, 16 tables in total
func GetAllChangeLogTableNames() []string {
	tables := make([]string, 0, 16)

	// Digit tables 0-9
	for i := '0'; i <= '9'; i++ {
		tables = append(tables, fmt.Sprintf("%s_%c", constants.TableNameGroupChangeLog, i))
	}

	// Letter tables a-f
	for i := 'a'; i <= 'f'; i++ {
		tables = append(tables, fmt.Sprintf("%s_%c", constants.TableNameGroupChangeLog, i))
	}

	return tables
}

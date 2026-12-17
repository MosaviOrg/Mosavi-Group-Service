package dto

// LatestGenkeyQueryResult is the result DTO of the query for the user's latest genkey
// Used to map the database query result
type LatestGenkeyQueryResult struct {
	GroupID      string `gorm:"column:group_id"`
	MemberPubkey string `gorm:"column:member_pubkey"`
	Ver          int64  `gorm:"column:ver"`
	EncryptedKey string `gorm:"column:encrypted_key"`
	TraceID      string `gorm:"column:trace_id"`
}

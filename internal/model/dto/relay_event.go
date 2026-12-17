package dto

import "gorm.io/datatypes"

// RelayEvent is the query result of the relay.event table
type RelayEvent struct {
	ID        string         `gorm:"column:id"`
	Pubkey    string         `gorm:"column:pubkey"`
	CreatedAt int64          `gorm:"column:created_at"`
	Kind      int            `gorm:"column:kind"`
	Tags      datatypes.JSON `gorm:"column:tags"`
	Content   string         `gorm:"column:content"`
	Sig       string         `gorm:"column:sig"`
}

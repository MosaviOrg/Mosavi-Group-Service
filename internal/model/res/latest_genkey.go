package res

// LatestGenkeyItem is the latest group key item
type LatestGenkeyItem struct {
	GroupID               string         `json:"groupId" example:"groupA"`            // Group ID
	EncryptedKey          string         `json:"encryptedKey" example:"genkeya3"`     // Encryption key
	EncryptPubkey         string         `json:"encryptPubkey" example:"zzz"`         // Encryption public key
	GenkeyVer             int64          `json:"genkeyVer" example:"123"`             // Generated key version
	MetadataEvent         *MetadataEvent `json:"metadataEvent"`                       // relay 3040 event
	MetadataEncryptedKey  string         `json:"metadataEncryptedKey" example:"aaa"`  // Key ciphertext of the generation the event belongs to
	MetadataEncryptPubkey string         `json:"metadataEncryptPubkey" example:"bbb"` // Encryption public key of the generation the event belongs to
}

// MetadataEvent is the relay metadata event
type MetadataEvent struct {
	Kind      int        `json:"kind"`
	ID        string     `json:"id"`
	Pubkey    string     `json:"pubkey"`
	CreatedAt int64      `json:"created_at"`
	Tags      [][]string `json:"tags"`
	Content   string     `json:"content"`
	Sig       string     `json:"sig"`
}

// LatestGenkeyListResponse is the get latest GenKey of the user's non-upgraded groups response
type LatestGenkeyListResponse struct {
	Index      *string            `json:"index,omitempty"` // Index for the next request (absent when the end has been reached)
	GenkeyList []LatestGenkeyItem `json:"genkeyList"`      // Latest genkey list
}

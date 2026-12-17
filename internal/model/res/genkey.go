package res

// GenkeyItem is a group key item
type GenkeyItem struct {
	GroupID       string `json:"groupId" example:"groupA"`        // Group ID
	EncryptedKey  string `json:"encryptedKey" example:"genkeya1"` // Encryption key
	EncryptPubkey string `json:"encryptPubkey" example:"xxx"`     // Encryption public key
	GenkeyVer     int    `json:"genkeyVer" example:"121"`         // Generated key version
}

// GenkeyListResponse is the get member list response
type GenkeyListResponse struct {
	Index      *string      `json:"index,omitempty"` // Index for the next request (absent when the end has been reached)
	GenkeyList []GenkeyItem `json:"genkeyList"`      // Returned in descending order of update time; full pagination of the differences between versions
}

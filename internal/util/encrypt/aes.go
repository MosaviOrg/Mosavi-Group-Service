package encrypt

import (
	"crypto/sha256"
	"fmt"
)

// GenerateGroupID generates a groupID
func GenerateGroupID(pubkey, seed string) string {
	input := fmt.Sprintf("%s%s", pubkey, seed)

	// Use SHA-256 to derive the key
	hash := sha256.Sum256([]byte(input))

	// Return hex-encoded string instead of binary
	return fmt.Sprintf("%x", hash)
}

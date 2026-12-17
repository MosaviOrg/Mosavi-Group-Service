package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
)

// hasCompleteInviteParams is the gate with which JoinMember blocks joining without an inviter.
// A normal request with complete QR parameters should pass, and an abnormal request missing any parameter should be rejected.
func TestHasCompleteInviteParams(t *testing.T) {
	full := req.PostMemberJoinParams{
		SharedPubkey: "pk-shared",
		CreatedAt:    1700000000,
		Version:      "1.8.4",
		Sig:          "sig-hex",
	}

	tests := []struct {
		name   string
		params req.PostMemberJoinParams
		want   bool
	}{
		{"complete_parameters_normal_request_passes", full, true},
		{"all_four_parameters_empty_abnormal_request_rejected", req.PostMemberJoinParams{}, false},
		{"missing SharedPubkey", func() req.PostMemberJoinParams { p := full; p.SharedPubkey = ""; return p }(), false},
		{"missing CreatedAt", func() req.PostMemberJoinParams { p := full; p.CreatedAt = 0; return p }(), false},
		{"missing Version", func() req.PostMemberJoinParams { p := full; p.Version = ""; return p }(), false},
		{"missing Sig", func() req.PostMemberJoinParams { p := full; p.Sig = ""; return p }(), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasCompleteInviteParams(tt.params); got != tt.want {
				t.Fatalf("hasCompleteInviteParams() = %v, want %v", got, tt.want)
			}
		})
	}
}

// validateJoinCreatedAt and verifyJoinSignature are the core pure functions of join invitation validation.
// Both were changed from "validated only when QR parameters are present" to "always validated for new joiners",
// and the boundaries are covered here as regression protection.

func TestValidateJoinCreatedAt(t *testing.T) {
	now := time.Now().Unix()

	tests := []struct {
		name      string
		createdAt int64
		wantErr   bool
		wantExpir bool // whether JoinRequestExpired(6610) is expected to be returned
	}{
		{"zero value is rejected", 0, true, false},
		{"negative value is rejected", -1, true, false},
		{"future time is rejected", now + 3600, true, false},
		{"just generated is valid", now, false, false},
		{"valid within the TTL boundary", now - constants.JoinQRCodeTTLSeconds + 5, false, false},
		{"beyond the TTL is judged expired", now - constants.JoinQRCodeTTLSeconds - 5, true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateJoinCreatedAt(tt.createdAt)
			if tt.wantErr && err == nil {
				t.Fatalf("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
			if tt.wantExpir && !errors.Is(err, xerror.JoinRequestExpired) {
				t.Fatalf("expected JoinRequestExpired(6610), got: %v", err)
			}
		})
	}
}

// signJoin generates a Schnorr signature with the given private key over the message body agreed with the server and returns (sharedPubkey, sig).
func signJoin(t *testing.T, priv *btcec.PrivateKey, groupID string, createdAt int64, version string) (string, string) {
	t.Helper()
	message := groupID + strconv.FormatInt(createdAt, 10) + version
	hash := sha256.Sum256([]byte(message))
	sig, err := schnorr.Sign(priv, hash[:])
	if err != nil {
		t.Fatalf("signing failed: %v", err)
	}
	pubkey := hex.EncodeToString(schnorr.SerializePubKey(priv.PubKey()))
	return pubkey, hex.EncodeToString(sig.Serialize())
}

func TestVerifyJoinSignature(t *testing.T) {
	priv, err := btcec.NewPrivateKey()
	if err != nil {
		t.Fatalf("failed to generate the private key: %v", err)
	}
	groupID := "g-test"
	createdAt := time.Now().Unix()
	version := "1.8.4"
	sharedPubkey, sig := signJoin(t, priv, groupID, createdAt, version)

	t.Run("valid signature passes", func(t *testing.T) {
		if err := verifyJoinSignature(groupID, createdAt, sharedPubkey, version, sig); err != nil {
			t.Fatalf("expected to pass, got: %v", err)
		}
	})

	t.Run("tampered groupID fails", func(t *testing.T) {
		if err := verifyJoinSignature("g-other", createdAt, sharedPubkey, version, sig); err == nil {
			t.Fatal("expected signature verification to fail")
		}
	})

	t.Run("tampered createdAt fails", func(t *testing.T) {
		if err := verifyJoinSignature(groupID, createdAt+1, sharedPubkey, version, sig); err == nil {
			t.Fatal("expected signature verification to fail")
		}
	})

	t.Run("tampered version fails", func(t *testing.T) {
		if err := verifyJoinSignature(groupID, createdAt, sharedPubkey, "9.9.9", sig); err == nil {
			t.Fatal("expected signature verification to fail")
		}
	})

	t.Run("invalid sharedPubkey length", func(t *testing.T) {
		if err := verifyJoinSignature(groupID, createdAt, "abcd", version, sig); err == nil {
			t.Fatal("expected to fail because the pubkey is invalid")
		}
	})

	t.Run("invalid sig length", func(t *testing.T) {
		if err := verifyJoinSignature(groupID, createdAt, sharedPubkey, version, "dead"); err == nil {
			t.Fatal("expected to fail because the sig is invalid")
		}
	})

	t.Run("signing with another private key fails", func(t *testing.T) {
		other, _ := btcec.NewPrivateKey()
		_, badSig := signJoin(t, other, groupID, createdAt, version)
		if err := verifyJoinSignature(groupID, createdAt, sharedPubkey, version, badSig); err == nil {
			t.Fatal("expected to fail because the signature does not match")
		}
	})
}

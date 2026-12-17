//go:build integration
// +build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/pushserver"
)

func newTestConfig(baseURL string) model.Env {
	return model.Env{
		PushServer: model.PushServer{
			BaseUrl:          baseURL,
			PushGroupMessage: "/pushGroupMessage",
		},
	}
}

// TestPushGroupMessage_Success verifies the request body fields in the normal case
func TestPushGroupMessage_Success(t *testing.T) {
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(body, &capturedBody))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	params := pushserver.PushGroupMessageParams{
		RecipientPubkey: "recipient_pubkey_hex",
		SenderPubkey:    "sender_pubkey_hex",
		NotificationKey: constants.GroupTransferInvitationPendingKey,
		GroupInfo: pushserver.GroupInfo{
			GroupID:      "group_id_1",
			ApplyID:      "apply_id_1",
			ExpiredAt:    "1742000000000",
			Status:       constants.TransferStatusPending,
			TargetPubkey: "recipient_pubkey_hex",
		},
	}

	err := pushserver.PushGroupMessage(newTestConfig(srv.URL), params)
	require.NoError(t, err)

	assert.EqualValues(t, constants.GroupNotificationMsgType, capturedBody["msgType"])
	assert.EqualValues(t, constants.GroupNotificationChatType, capturedBody["chatType"])
	assert.Equal(t, "group_id_1", capturedBody["chatId"])
	assert.Nil(t, capturedBody["groupInfo"]) // groupInfo is no longer passed through
	assert.NotEmpty(t, capturedBody["extra"])
	assert.Equal(t, "", capturedBody["eventId"])
	assert.Equal(t, false, capturedBody["shouldRing"])

	// Verify that extra contains the pubkey and the multilingual messages
	var extra map[string]any
	require.NoError(t, json.Unmarshal([]byte(capturedBody["extra"].(string)), &extra))
	assert.Equal(t, "recipient_pubkey_hex", extra["pubkey"])
	msgs := extra["message"].(map[string]any)
	assert.NotEmpty(t, msgs["en"])
	assert.NotEmpty(t, msgs["zh-Hans"])
}

// TestPushGroupMessage_ServerError returns an error on HTTP 500
func TestPushGroupMessage_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	params := pushserver.PushGroupMessageParams{
		RecipientPubkey: "pubkey",
		NotificationKey: constants.GroupTransferSuccessKey,
	}

	err := pushserver.PushGroupMessage(newTestConfig(srv.URL), params)
	assert.Error(t, err)
}

// TestPushGroupMessage_EmptyConfig returns an error when the config is empty
func TestPushGroupMessage_EmptyConfig(t *testing.T) {
	params := pushserver.PushGroupMessageParams{
		RecipientPubkey: "pubkey",
		NotificationKey: constants.GroupTransferSuccessKey,
	}

	err := pushserver.PushGroupMessage(model.Env{}, params)
	assert.Error(t, err)
}

// TestPushGroupMessage_AllNotificationKeys verifies that all 4 notification keys can be sent normally
func TestPushGroupMessage_AllNotificationKeys(t *testing.T) {
	keys := []string{
		constants.GroupTransferInvitationPendingKey,
		constants.GroupTransferSuccessKey,
		constants.GroupTransferDeclinedKey,
		constants.GroupTransferExpiredKey,
	}

	for _, key := range keys {
		key := key
		t.Run(key, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			params := pushserver.PushGroupMessageParams{
				RecipientPubkey: "pubkey",
				NotificationKey: key,
			}
			err := pushserver.PushGroupMessage(newTestConfig(srv.URL), params)
			assert.NoError(t, err, "key=%s", key)
		})
	}
}

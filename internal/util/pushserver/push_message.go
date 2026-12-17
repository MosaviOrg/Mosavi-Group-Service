package pushserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

const pushTimeout = 30 * time.Second

// GroupInfo is the group owner transfer information; GroupID is used as chatId and the other fields for log tracing
type GroupInfo struct {
	GroupID      string
	ApplyID      string
	ExpiredAt    string
	Status       string
	TargetPubkey string
}

// PushGroupMessageParams are the push parameters
type PushGroupMessageParams struct {
	RecipientPubkey string
	SenderPubkey    string
	NotificationKey string
	GroupInfo       GroupInfo
}

// pushMessageBody is the request body of the push server group-message endpoint (PushServer.PushGroupMessage)
type pushMessageBody struct {
	MsgType    int    `json:"msgType"`
	ChatType   int    `json:"chatType"`
	ChatID     string `json:"chatId"`
	Username   string `json:"username"`
	Content    string `json:"content"`
	Extra      string `json:"extra"`
	EventID    string `json:"eventId"`
	Members    []any  `json:"members"`
	ShouldRing bool   `json:"shouldRing"`
}

type extraMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// PushGroupMessage posts a push to the push server group-message endpoint (synchronous)
func PushGroupMessage(config model.Env, params PushGroupMessageParams) error {
	if params.RecipientPubkey == "" {
		return fmt.Errorf("recipientPubkey is required")
	}
	if params.GroupInfo.GroupID == "" {
		return fmt.Errorf("groupInfo.GroupID is required")
	}

	baseURL := strings.TrimSpace(config.PushServer.BaseUrl)
	endpointPath := strings.TrimSpace(config.PushServer.PushGroupMessage)
	if baseURL == "" || endpointPath == "" {
		return fmt.Errorf("push server config is empty")
	}

	messages := buildMessages(params.NotificationKey)
	if messages == nil {
		return fmt.Errorf("unknown notification key: %s", params.NotificationKey)
	}

	extraBytes, err := json.Marshal(map[string]any{
		"pubkey":  params.RecipientPubkey,
		"message": messages,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal extra: %w", err)
	}

	defaultContent := constants.GroupNotificationDefaultTitle
	if enMsg, ok := constants.GroupTransferNotifications[params.NotificationKey]["en"]; ok {
		defaultContent = enMsg.Body
	}

	body := pushMessageBody{
		MsgType:    constants.GroupNotificationMsgType,
		ChatType:   constants.GroupNotificationChatType,
		ChatID:     params.GroupInfo.GroupID,
		Username:   constants.GroupNotificationDefaultTitle,
		Content:    defaultContent,
		Extra:      string(extraBytes),
		EventID:    "",
		Members:    []any{},
		ShouldRing: false,
	}

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal push body: %w", err)
	}

	// Normalize the URL: make sure there is exactly one / between base and path
	fullURL := strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(endpointPath, "/")

	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if params.SenderPubkey != "" {
		req.Header.Set("pubkey", params.SenderPubkey)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("push request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return fmt.Errorf("push server returned status %d", resp.StatusCode)
	}

	return nil
}

// pushGroupMessage is PushGroupMessage; tests replace it
var pushGroupMessage = PushGroupMessage

// PushGroupMessageAsync sends a push asynchronously; failures are only logged and the main flow is not blocked
func PushGroupMessageAsync(config model.Env, params PushGroupMessageParams) {
	go func() {
		defer log.RecoverAndLog("PushGroupMessageAsync")
		if err := pushGroupMessage(config, params); err != nil {
			log.Warnf("[PushGroupMessageAsync] push failed: recipientPubkey=%s, key=%s, err=%s",
				logmask.Pubkey(params.RecipientPubkey), params.NotificationKey, log.SafeErr(err))
		}
	}()
}

// buildMessages builds the multilingual message map by notification key
func buildMessages(notificationKey string) map[string]extraMessage {
	templates, ok := constants.GroupTransferNotifications[notificationKey]
	if !ok {
		return nil
	}
	messages := make(map[string]extraMessage, len(templates))
	for lang, content := range templates {
		messages[lang] = extraMessage{Title: content.Title, Body: content.Body}
	}
	return messages
}

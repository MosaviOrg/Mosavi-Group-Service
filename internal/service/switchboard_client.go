package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/MosaviOrg/Mosavi-Go-Common/pushstream"
	"github.com/MosaviOrg/Mosavi-Go-Common/svcstream"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

const (
	switchboardMsgTypePresence = "presence"
	switchboardPresenceOnline  = "online"
)

type switchboardMessageProbe struct {
	Type string `json:"type"`
}

type switchboardPresenceEvent struct {
	Type      string `json:"type"`
	Event     string `json:"event"`
	Pubkey    string `json:"pubkey"`
	DeviceID  string `json:"device_id,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// SwitchboardClient connects this service to Switchboard through Redis streams in RedisConfig.SwitchboardDB:
// it consumes the messages Switchboard sends to this service (go-common svcstream, gwsvc:stream:{SwitchboardCategory})
// and writes pushes to clients to the ws-gateway shard streams (go-common pushstream).
type SwitchboardClient struct {
	config           model.Env
	switchboardRedis *infra.SwitchboardRedis
	incoming         chan []byte
	cancel           context.CancelFunc
	categoriesNorm   []string // normalized + validated at Start; nil means not started
	instanceID       string   // svcstream consumer name, set at Start
}

func NewSwitchboardClient(cfg model.Env, switchboardRedis *infra.SwitchboardRedis) *SwitchboardClient {
	return &SwitchboardClient{
		config:           cfg,
		switchboardRedis: switchboardRedis,
		incoming:         make(chan []byte, 256),
	}
}

func RegisterSwitchboard(
	lc fx.Lifecycle,
	client *SwitchboardClient,
	groupService *GroupService,
	groupNoticeService *GroupNoticeService,
) {
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			client.Start()
			go dispatchSwitchboardMessages(client, groupService, groupNoticeService)
			return nil
		},
		OnStop: func(ctx context.Context) error {
			client.Close()
			return nil
		},
	})
}

func (c *SwitchboardClient) Start() {
	// Fail-fast: SwitchboardCategory is a required deployment env; startup is not allowed when it is missing / blank.
	// It is trimmed once at the validation entry and cached in c.categoriesNorm.
	category := strings.TrimSpace(c.config.Switchboard.SwitchboardCategory)
	if category == "" {
		panic("switchboard client: SwitchboardCategory env required")
	}
	c.categoriesNorm = []string{category}
	c.instanceID = infra.InstanceID()

	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	go c.consumeStream(ctx)
}

// consumeStream consumes the stream gwsvc:stream:{category} competitively with the other instances, registers the
// category and renews the online mark (Switchboard uses them to deliver to the stream); each message body is handed to
// enqueue. Blocks until ctx is cancelled.
func (c *SwitchboardClient) consumeStream(ctx context.Context) {
	log.Infof("switchboard client: consuming svcstream service=%s instance=%s",
		c.categoriesNorm[0], c.instanceID)
	err := svcstream.Consumer{
		Client:     c.switchboardRedis.Stream,
		Service:    c.categoriesNorm[0],
		Categories: c.categoriesNorm,
		Name:       c.instanceID,
		Handle: func(_ context.Context, body []byte) error {
			c.enqueue(body)
			return nil
		},
		// svcstream's own levels: dropped entries ERROR, Redis retries WARN (rate-limited), per-entry retries DEBUG.
		Logger: log.KV(),
	}.Run(ctx)
	if ctx.Err() == nil {
		log.Errorf("switchboard client: svcstream consumer stopped: %v", log.SafeErr(err))
	}
}

// enqueue hands one message body sent by SB to dispatchSwitchboardMessages, and drops it when the channel is full.
func (c *SwitchboardClient) enqueue(body []byte) {
	select {
	case c.incoming <- body:
	default:
		dropLimiter.Warnf("[switchboard]: inbound channel full, dropping message")
	}
}

func (c *SwitchboardClient) Incoming() <-chan []byte {
	return c.incoming
}

func (c *SwitchboardClient) Close() {
	if c.cancel != nil {
		c.cancel()
	}
}

// SendForward pushes data to the target pubkeys through the ws-gateway shard streams (go-common pushstream).
// It writes only for users online in the gateway registry and skips offline ones; the client frame follows the
// Switchboard rules. When Basic.MosaviServiceNesc is configured, every recipient receives the frame encrypted for its
// pubkey with the service private key (application-layer encryption), whatever client version it runs: the frame is the
// only payload of the message, so no client gets a plaintext copy. A recipient whose frame cannot be encrypted gets
// nothing (no plaintext fallback) and SendForward returns an error. Without MosaviServiceNesc frames are plaintext.
func (c *SwitchboardClient) SendForward(ctx context.Context, targetPubkeys []string, data json.RawMessage) error {
	if len(targetPubkeys) == 0 {
		return fmt.Errorf("target pubkeys empty")
	}
	category := strings.TrimSpace(c.config.Switchboard.SwitchboardCategory)
	if category == "" {
		return fmt.Errorf("switchboard stream: SwitchboardCategory env required")
	}
	pks := make([]string, 0, len(targetPubkeys))
	seen := make(map[string]bool, len(targetPubkeys))
	for _, pk := range targetPubkeys {
		if pk = strings.ToLower(strings.TrimSpace(pk)); pk != "" && !seen[pk] {
			seen[pk] = true
			pks = append(pks, pk)
		}
	}
	online, err := pushstream.Online(ctx, c.switchboardRedis.Stream, pks)
	if err != nil {
		return fmt.Errorf("switchboard stream send failed: %w", err)
	}
	nsec := strings.TrimSpace(c.config.Basic.MosaviServiceNesc)
	var plain json.RawMessage
	if nsec == "" {
		if plain, err = pushstream.ClientFrame(category, "", data); err != nil {
			return fmt.Errorf("switchboard stream: build frame: %w", err)
		}
	}
	msgs := make([]pushstream.Message, 0, len(pks))
	offline, notEncrypted := 0, 0
	for _, pk := range pks {
		if !online[pk] {
			offline++
			continue
		}
		frame := plain
		if nsec != "" {
			if frame, err = pushstream.EncryptFrame(category, data, pk, nsec); err != nil {
				notEncrypted++
				log.Debugf("[Switchboard Stream Send]: encryption for %s failed, frame not sent: %v", logmask.Pubkey(pk), log.SafeErr(err))
				continue
			}
		}
		msgs = append(msgs, pushstream.Message{TargetPubkey: pk, Payload: frame, Category: category})
	}
	if len(msgs) > 0 {
		if err := pushstream.Publish(ctx, c.switchboardRedis.Stream, msgs...); err != nil {
			return fmt.Errorf("switchboard stream send failed: %w", err)
		}
	}
	log.Debugf("[Switchboard Stream Send]: targets=%d offline=%d not_encrypted=%d data_bytes=%d", len(pks), offline, notEncrypted, len(data))
	if notEncrypted > 0 {
		return fmt.Errorf("switchboard stream: %d frame(s) could not be encrypted and were not sent", notEncrypted)
	}
	return nil
}

// Lines that a Redis outage or a flood of messages would repeat for every message: at most one WARN per minute each
// (the others at DEBUG).
var (
	dropLimiter    = log.NewLimiter(time.Minute)
	payloadLimiter = log.NewLimiter(time.Minute)
	onlineLimiter  = log.NewLimiter(time.Minute)
)

func dispatchSwitchboardMessages(
	client *SwitchboardClient,
	groupService *GroupService,
	groupNoticeService *GroupNoticeService,
) {
	for msg := range client.Incoming() {
		var probe switchboardMessageProbe
		if err := json.Unmarshal(msg, &probe); err != nil {
			payloadLimiter.Warnf("[switchboard]: invalid payload: %v", err)
			continue
		}
		if probe.Type != switchboardMsgTypePresence {
			continue
		}
		var presence switchboardPresenceEvent
		if err := json.Unmarshal(msg, &presence); err != nil {
			payloadLimiter.Warnf("[switchboard]: invalid presence payload: %v", err)
			continue
		}
		if presence.Event != switchboardPresenceOnline {
			continue
		}
		reqBody := &req.OnlineTriggerRequest{Pubkey: presence.Pubkey}
		if err := reqBody.Validate(); err != nil {
			payloadLimiter.Warnf("[switchboard]: invalid pubkey %s: %v", logmask.Pubkey(presence.Pubkey), err)
			continue
		}
		log.Debugf("[switchboard]: received pubkey:%s online request trigger", logmask.Pubkey(presence.Pubkey))
		apiCtx := apicontext.New()
		apiCtx.Pubkey = presence.Pubkey

		if err := groupService.sendJoinRequestSummaryListToUser(apiCtx, presence.Pubkey); err != nil {
			onlineLimiter.Warnf("[switchboard]: send join request summary failed, pubkey:%s, err:%s", logmask.Pubkey(presence.Pubkey), log.SafeErr(err))
		}
		if groupNoticeService != nil {
			if err := groupNoticeService.HandleUserOnline(apiCtx, presence.Pubkey); err != nil {
				onlineLimiter.Warnf("[switchboard]: send group notice sync failed, pubkey:%s, err:%s", logmask.Pubkey(presence.Pubkey), log.SafeErr(err))
			}
		}
	}
}

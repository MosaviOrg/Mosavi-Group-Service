package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis"
	"github.com/nbd-wtf/go-nostr"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
)

// setupBroadcasterRedis starts a miniredis instance and wraps it in infra.Redis.
func setupBroadcasterRedis(t *testing.T) *infra.Redis {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	return &infra.Redis{Client: c}
}

// streamEnvelope mirrors the envelope format the relay and ws-gateway expect
// on the nostr:events stream.
type streamEnvelope struct {
	Instance string      `json:"instance"`
	Event    nostr.Event `json:"event"`
	TsUS     int64       `json:"ts_us"`
}

func TestBroadcastNostrEvent_WritesStreamEntry(t *testing.T) {
	r := setupBroadcasterRedis(t)
	b := NewNostrEventBroadcaster(r)

	evt := nostr.Event{ID: "evt-stream-1", Kind: 1, Content: "hello", CreatedAt: nostr.Timestamp(time.Now().Unix())}
	if err := b.BroadcastNostrEvent(context.Background(), evt); err != nil {
		t.Fatalf("BroadcastNostrEvent: %v", err)
	}

	entries, err := r.Client.XRange("nostr:events", "-", "+").Result()
	if err != nil {
		t.Fatalf("XRange: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("stream entries = %d, want 1", len(entries))
	}
	raw, ok := entries[0].Values["env"].(string)
	if !ok {
		t.Fatalf("stream entry has no env field: %#v", entries[0].Values)
	}
	var env streamEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("unmarshal env: %v", err)
	}
	if env.Instance != b.GetInstanceID() {
		t.Errorf("instance = %q, want %q", env.Instance, b.GetInstanceID())
	}
	if env.Event.ID != "evt-stream-1" {
		t.Errorf("event id = %q, want evt-stream-1", env.Event.ID)
	}
	if env.TsUS <= 0 {
		t.Errorf("ts_us = %d, want > 0", env.TsUS)
	}
}

func TestBroadcastNostrEvent_StillPublishesToChannel(t *testing.T) {
	r := setupBroadcasterRedis(t)
	b := NewNostrEventBroadcaster(r)

	sub := r.Client.Subscribe(b.GetChannel())
	t.Cleanup(func() { _ = sub.Close() })
	// Wait for the subscription ack so the publish below is not lost.
	if _, err := sub.Receive(); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	evt := nostr.Event{ID: "evt-pubsub-1", Kind: 1}
	if err := b.BroadcastNostrEvent(context.Background(), evt); err != nil {
		t.Fatalf("BroadcastNostrEvent: %v", err)
	}

	msg, err := sub.ReceiveTimeout(2 * time.Second)
	if err != nil {
		t.Fatalf("ReceiveTimeout: %v", err)
	}
	m, ok := msg.(*redis.Message)
	if !ok {
		t.Fatalf("unexpected message type %T", msg)
	}
	var env streamEnvelope
	if err := json.Unmarshal([]byte(m.Payload), &env); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if env.Event.ID != "evt-pubsub-1" {
		t.Errorf("event id = %q, want evt-pubsub-1", env.Event.ID)
	}
}

func TestBroadcastNostrEvents_WritesAllStreamEntries(t *testing.T) {
	r := setupBroadcasterRedis(t)
	b := NewNostrEventBroadcaster(r)

	events := []nostr.Event{
		{ID: "evt-a", Kind: 1},
		{ID: "evt-b", Kind: 1},
		{ID: "evt-c", Kind: 1},
	}
	if err := b.BroadcastNostrEvents(context.Background(), events); err != nil {
		t.Fatalf("BroadcastNostrEvents: %v", err)
	}

	entries, err := r.Client.XRange("nostr:events", "-", "+").Result()
	if err != nil {
		t.Fatalf("XRange: %v", err)
	}
	if len(entries) != len(events) {
		t.Fatalf("stream entries = %d, want %d", len(entries), len(events))
	}
	for i, entry := range entries {
		raw, _ := entry.Values["env"].(string)
		var env streamEnvelope
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			t.Fatalf("unmarshal entry %d: %v", i, err)
		}
		if env.Event.ID != events[i].ID {
			t.Errorf("entry %d event id = %q, want %q", i, env.Event.ID, events[i].ID)
		}
	}
}

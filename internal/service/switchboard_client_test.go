package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
	"github.com/MosaviOrg/Mosavi-Go-Common/pushstream"
	"github.com/MosaviOrg/Mosavi-Go-Common/shardlease"
	"github.com/MosaviOrg/Mosavi-Go-Common/svcstream"
	"github.com/alicebob/miniredis/v2"
	"github.com/nbd-wtf/go-nostr"
	redisv9 "github.com/redis/go-redis/v9"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
)

// newKeyPair returns a freshly generated nostr key pair (private, public; hex).
func newKeyPair(t *testing.T) (string, string) {
	t.Helper()
	sk := nostr.GeneratePrivateKey()
	pk, err := nostr.GetPublicKey(sk)
	if err != nil {
		t.Fatal(err)
	}
	return sk, pk
}

// newPushRedis starts a miniredis with the gateway shard streams provisioned and the given pubkeys marked online.
func newPushRedis(t *testing.T, online ...string) *redisv9.Client {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redisv9.NewClient(&redisv9.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	if err := shardlease.EnsureStreams(ctx, rdb, pushstream.Prefix, pushstream.Group, pushstream.Shards); err != nil {
		t.Fatal(err)
	}
	for _, pk := range online {
		if err := rdb.HSet(ctx, pushstream.RouteKey(pk), "gw-1", "1").Err(); err != nil {
			t.Fatal(err)
		}
	}
	return rdb
}

// publishedPushes reads every message written to the gateway shard streams. No entry may carry the version-dependent
// alternative of the stream contract (alt_payload / alt_min_version): without it the gateway delivers the payload as is
// to every connection of the recipient, whatever client version it runs.
func publishedPushes(t *testing.T, rdb *redisv9.Client) []pushstream.Message {
	t.Helper()
	var got []pushstream.Message
	for k := 0; k < pushstream.Shards; k++ {
		entries, err := rdb.XRange(context.Background(), shardlease.StreamName(pushstream.Prefix, k), "-", "+").Result()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			for _, field := range []string{"alt_payload", "alt_min_version"} {
				if _, ok := e.Values[field]; ok {
					t.Fatalf("stream entry carries %s: %v", field, e.Values)
				}
			}
			m, err := pushstream.Decode(e.Values)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, m)
		}
	}
	return got
}

// SendForward writes the shard streams only for users online in the gateway registry. With the service private key
// configured, every online recipient gets the SB frame encrypted for its own pubkey as the only payload: there is no
// plaintext alternative and no version threshold (checked in publishedPushes), so every client version gets the
// encrypted frame.
func TestSendForwardEncryptsForEveryRecipient(t *testing.T) {
	nsec, servicePub := newKeyPair(t)
	skA, pkA := newKeyPair(t)
	skB, pkB := newKeyPair(t)
	_, offline := newKeyPair(t)
	rdb := newPushRedis(t, pkA, pkB)
	c := NewSwitchboardClient(model.Env{
		Basic:       model.Basic{MosaviServiceNesc: nsec},
		Switchboard: model.Switchboard{SwitchboardCategory: "group-chat"},
	}, &infra.SwitchboardRedis{Stream: rdb})

	// Duplicates and uppercase are sent once; offline targets are skipped.
	if err := c.SendForward(context.Background(), []string{pkA, strings.ToUpper(pkA), pkB, offline}, json.RawMessage(`{"g":1}`)); err != nil {
		t.Fatal(err)
	}
	got := publishedPushes(t, rdb)
	if len(got) != 2 {
		t.Fatalf("published %d messages, want 2 (one per online recipient): %+v", len(got), got)
	}
	recipientKeys := map[string]string{pkA: skA, pkB: skB}
	for _, m := range got {
		sk, ok := recipientKeys[m.TargetPubkey]
		if !ok {
			t.Fatalf("message for unexpected target %s", m.TargetPubkey)
		}
		delete(recipientKeys, m.TargetPubkey)
		var frame struct {
			Category   string `json:"category"`
			EncryptKey string `json:"encrypt_key"`
			Data       string `json:"data"`
		}
		if err := json.Unmarshal(m.Payload, &frame); err != nil {
			t.Fatalf("payload is not an encrypted SB frame: %s: %v", m.Payload, err)
		}
		if frame.Category != "group-chat" || frame.EncryptKey == "" || frame.Data == "" {
			t.Fatalf("payload is not an encrypted SB frame: %s", m.Payload)
		}
		plain, err := commonEncrypt.HybridDecryptAES(frame.EncryptKey, frame.Data, servicePub, sk)
		if err != nil {
			t.Fatalf("recipient cannot decrypt its frame: %v", err)
		}
		if string(plain) != `{"g":1}` {
			t.Fatalf("decrypted data = %s, want {\"g\":1}", plain)
		}
	}
}

// Without the service private key, frames are plaintext SB frames for every recipient (deployment setting, not a
// client-version rule).
func TestSendForwardWithoutServiceKeySendsPlainFrame(t *testing.T) {
	_, pk := newKeyPair(t)
	rdb := newPushRedis(t, pk)
	c := NewSwitchboardClient(model.Env{
		Switchboard: model.Switchboard{SwitchboardCategory: "group-chat"},
	}, &infra.SwitchboardRedis{Stream: rdb})

	if err := c.SendForward(context.Background(), []string{pk}, json.RawMessage(`{"g":2}`)); err != nil {
		t.Fatal(err)
	}
	got := publishedPushes(t, rdb)
	if len(got) != 1 || got[0].TargetPubkey != pk ||
		string(got[0].Payload) != `{"category":"group-chat","data":{"g":2}}` {
		t.Fatalf("published %+v, want one plaintext SB frame", got)
	}
}

// A recipient whose frame cannot be encrypted gets nothing (never a plaintext copy) and SendForward reports it; the other
// recipients still get their encrypted frames.
func TestSendForwardEncryptionFailureSendsNoPlaintext(t *testing.T) {
	nsec, _ := newKeyPair(t)
	_, good := newKeyPair(t)
	bad := strings.Repeat("f", 64) // not a valid public key: encryption for it fails
	rdb := newPushRedis(t, good, bad)
	c := NewSwitchboardClient(model.Env{
		Basic:       model.Basic{MosaviServiceNesc: nsec},
		Switchboard: model.Switchboard{SwitchboardCategory: "group-chat"},
	}, &infra.SwitchboardRedis{Stream: rdb})

	if err := c.SendForward(context.Background(), []string{bad, good}, json.RawMessage(`{"g":3}`)); err == nil {
		t.Fatal("SendForward = nil, want an error for the recipient whose frame could not be encrypted")
	}
	got := publishedPushes(t, rdb)
	if len(got) != 1 || got[0].TargetPubkey != good || strings.Contains(string(got[0].Payload), `"g":3`) {
		t.Fatalf("published %+v, want only the encrypted frame for the valid recipient", got)
	}
}

// Message bodies that SB writes to the svcstream stream enter the Incoming() read by dispatchSwitchboardMessages as they are;
// downstream goes through the shard streams.
func TestConsumesSvcstream(t *testing.T) {
	rdb := startRedis(t)
	ctx := context.Background()
	cfg := model.Env{Switchboard: model.Switchboard{SwitchboardCategory: "group-chat"}}
	c := NewSwitchboardClient(cfg, &infra.SwitchboardRedis{Stream: rdb})
	c.Start()
	t.Cleanup(c.Close)

	for deadline := time.Now().Add(5 * time.Second); rdb.HGet(ctx, svcstream.RoutesKey, "group-chat").Val() != "group-chat"; {
		if time.Now().After(deadline) {
			t.Fatal("svcstream route not registered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	body := `{"type":"presence","event":"online","pubkey":"` + strings.Repeat("a", 64) + `"}`
	if err := svcstream.Publish(ctx, rdb, "group-chat", []byte(body)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-c.Incoming():
		if string(got) != body {
			t.Fatalf("incoming = %s, want %s", got, body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("svcstream message not delivered to Incoming()")
	}
	// Offline targets are skipped without an error
	if err := c.SendForward(ctx, []string{strings.Repeat("b", 64)}, json.RawMessage(`{}`)); err != nil {
		t.Fatalf("SendForward = %v, want offline targets skipped", err)
	}
}

// startRedis starts a throwaway redis-server (same as the go-common svcstream tests); skipped when it is not available locally.
func startRedis(t *testing.T) *redisv9.Client {
	t.Helper()
	path, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server not found")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(path, "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	c := redisv9.NewClient(&redisv9.Options{Addr: fmt.Sprintf("127.0.0.1:%d", port)})
	t.Cleanup(func() { _ = c.Close() })
	for deadline := time.Now().Add(5 * time.Second); c.Ping(context.Background()).Err() != nil; {
		if time.Now().After(deadline) {
			t.Fatal("redis-server did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return c
}

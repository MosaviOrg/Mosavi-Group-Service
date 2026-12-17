package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

// A panic in a notification worker is logged at ERROR with its stack, counted as a failure, and reported once in the
// per-notification WARN summary; the call returns normally.
func TestSendSwitchboardNotificationWorkerPanicIsLogged(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()

	h := &SwitchboardHelperService{} // no Switchboard client: SendForward panics inside the worker
	targets := map[string]*MemberWithKey{
		"3f1c9a0b7d2e4f6a8c0b1d3e5f7a9c1b3d5e7f9a1c3b5d7e9f1a3c5b7d9e1f3a": {},
	}
	sent, failed := h.SendSwitchboardNotificationConcurrently(apicontext.New(), targets, map[string]string{"action": "test"})
	if sent != 0 || failed != 1 {
		t.Fatalf("sent=%d failed=%d, want 0/1", sent, failed)
	}

	panics := logs.FilterMessage("panic recovered").AllUntimed()
	if len(panics) != 1 {
		t.Fatalf("want one panic entry, got %d", len(panics))
	}
	fields := panics[0].ContextMap()
	if panics[0].Level != zapcore.ErrorLevel || fields["where"] != "switchboard notification worker" {
		t.Errorf("unexpected panic entry: %v %v", panics[0].Level, fields)
	}
	if s, _ := fields["stacktrace"].(string); !strings.Contains(s, "SendForward") {
		t.Errorf("stack should contain the panicking call: %q", s)
	}

	var warns []observer.LoggedEntry
	for _, e := range logs.AllUntimed() {
		if e.Level == zapcore.WarnLevel {
			warns = append(warns, e)
		}
	}
	if len(warns) != 1 || !strings.Contains(warns[0].Message, "failed: 1, first failure: worker panic") {
		t.Errorf("want one WARN summary naming the failure, got %v", warns)
	}
}

// The per-target lines are DEBUG; a notification with no failures writes no WARN.
func TestSendSwitchboardNotificationNoTargets(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()

	h := &SwitchboardHelperService{}
	if sent, failed := h.SendSwitchboardNotificationConcurrently(apicontext.New(), nil, nil); sent != 0 || failed != 0 {
		t.Fatalf("sent=%d failed=%d", sent, failed)
	}
	for _, e := range logs.AllUntimed() {
		if e.Level > zapcore.DebugLevel {
			t.Errorf("unexpected %v line: %q", e.Level, e.Message)
		}
	}
}

// A panic in the asynchronous broadcast goroutine is logged at ERROR with its stack; the caller is not affected.
func TestScheduleBroadcastEventListRecoversPanic(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()

	// infra.Redis without a client: the first Redis call inside the goroutine panics
	b := NewNostrEventBroadcaster(&infra.Redis{})
	evt, _ := json.Marshal(nostr.Event{ID: "evt-panic-1", Kind: 1, CreatedAt: nostr.Timestamp(time.Now().Unix())})
	b.ScheduleBroadcastEventList(apicontext.New(), []string{string(evt)})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && logs.FilterMessage("panic recovered").Len() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	panics := logs.FilterMessage("panic recovered").AllUntimed()
	if len(panics) != 1 || panics[0].ContextMap()["where"] != "nostr event broadcast" {
		t.Fatalf("want one recovered panic from the broadcast goroutine, got %v", logs.AllUntimed())
	}
}

// A panic while sending an owner transfer notification (started with go) is logged at ERROR with its stack.
func TestSendOwnerTransferNotificationRecoversPanic(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()

	cfg := model.Env{Switchboard: model.Switchboard{SwitchboardCategory: "group-chat"}}
	// Switchboard client without Redis: SendForward panics on the first Redis call
	s := &GroupOwnerTransferService{switchboardClient: &SwitchboardClient{config: cfg}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.sendOwnerTransferNotification(apicontext.New(), []string{"3f1c9a0b7d2e4f6a8c0b1d3e5f7a9c1b3d5e7f9a1c3b5d7e9f1a3c5b7d9e1f3a"}, json.RawMessage(`{"a":1}`))
	}()
	<-done

	panics := logs.FilterMessage("panic recovered").AllUntimed()
	if len(panics) != 1 || panics[0].ContextMap()["where"] != "owner transfer notification" {
		t.Fatalf("want one recovered panic, got %v", logs.AllUntimed())
	}
	if s, _ := panics[0].ContextMap()["stacktrace"].(string); !strings.Contains(s, "SendForward") {
		t.Errorf("stack should contain SendForward: %q", s)
	}
}

package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
)

// Check of the client eventList. All test data (keys, events) is generated at run time.

func newTestPubkey(t *testing.T) string {
	t.Helper()
	pk, err := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if err != nil {
		t.Fatal(err)
	}
	return pk
}

// signedEvent signs with a one-time random key (as clients do for gift wraps)
func signedEvent(t *testing.T, kind int, tags nostr.Tags) nostr.Event {
	t.Helper()
	evt := nostr.Event{Kind: kind, CreatedAt: nostr.Now(), Tags: tags, Content: "ciphertext-" + nostr.GeneratePrivateKey()[:16]}
	if err := evt.Sign(nostr.GeneratePrivateKey()); err != nil {
		t.Fatal(err)
	}
	return evt
}

// giftWrap is a gift wrap addressed to the group key public key genPub (kind 1059, p = genPub, k = 3042)
func giftWrap(t *testing.T, genPub string) nostr.Event {
	t.Helper()
	return signedEvent(t, constants.EventListKindGiftWrap, nostr.Tags{{"p", genPub}, {"k", "3042"}})
}

func eventJSON(t *testing.T, evt nostr.Event) string {
	t.Helper()
	b, err := json.Marshal(evt)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func keySet(pks ...string) func() (map[string]struct{}, error) {
	return func() (map[string]struct{}, error) {
		m := make(map[string]struct{}, len(pks))
		for _, pk := range pks {
			m[pk] = struct{}{}
		}
		return m, nil
	}
}

func TestCheckEventList(t *testing.T) {
	genPub := newTestPubkey(t)
	otherGroupPub := newTestPubkey(t)

	valid := eventJSON(t, giftWrap(t, genPub))

	tamperedContent := giftWrap(t, genPub)
	tamperedContent.Content += "x" // the id no longer matches the content

	forgedSig := giftWrap(t, genPub)
	forgedSig.PubKey = newTestPubkey(t) // claims another key: after recomputing the id the signature does not match
	forgedSig.ID = forgedSig.GetID()

	unsigned := nostr.Event{Kind: constants.EventListKindGiftWrap, PubKey: newTestPubkey(t), CreatedAt: nostr.Now(), Tags: nostr.Tags{{"p", genPub}}}
	unsigned.ID = unsigned.GetID()

	cases := []struct {
		name   string
		events []string
		want   string // expected reason of the first problem; empty = all pass
	}{
		{"valid gift wrap to this group's key", []string{valid}, ""},
		{"empty list", nil, ""},
		{"content changed after signing", []string{eventJSON(t, tamperedContent)}, "id does not match the event content"},
		{"signature of another key", []string{eventJSON(t, forgedSig)}, "invalid signature"},
		{"no signature", []string{eventJSON(t, unsigned)}, "invalid signature"},
		{"signed kind 1 note", []string{eventJSON(t, signedEvent(t, 1, nostr.Tags{{"p", genPub}}))}, "kind not allowed"},
		{"signed kind 0 profile", []string{eventJSON(t, signedEvent(t, 0, nil))}, "kind not allowed"},
		{"gift wrap to another group's key", []string{eventJSON(t, giftWrap(t, otherGroupPub))}, "p tag is not a key of this group"},
		{"gift wrap with an extra p tag", []string{eventJSON(t, signedEvent(t, constants.EventListKindGiftWrap, nostr.Tags{{"p", genPub}, {"p", otherGroupPub}}))}, "p tag is not a key of this group"},
		{"gift wrap without p tag", []string{eventJSON(t, signedEvent(t, constants.EventListKindGiftWrap, nostr.Tags{{"k", "3042"}}))}, "no p tag"},
		{"not JSON", []string{"{"}, "invalid event JSON"},
		{"event too large", []string{`{"content":"` + strings.Repeat("a", constants.EventListMaxEventBytes) + `"}`}, "event too large"},
		{"second event bad", []string{valid, eventJSON(t, tamperedContent)}, "id does not match the event content"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			problems, err := checkEventList(tc.events, keySet(genPub))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want == "" {
				if len(problems) != 0 {
					t.Fatalf("want no problems, got %+v", problems)
				}
				return
			}
			if len(problems) == 0 || problems[0].Reason != tc.want {
				t.Fatalf("want first reason %q, got %+v", tc.want, problems)
			}
		})
	}
}

func TestCheckEventListTooMany(t *testing.T) {
	genPub := newTestPubkey(t)
	events := make([]string, constants.EventListMaxCount+1)
	for i := range events {
		events[i] = eventJSON(t, giftWrap(t, genPub))
	}
	problems, err := checkEventList(events, keySet(genPub))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || problems[0].Index != -1 || problems[0].Reason != "too many events" {
		t.Fatalf("want one list problem, got %+v", problems)
	}

	problems, _ = checkEventList(events[:constants.EventListMaxCount], keySet(genPub))
	if len(problems) != 0 {
		t.Fatalf("the maximum count must pass, got %+v", problems)
	}
}

// The group keys are loaded only when a p tag has to be checked, at most once per request; a lookup error is returned
func TestCheckEventListKeyLookup(t *testing.T) {
	genPub := newTestPubkey(t)
	calls := 0
	lookup := func() (map[string]struct{}, error) {
		calls++
		return map[string]struct{}{genPub: {}}, nil
	}
	if _, err := checkEventList([]string{eventJSON(t, signedEvent(t, 1, nil))}, lookup); err != nil || calls != 0 {
		t.Fatalf("no lookup for a rejected kind: calls=%d err=%v", calls, err)
	}
	if _, err := checkEventList([]string{eventJSON(t, giftWrap(t, genPub)), eventJSON(t, giftWrap(t, genPub))}, lookup); err != nil || calls != 1 {
		t.Fatalf("lookup must run once: calls=%d err=%v", calls, err)
	}

	boom := errors.New("db down")
	if _, err := checkEventList([]string{eventJSON(t, giftWrap(t, genPub))}, func() (map[string]struct{}, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("want the lookup error, got %v", err)
	}
}

// sendNostrEventList: enforce (also the default) rejects a forged event with 6400; report and off let it through.
// No event store or broadcaster is configured, so a pass returns nil; no database is needed because the signature is
// checked before the recipients.
func TestSendNostrEventListModes(t *testing.T) {
	genPub := newTestPubkey(t)
	forged := giftWrap(t, genPub)
	forged.PubKey = newTestPubkey(t)
	forged.ID = forged.GetID()
	events := []string{eventJSON(t, forged)}

	for _, tc := range []struct {
		mode     string
		wantCode int
	}{
		{"", xerror.RequestParamsError.Code}, // not set = enforce
		{constants.EventListCheckEnforce, xerror.RequestParamsError.Code},
		{constants.EventListCheckReport, 0},
		{constants.EventListCheckOff, 0},
	} {
		t.Run("mode="+tc.mode, func(t *testing.T) {
			s := &GroupService{config: model.Env{Basic: model.Basic{EventListCheckMode: tc.mode}}}
			err := s.sendNostrEventList(apicontext.New(), nil, events, "group-"+genPub[:8])
			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("want nil, got %v", err)
				}
				return
			}
			var xe *xerror.Error
			if !errors.As(err, &xe) || xe.Code != tc.wantCode {
				t.Fatalf("want code %d, got %v", tc.wantCode, err)
			}
		})
	}
}

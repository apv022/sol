package appapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// TestSensitiveAuditBoundary exercises the actual approval dispatcher, signed
// store, and activity handler on a disposable identity, without a listener.
func TestSensitiveAuditBoundary(t *testing.T) {
	kr, err := identity.Create(t.TempDir(), "Fixture", "fixture", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	store, err := feeds.Open(feeds.Config{Dir: t.TempDir(), Self: kr, Lists: feeds.IdentityLists(kr, identity.NewCache()), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	in, err := openInbox(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sensitive := sol.ActionSpec{Name: "fixture.sensitive", Effect: sol.EffectWrite, Approval: sol.ApprovalAlways,
		Input: &sol.Schema{Properties: map[string]*sol.Schema{"value": {Secret: true}}}}
	plain := sol.ActionSpec{Name: "fixture.plain", Effect: sol.EffectWrite}
	specs := map[string]sol.ActionSpec{sensitive.Name: sensitive, plain.Name: plain}
	s := &Server{n: Node{Keyring: kr, Store: store}, log: log, events: newEventLog(), inbox: in,
		cfg: Config{Builtin: &Builtin{ID: "fixture", Spec: func(name string) (sol.ActionSpec, bool) {
			spec, ok := specs[name]
			return spec, ok
		}, Call: func(_ context.Context, c sol.ActionCall) (json.RawMessage, error) {
			if c.Action == sensitive.Name {
				return nil, sol.Errorf("unauthorized", "fixture detail")
			}
			return json.RawMessage(`{}`), nil
		}}}}
	ctx := context.Background()
	raw := json.RawMessage(`{"value":"fixture"}`)
	out, err := s.CallAs(ctx, "", sol.ActionCall{Action: sensitive.Name, Args: raw})
	if err != nil {
		t.Fatal(err)
	}
	var approval map[string]string
	if json.Unmarshal(out, &approval) != nil || approval["approval"] == "" {
		t.Fatal("missing approval")
	}
	id := approval["approval"]
	it, found := s.InboxItem(id)
	if !found || !it.SecretArgs || it.ArgsDigest != "" {
		t.Fatal("sensitive approval retained audit details")
	}
	if _, err := s.Answer(ctx, id, true); !errors.Is(err, sol.ErrUnauthorized) {
		t.Fatal("wrong approval outcome")
	}
	it, found = s.InboxItem(id)
	if !found || it.Error == nil || it.Error.Message != "action failed" || it.ArgsDigest != "" {
		t.Fatal("sensitive approval retained outcome details")
	}
	if _, err := s.CallAs(ctx, "", sol.ActionCall{Action: plain.Name, Args: raw}); err != nil {
		t.Fatal(err)
	}
	person, _ := s.me()
	entries, err := store.Read(feeds.Address(person, feeds.InternalApp, ActivityFeed), 1, 100)
	if err != nil || len(entries) != 2 {
		t.Fatalf("missing audit entries: %d, %v", len(entries), err)
	}
	for _, entry := range entries {
		var row sol.ActivityEntry
		if json.Unmarshal(entry.Body, &row) != nil {
			t.Fatal("invalid audit entry")
		}
		switch row.Action {
		case sensitive.Name:
			if row.ArgsDigest != "" || row.Result != "error: action failed" {
				t.Fatal("signed sensitive record retained details")
			}
		case plain.Name:
			if row.ArgsDigest == "" || row.Result != "ok" {
				t.Fatal("ordinary audit missing")
			}
		default:
			t.Fatal("unexpected audit entry")
		}
	}
	legacy, _ := json.Marshal(sol.ActivityEntry{Action: sensitive.Name, ArgsDigest: "legacy", Result: "legacy"})
	original, err := store.Append(feeds.InternalApp, ActivityFeed, legacy)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.activity(req{}, httptest.NewRecorder(), httptest.NewRequest("GET", "/v1/activity", nil))
	if err != nil {
		t.Fatal(err)
	}
	rows := result.([]sol.ActivityEntry)
	if len(rows) != 3 || rows[2].ArgsDigest != "" || rows[2].Result != "error: action failed" || rows[1].ArgsDigest == "" {
		t.Fatal("activity read retained legacy details or lost ordinary audit")
	}
	after, err := store.Read(feeds.Address(person, feeds.InternalApp, ActivityFeed), 1, 100)
	if err != nil || len(after) != 3 || len(original.Sig) == 0 || after[2].Hash != original.Hash || !bytes.Equal(after[2].Sig, original.Sig) || !bytes.Equal(after[2].Body, original.Body) {
		t.Fatal("activity read changed signed history")
	}
}

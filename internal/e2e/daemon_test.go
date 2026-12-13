package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/sdk/go/sol"
)

// TestInitAndAdmin: a directory holds one identity, and the CLI's admin API works.
func TestInitAndAdmin(t *testing.T) {
	d := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	if err := sold.Init(d.Dir(), sold.InitOptions{Name: "Eve", Device: "x"}); !errors.Is(err, sold.ErrExists) {
		t.Fatalf("second init: %v", err)
	}
	if _, err := sold.Start(sold.Options{Dir: t.TempDir()}); !errors.Is(err, sold.ErrNoInit) {
		t.Fatalf("start without init: %v", err)
	}
	c, err := sold.Connect(d.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var st sold.Status
	if err := c.Do(context.Background(), "GET", "/admin/v1/status", nil, &st); err != nil || st.Me.Person.Name != "Alice" || st.Me.Person.ID != d.PersonID() || len(st.Endpoints) != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	var inv struct{ Link string }
	if err := c.Do(context.Background(), "POST", "/admin/v1/invite", map[string]bool{"join": true}, &inv); err != nil || inv.Link == "" {
		t.Fatal(err)
	}
	bad, _ := sol.New(d.APIURL(), "nope")
	if _, err := bad.WhoAmI(context.Background()); !errors.Is(err, sol.ErrUnauthorized) {
		t.Fatalf("bad token: %v", err)
	}
}

// TestScopesAndApproval: the API enforces manifest scopes, and an "always" action waits for
// the person's approval, then runs.
func TestScopesAndApproval(t *testing.T) {
	d := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{}, 1)
	acts := sol.NewActions(nil)
	acts.Handle("tiny.go", func(context.Context, sol.Call) (any, error) {
		ran <- struct{}{}
		return map[string]bool{"ok": true}, nil
	})
	srv := &http.Server{Handler: acts}
	go srv.Serve(ln)
	defer srv.Close()
	m, err := sol.ParseManifest([]byte(`{"id":"tiny","version":"1","exec":"x","scopes":["actions","inbox"],
		"actions":[{"name":"tiny.go","effect":"write","approval":"always"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := d.Host.Attach(m, ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	api, _ := sol.New(d.APIURL(), tok)
	ctx := context.Background()
	if _, err := api.Append(ctx, "x", 1); !errors.Is(err, sol.ErrForbidden) {
		t.Fatalf("feeds without scope: %v", err)
	}
	if _, err := api.People(ctx); !errors.Is(err, sol.ErrForbidden) {
		t.Fatalf("people without scope: %v", err)
	}
	if _, err := api.Events(ctx, sol.EventOptions{People: true}); !errors.Is(err, sol.ErrForbidden) {
		t.Fatalf("people events without scope: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	evs, err := api.Events(cctx, sol.EventOptions{Inbox: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := api.CallAction(ctx, sol.ActionCall{Action: "tiny.go"})
	if err != nil || res.Approval == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if ev := <-evs; ev.Inbox == nil || ev.Inbox.ID != res.Approval {
		t.Fatalf("%+v", ev)
	}
	select {
	case <-ran:
		t.Fatal("ran before approval")
	default:
	}
	if _, err := d.API.Answer(ctx, res.Approval, true); err != nil {
		t.Fatal(err)
	}
	<-ran
	if ev := <-evs; ev.Inbox == nil || ev.Inbox.Answer != "approved" {
		t.Fatalf("%+v", ev)
	}
	if _, err := d.API.Answer(ctx, res.Approval, true); !errors.Is(err, sol.ErrNotFound) {
		t.Fatalf("double answer: %v", err)
	}
	// The Inbox listing never shows outputs; the requesting app gets it once (API.md §8).
	items := d.API.InboxItems()
	if len(items) != 1 || items[0].Answer != "approved" || items[0].Outcome != "ok" || items[0].Result != nil {
		t.Fatalf("%+v", items)
	}
	if mine, err := api.Inbox(ctx); err != nil || len(mine) != 1 || string(mine[0].Result) != `{"ok":true}` {
		t.Fatalf("%+v %v", mine, err)
	}
	if mine, _ := api.Inbox(ctx); len(mine) != 1 || mine[0].Result != nil {
		t.Fatalf("output handed over twice: %+v", mine)
	}
}

// TestRestartRedials: a daemon that restarts reconnects to its peers from peers.json, keeps
// its feeds, and an app's event stream resumes.
func TestRestartRedials(t *testing.T) {
	alice := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	bob := startNode(t, sold.InitOptions{Name: "Bob", Device: "desktop"}, nil)
	pairNodes(t, alice, bob)
	waitSession(t, bob, alice)
	A, B := attachDocs(t, alice), attachDocs(t, bob)
	ctx := context.Background()
	if _, err := A.Append(ctx, "tree", "one"); err != nil {
		t.Fatal(err)
	}
	if err := A.Share(ctx, sol.ShareRequest{Feed: "tree", People: []string{bob.PersonID()}}); err != nil {
		t.Fatal(err)
	}
	addr := sol.Address(alice.PersonID(), "docs", "tree")
	eventually(t, "replication", func() bool { es, _ := B.Read(ctx, addr, 0, 0); return len(es) == 1 })

	// Bob restarts on the same directory; clearnet ports change, so Alice's record of him is
	// stale, but Bob still knows Alice's address and redials.
	dir := bob.Dir()
	bob.Close()
	bob2, err := sold.Start(sold.Options{Dir: dir, InProcessApps: true, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer bob2.Close()
	waitSession(t, bob2, alice)
	B2 := attachDocs(t, bob2)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	evs, err := B2.Events(cctx, sol.EventOptions{Feeds: []string{addr}})
	if err != nil {
		t.Fatal(err)
	}
	if es, err := B2.Read(ctx, addr, 0, 0); err != nil || len(es) != 1 {
		t.Fatalf("after restart: %v %v", es, err)
	}
	if _, err := A.Append(ctx, "tree", "two"); err != nil {
		t.Fatal(err)
	}
	if ev := <-evs; ev.Entry == nil || string(ev.Entry.Body) != `"two"` {
		t.Fatalf("%+v", ev)
	}
}

// TestPairPersistsPeers: both sides of a pairing write the other's bundle to peers.json during
// the pairing handshake itself, so a device restarted right after pairing (before any other
// handshake) still knows where to redial. This once depended on a second handshake happening
// to run first.
func TestPairPersistsPeers(t *testing.T) {
	alice := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	bob := startNode(t, sold.InitOptions{Name: "Bob", Device: "phone"}, nil)
	pairNodes(t, alice, bob)
	for _, c := range []struct{ d, peer *sold.Daemon }{{alice, bob}, {bob, alice}} {
		b, err := os.ReadFile(filepath.Join(c.d.Dir(), "peers.json"))
		if err != nil || !strings.Contains(string(b), c.peer.DeviceID()) {
			t.Fatalf("%s peers.json lacks %s: %v", c.d.Dir(), c.peer.DeviceID(), err)
		}
	}
}

// TestLastSeen: when a contact goes offline its person shows when it was last connected, and
// that survives a restart of the device watching (it once was never set for people, and lived
// only in memory).
func TestLastSeen(t *testing.T) {
	alice := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	bob := startNode(t, sold.InitOptions{Name: "Bob", Device: "desktop"}, nil)
	pairNodes(t, alice, bob)
	waitSession(t, alice, bob)
	person := func(d *sold.Daemon) sold.PersonInfo {
		for _, p := range d.People() {
			if p.ID == bob.PersonID() {
				return p
			}
		}
		t.Fatal("bob is not a contact")
		return sold.PersonInfo{}
	}
	if p := person(alice); !p.Online || p.LastSeen.IsZero() {
		t.Fatalf("online contact: %+v", p)
	}
	before := time.Now()
	bob.Close()
	eventually(t, "bob offline with a last seen", func() bool {
		p := person(alice)
		return !p.Online && !p.LastSeen.Before(before.Add(-time.Second))
	})
	seen := person(alice).LastSeen

	dir := alice.Dir()
	alice.Close()
	alice2, err := sold.Start(sold.Options{Dir: dir, InProcessApps: true, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer alice2.Close()
	// A second session (a redial racing the close) may end a moment later and move it on.
	if p := person(alice2); p.Online || p.LastSeen.Before(seen) || time.Since(p.LastSeen) > time.Minute {
		t.Fatalf("after restart: %+v, want last seen %v", p, seen)
	}
}

func TestLastSeenShutdown(t *testing.T) {
	alice := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	bob := startNode(t, sold.InitOptions{Name: "Bob", Device: "desktop"}, nil)
	pairNodes(t, alice, bob)
	waitSession(t, alice, bob)
	before := time.Now().UTC()
	if err := alice.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(alice.Dir(), "lastseen.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]time.Time
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{bob.DeviceID(), bob.PersonID()} {
		if saved[id].Before(before) {
			t.Fatalf("last seen for %s = %v after shutdown, want at or after %v", id, saved[id], before)
		}
	}
}

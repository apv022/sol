package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// attach registers an app that serves h and returns its API client.
func attach(t *testing.T, d *sold.Daemon, m *sol.Manifest, h http.Handler) *sol.Client {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	tok, err := d.Host.Attach(m, ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := sol.New(d.APIURL(), tok)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A dry run is no way around an approval: an agent's dry run of a read is filed like the read,
// and one of an action with a secret argument is refused before the app sees it.
func TestDryRunNeedsApproval(t *testing.T) {
	ctx := context.Background()
	var got sync.Map
	d := startVaultNode(t, t.TempDir(), true, &got)
	t.Cleanup(func() { d.Close() })
	ag, err := sold.ConnectAgent(d.Dir(), newAgent(t, d, "helper", "vault.*"))
	if err != nil {
		t.Fatal(err)
	}
	var out json.RawMessage
	call := func(action, args string) error {
		out = nil
		return ag.Do(ctx, "POST", "/agent/v1/actions/call", sol.ActionCall{Action: action, Args: json.RawMessage(args), DryRun: true}, &out)
	}
	if err := call("vault.get", `{"name":"bank"}`); err != nil || !strings.Contains(string(out), `"approval"`) || strings.Contains(string(out), outputPW) {
		t.Fatalf("dry run of a secret read: %s %v", out, err)
	}
	if err := call("vault.unlock", `{"password":"guess"}`); errCode(err) != "forbidden" {
		t.Fatalf("dry run with a secret argument: %s %v", out, err)
	}
	for _, a := range []string{"vault.get", "vault.unlock"} {
		if v, ok := got.Load(a); ok {
			t.Fatalf("%s reached the app without approval: %v", a, v)
		}
	}
	// A change without secrets may still be described without one.
	if err := call("vault.note", `{"text":"hi"}`); err != nil || strings.Contains(string(out), `"approval"`) {
		t.Fatalf("dry run of a plain change: %s %v", out, err)
	}
	// The person's own calls are theirs.
	admin, err := sold.Connect(d.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Do(ctx, "POST", "/admin/v1/actions/call", sol.ActionCall{Action: "vault.get", Args: json.RawMessage(`{}`), DryRun: true}, &out); err != nil || !strings.Contains(string(out), outputPW) {
		t.Fatalf("the person's own call: %s %v", out, err)
	}
}

// Another app needs an approval for an action that returns a secret, though it changes nothing,
// and the actions scope to ask for one.
func TestCrossAppSecretNeedsApproval(t *testing.T) {
	ctx := context.Background()
	var got sync.Map
	d := startVaultNode(t, t.TempDir(), true, &got)
	t.Cleanup(func() { d.Close() })
	other := attach(t, d, &sol.Manifest{ID: "other", Name: "Other", Version: "1", Exec: "x", Scopes: []string{"actions", "inbox"}}, http.NotFoundHandler())
	for _, dry := range []bool{false, true} {
		res, err := other.CallAction(ctx, sol.ActionCall{Action: "vault.get", Args: json.RawMessage(`{"name":"bank"}`), DryRun: dry})
		if err != nil || res.Approval == "" || strings.Contains(string(res.Output), outputPW) {
			t.Fatalf("dry=%v: %+v %v", dry, res, err)
		}
	}
	if _, ok := got.Load("vault.get"); ok {
		t.Fatal("the action ran without approval")
	}
	ask := sol.InboxPost{Kind: "approval", Title: "Tidy up", Action: &sol.ActionCall{Action: "vault.note", Args: json.RawMessage(`{"text":"x"}`)}}
	if _, err := other.PostInbox(ctx, ask); err != nil {
		t.Fatalf("an approval with the actions scope: %v", err)
	}
	quiet := attach(t, d, &sol.Manifest{ID: "quiet", Name: "Quiet", Version: "1", Exec: "x", Scopes: []string{"inbox"}}, http.NotFoundHandler())
	if _, err := quiet.PostInbox(ctx, ask); errCode(err) != "forbidden" {
		t.Fatalf("an approval without the actions scope: %v", err)
	}
	ask.Action.Action = "sol.devices.set"
	if _, err := quiet.PostInbox(ctx, ask); errCode(err) != "forbidden" {
		t.Fatalf("Sol's own action without the actions scope: %v", err)
	}
	// Waiting approvals are bounded per requester.
	ask.Action.Action = "vault.note"
	var err error
	for i := 0; i < 200 && err == nil; i++ {
		_, err = other.PostInbox(ctx, ask)
	}
	if errCode(err) != "unavailable" {
		t.Fatalf("200 waiting approvals: %v", err)
	}
}

// What changes my devices, my contacts or how Sol connects needs approval for an agent.
func TestAgentCoreActionsNeedApproval(t *testing.T) {
	d := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	ag, err := sold.ConnectAgent(d.Dir(), newAgent(t, d, "helper", "sol.*"))
	if err != nil {
		t.Fatal(err)
	}
	for action, args := range map[string]string{
		"sol.devices.set":        `{"device":"laptop","name":"x"}`,
		"sol.people.set":         `{"person":"bob","privacy":"buddy"}`,
		"sol.transports.enable":  `{"name":"tor"}`,
		"sol.transports.disable": `{"name":"clearnet"}`,
		"sol.nearby":             `{"state":"off"}`,
		"sol.apps.unfollow":      `{"channel":"x"}`,
	} {
		var out json.RawMessage
		err := ag.Do(context.Background(), "POST", "/agent/v1/actions/call", sol.ActionCall{Action: action, Args: json.RawMessage(args)}, &out)
		if err != nil || !strings.Contains(string(out), `"approval"`) {
			t.Errorf("%s as agent: %s %v", action, out, err)
		}
	}
	if code, out := do(t, ag, "sol.profile.avatar", "--path", "/no/such/file", "--dry-run"); code != 0 {
		t.Errorf("a dry run looked at the file: %d %s", code, out)
	}
}

// An app dials only itself on my own devices, and never a path that cleans to /_sol/.
func TestOwnDeviceDial(t *testing.T) {
	ctx := context.Background()
	d := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		_, _ = c.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\nhi"))
		c.Close()
	})
	one := attach(t, d, &sol.Manifest{ID: "one", Name: "One", Version: "1", Exec: "x", Scopes: []string{"dial"}}, echo)
	attach(t, d, &sol.Manifest{ID: "two", Name: "Two", Version: "1", Exec: "x"}, echo)
	me := d.PersonID()
	c, err := one.Dial(ctx, sol.DialRequest{Person: me, App: "one", Path: "/s"})
	if err != nil {
		t.Fatalf("dialing itself: %v", err)
	}
	if b, _ := io.ReadAll(c); string(b) != "hi" {
		t.Fatalf("stream: %q", b)
	}
	c.Close()
	if _, err := one.Dial(ctx, sol.DialRequest{Person: me, App: "two", Path: "/s"}); errCode(err) != "forbidden" {
		t.Fatalf("dialing another app of mine: %v", err)
	}
	other := make([]byte, identity.RefSize)
	if _, err := one.Dial(ctx, sol.DialRequest{Person: me, Device: identity.ID(other), App: "two", Path: "/s"}); errCode(err) != "forbidden" {
		t.Fatalf("dialing another app on my other device: %v", err)
	}
	for _, p := range []string{"/x/../_sol/actions/one.go", "//_sol/actions/one.go", "/%5fsol/x", "/x/%2e%2e/_sol"} {
		if _, err := one.Dial(ctx, sol.DialRequest{Person: me, App: "one", Path: p}); errCode(err) != "bad_request" {
			t.Errorf("dial %q: %v", p, err)
		}
	}
}

// The password vault's feeds are not readable by an app that lists them in its manifest.
func TestVaultFeedsAreNotReadable(t *testing.T) {
	d := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	for _, id := range []string{"raypass", "solcrypt"} {
		m := &sol.Manifest{ID: "nosy", Name: "Nosy", Version: "1", Exec: "x", Scopes: []string{"feeds"}, Reads: []string{id}}
		if err := d.Host.Validate(m, ""); err == nil {
			t.Errorf("a manifest that reads %s was accepted", id)
		}
	}
	// One that got in before that rule still reads nothing.
	if _, err := d.Store.Append("raypass", "vault", []byte(`{"x":1}`)); err != nil {
		t.Fatal(err)
	}
	c := attach(t, d, &sol.Manifest{ID: "nosy", Name: "Nosy", Version: "1", Exec: "x", Scopes: []string{"feeds"}, Reads: []string{"raypass"}}, http.NotFoundHandler())
	if es, err := c.Read(context.Background(), sol.Address(d.PersonID(), "raypass", "vault"), 1, 10); errCode(err) != "forbidden" {
		t.Fatalf("read %d entries, %v", len(es), err)
	}
}

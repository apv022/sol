package e2e

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/sol/internal/apphost"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/sdk/go/sol/soltest"
)

// startNode initialises and starts a real daemon in a temporary directory, on clearnet over
// loopback, with the given builtins running in process.
func startNode(t *testing.T, o sold.InitOptions, builtins map[string]apphost.Builtin) *sold.Daemon {
	t.Helper()
	return startGated(t, o, builtins, nil)
}

// startGated is startNode with the device's network behind g (nil: always on).
func startGated(t *testing.T, o sold.InitOptions, builtins map[string]apphost.Builtin, g *gate) *sold.Daemon {
	t.Helper()
	dir := t.TempDir()
	o.Config = sold.Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "SolDrive"),
		Transports: []sold.TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}
	o.Builtins = builtins
	if err := sold.Init(dir, o); err != nil {
		t.Fatal(err)
	}
	// The test is the daemon's own OS user on every OS (macOS has no lookup yet), so its plain
	// HTTP clients are signed in on app origins as a browser of that user would be.
	so := sold.Options{Dir: dir, Builtins: builtins, InProcessApps: true, Log: slog.New(slog.DiscardHandler),
		SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil }}
	if g != nil {
		so.WrapTransport = g.wrap
		t.Cleanup(g.close)
	}
	d, err := sold.Start(so)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// joinNode starts a fresh device and joins it to admin's person.
func joinNode(t *testing.T, admin *sold.Daemon, builtins map[string]apphost.Builtin) *sold.Daemon {
	t.Helper()
	return joinGated(t, admin, builtins, nil)
}

// joinGated is joinNode with the new device's network behind g.
func joinGated(t *testing.T, admin *sold.Daemon, builtins map[string]apphost.Builtin, g *gate) *sold.Daemon {
	t.Helper()
	d := startGated(t, sold.InitOptions{Join: true}, builtins, g)
	link, err := admin.Invite(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Pair(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	return d
}

// pairNodes makes b a contact of a (b redeems a's pair link).
func pairNodes(t *testing.T, a, b *sold.Daemon) {
	t.Helper()
	link, err := a.Invite(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Pair(context.Background(), link); err != nil {
		t.Fatal(err)
	}
}

// waitSession waits until a holds a session with b's device.
func waitSession(t *testing.T, a, b *sold.Daemon) {
	t.Helper()
	dev, _ := identity.ParseID(b.DeviceID())
	eventually(t, "a session", func() bool { _, ok := a.Sessions.Session(dev); return ok })
}

// attachDocs serves the soltest docs app next to d and returns the API as that app sees it.
func attachDocs(t *testing.T, d *sold.Daemon) sol.API {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: soltest.Handler()}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	tok, err := d.Host.Attach(soltest.ParsedManifest(), ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := sol.New(d.APIURL(), tok)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// realWorld is the soltest World over four real daemons: Alice's laptop and phone, Bob and
// Carol, all on clearnet over loopback, in this process. Each device's network is behind a
// gate, so the offline scenarios take real devices off the network and back.
func realWorld(t *testing.T) *soltest.World {
	gates := map[*sold.Daemon]*gate{}
	gated := func(start func(*gate) *sold.Daemon) *sold.Daemon {
		g := newGate()
		d := start(g)
		gates[d] = g
		return d
	}
	laptop := gated(func(g *gate) *sold.Daemon {
		return startGated(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil, g)
	})
	phone := gated(func(g *gate) *sold.Daemon { return joinGated(t, laptop, nil, g) })
	bob := gated(func(g *gate) *sold.Daemon {
		return startGated(t, sold.InitOptions{Name: "Bob", Device: "desktop"}, nil, g)
	})
	carol := gated(func(g *gate) *sold.Daemon {
		return startGated(t, sold.InitOptions{Name: "Carol", Device: "desktop"}, nil, g)
	})
	setOnline := func(d *sold.Daemon, on bool) {
		gates[d].set(on)
		if on {
			d.NetworkChanged("back online") // as the OS would say: redial now
		}
	}
	pairNodes(t, laptop, bob)
	pairNodes(t, laptop, carol)
	waitSession(t, laptop, phone)
	waitSession(t, phone, laptop)
	waitSession(t, laptop, bob)
	waitSession(t, bob, laptop)
	waitSession(t, laptop, carol)
	waitSession(t, carol, laptop)
	bp, _ := identity.ParseID(bob.PersonID())
	cp, _ := identity.ParseID(carol.PersonID())
	eventually(t, "the phone to learn the contacts", func() bool {
		return phone.Contacts.IsContact(bp) && phone.Contacts.IsContact(cp)
	})
	byPerson := map[string]*sold.Daemon{laptop.PersonID(): laptop, bob.PersonID(): bob, carol.PersonID(): carol}
	devicesOf := map[string][]*sold.Daemon{laptop.PersonID(): {laptop, phone}, bob.PersonID(): {bob}, carol.PersonID(): {carol}}
	apis := map[*sold.Daemon]sol.API{laptop: attachDocs(t, laptop), phone: attachDocs(t, phone), bob: attachDocs(t, bob), carol: attachDocs(t, carol)}
	w := &soltest.World{
		A: apis[laptop], A2: apis[phone], B: apis[bob], C: apis[carol],
		SetOnline: func(p string, on bool) {
			for _, d := range devicesOf[p] {
				setOnline(d, on)
			}
		},
		SetDeviceOnline: func(api sol.API, on bool) {
			for d, a := range apis {
				if a == api {
					setOnline(d, on)
				}
			}
		},
		AliceID: laptop.PersonID(), BobID: bob.PersonID(), CarolID: carol.PersonID(),
		Pinned: func(p, h string) bool { return byPerson[p].Pins.Pinned(strings.TrimPrefix(h, "sha256:")) },
		Answer: func(p, id string, ok bool) error {
			_, err := byPerson[p].API.Answer(context.Background(), id, ok)
			return err
		},
		InboxKinds: func(p string) []string {
			var out []string
			for _, it := range byPerson[p].API.InboxItems() {
				out = append(out, it.Kind)
			}
			return out
		},
	}
	return w
}

// TestConformance runs the app API conformance suite (sdk/go/sol/soltest, the same scenarios
// memsol passes) through the real sol.Client against real daemons.
func TestConformance(t *testing.T) {
	soltest.Timeout = 20 * time.Second
	soltest.Run(t, realWorld)
}

func TestDeviceInbox(t *testing.T) {
	w := realWorld(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	phone, _ := w.A2.WhoAmI(ctx)
	other, _ := w.B.WhoAmI(ctx)
	events, err := w.A2.Events(ctx, sol.EventOptions{Inbox: true})
	if err != nil {
		t.Fatal(err)
	}
	p := sol.InboxPost{Kind: "notice", To: "self", Title: "Finished", Device: phone.Device.ID, Thread: "chat-1", Event: "task-1"}
	for _, bad := range []string{"unknown", other.Device.ID} {
		q := p
		q.Device = bad
		if _, err := w.A.PostInbox(ctx, q); !errors.Is(err, sol.ErrNotFound) {
			t.Fatal(err)
		}
	}
	q := p
	q.To = w.BobID
	if _, err := w.A.PostInbox(ctx, q); !errors.Is(err, sol.ErrBadRequest) {
		t.Fatal(err)
	}
	send := func() string {
		t.Helper()
		r, err := w.A.PostInbox(ctx, p)
		if err != nil || r.Device != p.Device {
			t.Fatal(r, err)
		}
		return r.ID
	}
	check := func(id string) {
		t.Helper()
		select {
		case e := <-events:
			if e.Inbox == nil || e.Inbox.ID != id {
				t.Fatal(e)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	id := send()
	check(id)
	if send() != id {
		t.Fatal("duplicate")
	}
	if a, e := w.A.Inbox(ctx); e != nil || len(a) != 0 {
		t.Fatal(a, e)
	}
	if a, e := w.A2.Inbox(ctx); e != nil || len(a) != 1 || a[0].From != "" || a[0].Thread != p.Thread {
		t.Fatal(a, e)
	}
	w.SetDeviceOnline(w.A2, false)
	p.Event = "task-2"
	if _, err := w.A.PostInbox(ctx, p); !errors.Is(err, sol.ErrUnavailable) {
		t.Fatal(err)
	}
	w.SetDeviceOnline(w.A2, true)
	eventually(t, "phone reconnect", func() bool {
		r, err := w.A.PostInbox(ctx, p)
		if err != nil {
			return false
		}
		id = r.ID
		return true
	})
	check(id)
}

func TestVaultTransition(t *testing.T) {
	d := startNode(t, sold.InitOptions{Name: "Owner", Device: "desktop"}, nil)
	ctx := context.Background()
	attach := func(id string, scopes ...string) sol.API {
		tok, e := d.Host.Attach(&sol.Manifest{ID: id, Version: "1", Exec: id, Scopes: scopes}, "127.0.0.1:1")
		if e != nil {
			t.Fatal(e)
		}
		c, e := sol.New(d.APIURL(), tok)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	old := attach("raypass", "feeds")
	first, e := old.Append(ctx, "keys", map[string]int{"v": 1})
	if e != nil {
		t.Fatal(e)
	}
	if _, e := d.Host.Attach(&sol.Manifest{ID: "solcrypt", Version: "1", Exec: "solcrypt"}, ""); e == nil {
		t.Fatal("two writers")
	}
	remove := func(id string) {
		if e := d.Host.Remove(id); e != nil {
			t.Fatal(e)
		}
	}
	remove("raypass")
	if _, e := old.Append(ctx, "keys", 1); e == nil {
		t.Fatal("old token")
	}
	unscoped := attach("solcrypt", "feeds")
	if _, e := unscoped.Append(ctx, "keys", 1); e == nil {
		t.Fatal("unscoped")
	}
	remove("solcrypt")
	a := attach("solcrypt", "feeds", "raypass-v1")
	if _, e := a.Append(ctx, "other", 1); e == nil {
		t.Fatal("other feed")
	}
	es, e := a.Read(ctx, first.Feed, 1, 10)
	if e != nil || len(es) != 1 || es[0].Hash != first.Hash {
		t.Fatal(es, e)
	}
	next, e := a.Append(ctx, "keys", map[string]int{"v": 2})
	if e != nil || next.Prev != first.Hash {
		t.Fatal(next, e)
	}
	remove("solcrypt")
	back := attach("raypass", "feeds")
	es, e = back.Read(ctx, first.Feed, 1, 10)
	if e != nil || len(es) != 2 || es[1].Hash != next.Hash {
		t.Fatal(es, e)
	}
}

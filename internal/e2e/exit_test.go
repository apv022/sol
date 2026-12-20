package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/transport"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// Two synthetic "public internet" hosts that live on the Anchor's side of the tunnel. A fetch
// from the client's host stack that reaches them proves the packet crossed the tunnel.
var (
	exitPub4 = netip.MustParseAddr("198.51.100.10")
	exitPub6 = netip.MustParseAddr("2001:db8:100::10")
)

// fakeExitClient plays the client's OS: a user-space stack stands in for the kernel, so the
// test's "programs" dial as host programs would. It records the guard and capture state.
type fakeExitClient struct {
	mu       sync.Mutex
	host     *netstack.Net
	guarded  bool
	switched bool
	log      []string
	failOpen bool
}

func (f *fakeExitClient) note(s string) { f.log = append(f.log, s) }

func (f *fakeExitClient) Available() string { return "" }
func (f *fakeExitClient) Guard(p netip.Prefix) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.Bits() != 48 {
		return errors.New("guard without the private /48")
	}
	f.guarded = true
	f.note("guard")
	return nil
}
func (f *fakeExitClient) Guarded() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guarded, nil
}
func (f *fakeExitClient) Open(a transport.ExitAssignment) (tun.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.guarded {
		return nil, errors.New("open without the guard")
	}
	if f.failOpen {
		return nil, errors.New("injected open failure")
	}
	dev, h, err := netstack.CreateNetTUN([]netip.Addr{a.Client4.Addr(), a.Client6.Addr()}, nil, transport.ExitMTU)
	if err != nil {
		return nil, err
	}
	f.host = h
	f.note("open")
	return &idemDev{Device: dev}, nil
}
func (f *fakeExitClient) Switch(transport.ExitAssignment) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.guarded {
		return errors.New("switch without the guard")
	}
	f.switched = true
	f.note("switch")
	return nil
}
func (f *fakeExitClient) Health() string { return "" }
func (f *fakeExitClient) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.switched = false
	f.note("close")
	return nil
}
func (f *fakeExitClient) Unguard() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.switched {
		return errors.New("unguard with capture still up")
	}
	f.guarded = false
	f.note("unguard")
	return nil
}
func (f *fakeExitClient) state() (bool, bool, *netstack.Net) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guarded, f.switched, f.host
}

// fakeExitAnchor plays the Anchor's OS: its stack owns the tunnel address and the two public
// hosts, whose web server answers with the source address it saw.
type fakeExitAnchor struct {
	mu     sync.Mutex
	served map[int]transport.ExitAssignment
	closed int
}

func (f *fakeExitAnchor) Available() string                   { return "" }
func (f *fakeExitAnchor) CheckHomeLAN(s []netip.Prefix) error { return nil }
func (f *fakeExitAnchor) Cleanup() error                      { return nil }
func (f *fakeExitAnchor) Serve(slot int, a transport.ExitAssignment) (tun.Device, func() error, error) {
	dev, n, err := netstack.CreateNetTUN([]netip.Addr{a.Anchor4, a.Anchor6, exitPub4, exitPub6}, nil, transport.ExitMTU)
	if err != nil {
		return nil, nil, err
	}
	var lns []net.Listener
	for _, ip := range []netip.Addr{exitPub4, exitPub6} {
		ln, err := n.ListenTCPAddrPort(netip.AddrPortFrom(ip, 80))
		if err != nil {
			return nil, nil, err
		}
		lns = append(lns, ln)
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			fmt.Fprint(w, "src="+host)
		}))
	}
	f.mu.Lock()
	if f.served == nil {
		f.served = map[int]transport.ExitAssignment{}
	}
	f.served[slot] = a
	f.mu.Unlock()
	return &idemDev{Device: dev}, func() error {
		for _, ln := range lns {
			ln.Close()
		}
		f.mu.Lock()
		delete(f.served, slot)
		f.closed++
		f.mu.Unlock()
		return nil
	}, nil
}
func (f *fakeExitAnchor) live() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.served)
}

type exitStatusJSON struct {
	Available bool   `json:"available"`
	Mode      string `json:"mode"`
	Anchor    string `json:"anchor"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Guard     bool   `json:"guard"`
	Handshake string `json:"handshake"`
	Tunnel    *struct {
		Address4 string   `json:"address4"`
		DNS      []string `json:"dns"`
	} `json:"tunnel"`
	HomeLAN *struct {
		Requested bool     `json:"requested"`
		Routes    []string `json:"routes"`
	} `json:"home_lan"`
	Serve struct {
		Available bool     `json:"available"`
		Anchor    bool     `json:"anchor"`
		Offer     bool     `json:"offer"`
		HomeLAN   []string `json:"home_lan"`
		Clients   []struct {
			Device    string `json:"device"`
			HomeLAN   bool   `json:"home_lan"`
			Connected bool   `json:"connected"`
		} `json:"clients"`
	} `json:"serve"`
}

func exitDo(t *testing.T, d *sold.Daemon, args map[string]any) (exitStatusJSON, error) {
	t.Helper()
	var st exitStatusJSON
	err := admin(t, d)("POST", "/admin/v1/actions/call", map[string]any{"action": "sol.solnet.exit", "args": args}, &st)
	return st, err
}

func exitOK(t *testing.T, d *sold.Daemon, args map[string]any) exitStatusJSON {
	t.Helper()
	st, err := exitDo(t, d, args)
	if err != nil {
		t.Fatalf("exit %v: %v", args, err)
	}
	return st
}

// fetchVia fetches http://ip/ from the client's host stack and returns the body ("src=...").
func fetchVia(h *netstack.Net, ip netip.Addr) (string, error) {
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		return h.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(ip, 80))
	}}}
	host := ip.String()
	if ip.Is6() {
		host = "[" + host + "]"
	}
	resp, err := c.Get("http://" + host + "/")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

// TestExitThroughAnchor: only an authorized client of an Anchor that offers the exit gets a
// tunnel; its public IPv4 and IPv6 traffic crosses the tunnel with its assigned source; a
// failed first "on" changes nothing; revocation blocks the client with the guard kept; a new
// authorization lets it recover; Off removes the guard; removing the client from the signed
// list deletes its authorization for good.
func TestExitThroughAnchor(t *testing.T) {
	m := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	anchor, client := joinNode(t, m, nil), joinNode(t, m, nil)
	eventually(t, "every signed list has three devices", func() bool {
		return len(m.Devices()) == 3 && len(anchor.Devices()) == 3 && len(client.Devices()) == 3
	})
	co, ao := &fakeExitClient{}, &fakeExitAnchor{}
	client.SetExitPlatform(co, &fakeExitAnchor{})
	anchor.SetExitPlatform(&fakeExitClient{}, ao)
	m.SetExitPlatform(&fakeExitClient{}, &fakeExitAnchor{})
	aid, cid := anchor.DeviceID(), client.DeviceID()
	eventually(t, "the client has a session with the Anchor", func() bool { return hasSession(client, aid) })

	// An ordinary device is neither an exit nor can it offer one.
	if _, err := exitDo(t, client, map[string]any{"operation": "on", "device": aid}); err == nil || !strings.Contains(err.Error(), "not an Anchor") {
		t.Fatalf("exit through a non-Anchor: %v", err)
	}
	if _, err := exitDo(t, anchor, map[string]any{"operation": "offer"}); err == nil {
		t.Fatal("a device without the Anchor role offered the exit")
	}
	if err := admin(t, m)("POST", "/admin/v1/actions/call", map[string]any{"action": "sol.devices.set", "args": map[string]any{"device": aid, "anchor": "on"}}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the Anchor flag reaches both", func() bool {
		return exitOK(t, anchor, map[string]any{"operation": "status"}).Serve.Anchor && anchorOf(client, aid)
	})

	// Not offered, then offered but not authorized: refused, and nothing is left behind.
	for i, prep := range []map[string]any{nil, {"operation": "offer", "subnets": "10.77.0.0/24"}} {
		if prep != nil {
			exitOK(t, anchor, prep)
		}
		if _, err := exitDo(t, client, map[string]any{"operation": "on", "device": aid}); err == nil {
			t.Fatalf("%d: unauthorized exit accepted", i)
		}
		st := exitOK(t, client, map[string]any{"operation": "status"})
		if g, s, _ := co.state(); g || s || st.Mode != "off" || st.State != "off" || st.Guard {
			t.Fatalf("%d: refused on left state: guard %v switched %v %+v", i, g, s, st)
		}
	}
	if ao.live() != 0 {
		t.Fatal("the Anchor served an unauthorized client")
	}

	// Authorized (without home access): active, both families cross with the assigned source.
	if st := exitOK(t, anchor, map[string]any{"operation": "authorize", "device": cid}); len(st.Serve.Clients) != 1 || st.Serve.Clients[0].HomeLAN {
		t.Fatalf("authorize: %+v", st.Serve)
	}
	st := exitOK(t, client, map[string]any{"operation": "on", "device": aid, "home_lan": "on"})
	if st.Mode != "anchor" || st.State != "active" || !st.Guard || st.Handshake != "recent" || st.Tunnel == nil || len(st.HomeLAN.Routes) != 0 {
		t.Fatalf("on: %+v", st)
	}
	_, _, h := co.state()
	for _, ip := range []netip.Addr{exitPub4, exitPub6} {
		body, err := fetchVia(h, ip)
		want := "src=" + st.Tunnel.Address4
		if ip.Is6() {
			want = "src=fd90::2"
		}
		if err != nil || body != want {
			t.Fatalf("public %s through the tunnel: %q %v, want %q", ip, body, err, want)
		}
	}
	if a := exitOK(t, anchor, map[string]any{"operation": "status"}); len(a.Serve.Clients) != 1 || !a.Serve.Clients[0].Connected {
		t.Fatalf("Anchor status: %+v", a.Serve)
	}
	// Agents and apps cannot change the exit (only the local admin API can).
	var dummy json.RawMessage
	if err := admin(t, client)("POST", "/admin/v1/actions/call", map[string]any{"action": "sol.solnet.exit", "args": map[string]any{"operation": "bogus"}}, &dummy); err == nil {
		t.Fatal("unknown operation accepted")
	}

	// Home access needs the owner's authorization for it, not just exit on.
	exitOK(t, anchor, map[string]any{"operation": "authorize", "device": cid, "home_lan": "on"})
	eventually(t, "the client reconnects with home routes", func() bool {
		st := exitOK(t, client, map[string]any{"operation": "status"})
		return st.State == "active" && len(st.HomeLAN.Routes) == 1 && st.HomeLAN.Routes[0] == "10.77.0.0/24"
	})
	// The owner withdraws the offered subnet: the client keeps its grant but loses the route.
	exitOK(t, anchor, map[string]any{"operation": "offer"})
	eventually(t, "withdrawing the offered subnet drops the home routes", func() bool {
		st := exitOK(t, client, map[string]any{"operation": "status"})
		return st.State == "active" && len(st.HomeLAN.Routes) == 0
	})
	exitOK(t, anchor, map[string]any{"operation": "offer", "subnets": "10.77.0.0/24"})
	eventually(t, "offering it again brings them back", func() bool {
		st := exitOK(t, client, map[string]any{"operation": "status"})
		return st.State == "active" && len(st.HomeLAN.Routes) == 1
	})
	exitOK(t, anchor, map[string]any{"operation": "authorize", "device": cid, "home_lan": "off"})
	eventually(t, "narrowing home access drops the home routes", func() bool {
		st := exitOK(t, client, map[string]any{"operation": "status"})
		return st.State == "active" && len(st.HomeLAN.Routes) == 0
	})

	// Revocation: the tunnel ends at once, the client stays blocked behind its guard.
	exitOK(t, anchor, map[string]any{"operation": "revoke", "device": cid})
	eventually(t, "the revoked client is blocked", func() bool {
		st := exitOK(t, client, map[string]any{"operation": "status"})
		g, s, _ := co.state()
		return st.State == "blocked" && st.Mode == "anchor" && st.Guard && g && !s
	})
	if _, err := fetchVia(h, exitPub4); err == nil {
		t.Fatal("traffic still crossed after revocation")
	}
	time.Sleep(2 * time.Second) // retries meanwhile must not get through
	if st := exitOK(t, client, map[string]any{"operation": "status"}); st.State != "blocked" || ao.live() != 0 {
		t.Fatalf("revoked client recovered on its own: %+v", st)
	}
	// A new explicit authorization: the client recovers by itself (its mode is still on).
	exitOK(t, anchor, map[string]any{"operation": "authorize", "device": cid})
	eventually(t, "the client recovers after a new authorization", func() bool {
		return exitOK(t, client, map[string]any{"operation": "status"}).State == "active"
	})

	// Off: tunnel closed, capture and guard removed, mode off.
	st = exitOK(t, client, map[string]any{"operation": "off"})
	if g, s, _ := co.state(); g || s || st.Mode != "off" || st.State != "off" {
		t.Fatalf("off: guard %v switched %v %+v", g, s, st)
	}
	eventually(t, "the Anchor drops the tunnel after off", func() bool { return ao.live() == 0 })

	// Removing the client from the signed list deletes its authorization for good.
	if err := m.RemoveDevice(cid); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the Anchor forgets the removed client", func() bool {
		return len(exitOK(t, anchor, map[string]any{"operation": "status"}).Serve.Clients) == 0
	})
}

// hasSession reports whether d has a live session with device id.
func hasSession(d *sold.Daemon, id string) bool {
	ref, err := identity.ParseID(id)
	if err != nil {
		return false
	}
	_, ok := d.Sessions.Session(ref)
	return ok
}

// anchorOf reports whether d's device list marks id an Anchor.
func anchorOf(d *sold.Daemon, id string) bool {
	for _, dv := range d.Devices() {
		if dv.ID == id {
			return dv.Anchor
		}
	}
	return false
}

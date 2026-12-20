package daemon

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/internal/transport"
	"github.com/apv022/sol/sdk/go/sol"
	"golang.zx2c4.com/wireguard/tun"
)

// TestExitGrantPolicy: only an Anchor in the current signed list serves, only a paired sibling
// (never a contact, never itself), and only with the local per-client entry.
func TestExitGrantPolicy(t *testing.T) {
	now := time.Now()
	client, err := identity.Create(t.TempDir(), "Alice", "Phone", now)
	if err != nil {
		t.Fatal(err)
	}
	add := func(flags uint64) *identity.Keyring {
		d, e := identity.NewDevice(t.TempDir(), now)
		if e != nil {
			t.Fatal(e)
		}
		dl, e := client.AddDevice(d.DeviceKey(), d.PairKey(), "device", flags, now.Add(time.Second))
		if e != nil {
			t.Fatal(e)
		}
		b, e := client.Bundle()
		if e != nil {
			t.Fatal(e)
		}
		if e = d.Adopt(b.Person, dl); e != nil {
			t.Fatal(e)
		}
		return d
	}
	ordinary := add(0)
	anchor := add(identity.FlagAnchor)
	peer := func(k *identity.Keyring) session.Peer {
		return session.Peer{Person: k.Person(), Device: k.DevicePublic(), Relation: session.Self}
	}
	grant := exitGrant{Enabled: true, ClientID: identity.ID(client.DevicePublic())}
	contact := peer(client)
	contact.Relation = session.Contact
	stranger, err := identity.Create(t.TempDir(), "Mallory", "Laptop", now)
	if err != nil {
		t.Fatal(err)
	}
	if !grant.permits(anchor, peer(client)) {
		t.Fatal("authorized sibling refused")
	}
	for name, ok := range map[string]bool{
		"ordinary device serving": grant.permits(ordinary, peer(client)),
		"contact":                 grant.permits(anchor, contact),
		"other sibling":           grant.permits(anchor, peer(ordinary)),
		"no local entry":          (exitGrant{}).permits(anchor, peer(client)),
		"unpaired stranger":       (exitGrant{Enabled: true, ClientID: identity.ID(stranger.DevicePublic())}).permits(anchor, peer(stranger)),
		"itself":                  (exitGrant{Enabled: true, ClientID: identity.ID(anchor.DevicePublic())}).permits(anchor, peer(anchor)),
	} {
		if ok {
			t.Errorf("%s permitted", name)
		}
	}
}

// TestExitInNormalBuild: the normal build lists the exit action and reports it in Solnet status
// with an honest availability; with no verified OS layer, changes return not_implemented.
func TestExitInNormalBuild(t *testing.T) {
	d := testDaemon(t)
	found := false
	for _, a := range solActions().Actions {
		found = found || a.Name == "sol.solnet.exit"
	}
	if !found {
		t.Fatal("sol.solnet.exit missing from the manifest")
	}
	d.SetExitPlatform(exitUnavailable("test platform"), exitUnavailable("test platform"))
	st := d.solnetStatus().Exit
	if st.Available || st.Unavailable != "test platform" || st.Mode != "off" || st.State != "off" || st.Serve.Available {
		t.Fatalf("status %+v", st)
	}
	b, _ := json.Marshal(d.solnetStatus())
	if !strings.Contains(string(b), `"exit":{"available":false`) {
		t.Fatalf("status JSON lacks the exit object: %s", b)
	}
	for _, op := range []string{"on", "offer", "authorize"} {
		_, err := d.changeExit(t.Context(), map[string]string{"operation": op, "device": "x"}, false)
		var se *sol.Error
		if !errors.As(err, &se) || se.Code != "not_implemented" {
			t.Fatalf("%s: %v", op, err)
		}
	}
}

// recordingClient is an ExitClientOS that only records calls. The daemon's exit worker runs
// alongside the test, so it is locked.
type recordingClient struct {
	mu      sync.Mutex
	guarded bool
	calls   []string
}

func (r *recordingClient) note(c string) {
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
}
func (r *recordingClient) Available() string { return "" }
func (r *recordingClient) Guard(netip.Prefix) error {
	r.mu.Lock()
	r.guarded = true
	r.mu.Unlock()
	r.note("guard")
	return nil
}
func (r *recordingClient) Guarded() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.guarded, nil
}
func (r *recordingClient) Open(transport.ExitAssignment) (tun.Device, error) {
	r.note("open")
	return nil, errors.New("no")
}
func (r *recordingClient) Switch(transport.ExitAssignment) error { return errors.New("no") }
func (r *recordingClient) Health() string                        { return "" }
func (r *recordingClient) Close() error                          { r.note("close"); return nil }
func (r *recordingClient) Unguard() error {
	r.mu.Lock()
	r.guarded = false
	r.mu.Unlock()
	r.note("unguard")
	return nil
}
func (r *recordingClient) snapshot() (bool, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.guarded, append([]string(nil), r.calls...)
}

// TestExitStartRecovery: a mode that survived a restart puts the guard back before the network
// starts (blocked, never direct); a guard left by an Off that crashed is removed. The running
// daemon's worker may also retry (and close a capture it never opened) in between, so the test
// checks the order that matters rather than an exact call list: the guard comes first, nothing is
// ever opened (there is no Anchor), and after Off the guard is gone and never comes back.
func TestExitStartRecovery(t *testing.T) {
	d := testDaemon(t)
	write := func(c exitConfig) {
		b, _ := json.Marshal(c)
		if err := os.WriteFile(filepath.Join(d.Dir(), exitFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &recordingClient{}
	d.SetExitPlatform(r, exitUnavailable("x"))
	write(exitConfig{Mode: "anchor", Anchor: "someanchor"})
	d.registerExit(http.NewServeMux())
	st := d.exitStatusNow(true)
	g, calls := r.snapshot()
	if !g || calls[0] != "guard" || st.Mode != "anchor" || st.State != "blocked" || !st.Guard {
		t.Fatalf("restart with exit on: guard %v %v %+v", g, calls, st)
	}
	d.kickExit() // let the worker try (and fail) against the missing Anchor
	time.Sleep(50 * time.Millisecond)
	write(exitConfig{})
	d.registerExit(http.NewServeMux())
	d.kickExit()
	time.Sleep(50 * time.Millisecond)
	g, calls = r.snapshot()
	if all := strings.Join(calls, ","); g || !strings.HasSuffix(all, "close,unguard") || strings.Contains(all, "open") {
		t.Fatalf("leftover guard after Off: %v", calls)
	}
	if st := d.exitStatusNow(true); st.Mode != "off" || st.State != "off" || st.Guard {
		t.Fatalf("status %+v", st)
	}
}

func TestExitSlotAssignment(t *testing.T) {
	seen := map[netip.Addr]bool{}
	for n := range exitSlots {
		a := exitSlotAssignment(n)
		if !a.Valid() || !exitPool4.Contains(a.Client4.Addr()) || !exitPool6.Contains(a.Client6.Addr()) || seen[a.Client4.Addr()] || seen[a.Anchor4] {
			t.Fatalf("slot %d: %+v", n, a)
		}
		seen[a.Client4.Addr()], seen[a.Anchor4] = true, true
	}
}

// TestExitDNSForwarder: UDP and TCP queries are relayed unchanged to the resolver and answered;
// resolvers inside the exit pool are never used.
func TestExitDNSForwarder(t *testing.T) {
	up, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	upTCP, err := net.Listen("tcp", up.LocalAddr().String())
	if err != nil {
		t.Skip("upstream TCP port taken")
	}
	defer upTCP.Close()
	answer := func(q []byte) []byte { return append(append([]byte(nil), q...), 0xaa) }
	go func() {
		b := make([]byte, 512)
		for {
			n, a, err := up.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = up.WriteTo(answer(b[:n]), a)
		}
	}()
	go func() {
		for {
			c, err := upTCP.Accept()
			if err != nil {
				return
			}
			q, err := readDNSTCP(c)
			if err == nil {
				_ = writeDNSTCP(c, answer(q))
			}
			c.Close()
		}
	}()
	f, err := startExitDNS([]netip.Addr{netip.MustParseAddr("127.0.0.1")}, func() []string { return []string{up.LocalAddr().String()} })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ports := f.ports[netip.MustParseAddr("127.0.0.1")]
	q := []byte{0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 1}
	c, err := net.Dial("udp", "127.0.0.1:"+strconv.Itoa(ports[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write(q)
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil || string(buf[:n]) != string(answer(q)) {
		t.Fatalf("udp: %x %v", buf[:n], err)
	}
	tc, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(ports[1]))
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
	if err := writeDNSTCP(tc, q); err != nil {
		t.Fatal(err)
	}
	r, err := readDNSTCP(tc)
	if err != nil || string(r) != string(answer(q)) {
		t.Fatalf("tcp: %x %v", r, err)
	}
	var short [2]byte
	binary.BigEndian.PutUint16(short[:], 3)
	if _, err := readDNSTCP(strings.NewReader(string(short[:]) + "abc")); err == nil {
		t.Fatal("short message accepted")
	}
	conf := filepath.Join(t.TempDir(), "resolv.conf")
	_ = os.WriteFile(conf, []byte("nameserver 10.90.0.1\nnameserver fd90::1\nnameserver 192.168.1.1\nnameserver 2001:db8::53\n"), 0o644)
	if got := strings.Join(systemResolvers(conf)(), " "); got != "192.168.1.1:53 [2001:db8::53]:53" {
		t.Fatalf("resolvers %q", got)
	}
}

// TestExitHandshakeWait: every path allows at least three WireGuard initiations (REKEY_TIMEOUT
// is 5 s), and slow or unknown paths allow more.
func TestExitHandshakeWait(t *testing.T) {
	for _, tr := range []string{"wg", "direct", "clearnet"} {
		if w := exitHandshakeWait(session.PathInfo{Transport: tr}); w < 15*time.Second {
			t.Errorf("%s: %s", tr, w)
		}
	}
	for _, tr := range []string{"tor", "i2p", "ble", ""} {
		if w := exitHandshakeWait(session.PathInfo{Transport: tr}); w < 40*time.Second {
			t.Errorf("%q: %s", tr, w)
		}
	}
}

func TestExitRetryStatus(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("i/o timeout"), "interrupted"},
		{sol.Errorf("unavailable", "Anchor is not connected"), "not connected"},
		{sol.Errorf("forbidden", "Ask the Anchor owner to authorize this device."), "authorize this device"},
	} {
		got := exitRetryReason(tc.err)
		if !strings.Contains(got, tc.want) || !strings.Contains(got, "blocked") || !strings.Contains(got, "Off") || strings.Contains(got, "sol:") || strings.Contains(got, "i/o timeout") {
			t.Fatal(got)
		}
	}
}

func TestAnchorAdminCLIOnly(t *testing.T) {
	d := testDaemon(t)
	ctx := context.WithValue(t.Context(), browserKey{}, "browser")
	for _, op := range []string{"offer", "unoffer", "authorize", "revoke"} {
		_, err := d.changeExit(ctx, map[string]string{"operation": op}, false)
		var se *sol.Error
		if !errors.As(err, &se) || se.Code != "forbidden" {
			t.Errorf("browser accepted %s: %v", op, err)
		}
	}
}

func TestLegacyExitSubnetsStayPaused(t *testing.T) {
	var cfg exitConfig
	if err := json.Unmarshal([]byte(`{"offer":true,"home_lan":["10.77.0.0/24"],"clients":{"legacy":{"home_lan":true},"other":{}}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.sharedSubnets()) != 0 || len(cfg.Clients) != 2 {
		t.Fatal("legacy policy widened or grants lost")
	}
	cfg.ShareSubnets = true
	b, _ := json.Marshal(cfg)
	var next exitConfig
	if json.Unmarshal(b, &next) != nil || len(next.sharedSubnets()) != 1 || len(next.Clients) != 2 {
		t.Fatal("shared offer did not survive restart")
	}
	next.Offer = false
	if len(next.sharedSubnets()) != 0 {
		t.Fatal("withdrawal ignored")
	}
}

func TestExitMissingServiceDuringOff(t *testing.T) {
	d := testDaemon(t)
	d.SetExitPlatform(exitUnavailable("channel closed"), exitUnavailable("x"))
	d.exit.mu.Lock()
	d.exit.cfg.Mode = "anchor"
	d.exit.guarded = true
	d.exit.mu.Unlock()
	if _, err := d.exitOff(false); err == nil {
		t.Fatal("claimed Off without cleanup")
	}
	if st := d.exitStatusNow(true); st.State != "failed" || !st.Guard {
		t.Fatalf("lost blocked state %+v", st)
	}
}

func TestExitUnreadableChoiceKeepsGuard(t *testing.T) {
	d := testDaemon(t)
	c := &recordingClient{guarded: true}
	d.SetExitPlatform(c, exitUnavailable("x"))
	if err := os.WriteFile(d.exitPath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	d.registerExit(http.NewServeMux())
	if g, calls := c.snapshot(); !g || len(calls) != 0 {
		t.Fatalf("removed guard without saved Off: %v", calls)
	}
}

type beaconPreflight struct {
	recordingClient
	allowed  func() bool
	observed chan bool
	release  chan struct{}
}

func (b *beaconPreflight) Available() string {
	b.observed <- b.allowed()
	<-b.release
	return "test denial"
}

func TestLANBeaconDuringExit(t *testing.T) {
	d := new(Daemon)
	b := &beaconPreflight{allowed: d.allowLANBeacon, observed: make(chan bool, 2), release: make(chan struct{})}
	d.SetExitPlatform(b, exitUnavailable("anchor unavailable"))
	call := func(dry bool) {
		if _, err := d.changeExit(context.Background(), map[string]string{"operation": "on"}, dry); err == nil {
			t.Error("denied request succeeded")
		}
	}
	done := make(chan struct{}, 2)
	start := func(dry bool) bool {
		go func() { call(dry); done <- struct{}{} }()
		return <-b.observed
	}
	finish := func() { b.release <- struct{}{}; <-done }
	if !start(true) {
		t.Fatal("dry run muted discovery")
	}
	finish()
	if start(false) || start(false) {
		t.Fatal("announced during preflight")
	}
	finish()
	if d.allowLANBeacon() {
		t.Fatal("one request still pending")
	}
	finish()
	if !d.allowLANBeacon() {
		t.Fatal("denied requests did not restore discovery")
	}
	d.exit.cfg.Mode = "anchor"
	if d.allowLANBeacon() {
		t.Fatal("announced after saving the choice")
	}
	d.exit.cfg.Mode = ""
	d.exitSetGuarded(true)
	if d.allowLANBeacon() {
		t.Fatal("announced during Off")
	}
	d.exitSetGuarded(false)
	for _, st := range []string{"blocked", "failed", "connecting", "active"} {
		d.exit.state = st
		if d.allowLANBeacon() {
			t.Fatal(st)
		}
	}
	d.exit.state = "off"
	if !d.allowLANBeacon() {
		t.Fatal("Off did not restore discovery")
	}
}

func TestExitHandoffRequiresUnchangedPolicy(t *testing.T) {
	a := exitSlotAssignment(0)
	a.HomeLAN = []netip.Prefix{netip.MustParsePrefix("10.77.0.0/24")}
	if !sameExitAssignment(a, a) {
		t.Fatal("unchanged assignment rejected")
	}
	if sameExitAssignment(transport.ExitAssignment{}, transport.ExitAssignment{}) {
		t.Fatal("accepted invalid assignment")
	}
	for _, mutate := range []func(*transport.ExitAssignment){
		func(b *transport.ExitAssignment) { b.Client4 = exitSlotAssignment(1).Client4 },
		func(b *transport.ExitAssignment) { b.Client6 = exitSlotAssignment(1).Client6 },
		func(b *transport.ExitAssignment) { b.Anchor4 = exitSlotAssignment(1).Anchor4 },
		func(b *transport.ExitAssignment) { b.Anchor6 = exitSlotAssignment(1).Anchor6 },
		func(b *transport.ExitAssignment) { b.HomeLAN = nil },
		func(b *transport.ExitAssignment) { b.HomeLAN = []netip.Prefix{netip.MustParsePrefix("10.77.0.0/16")} },
	} {
		b := a
		mutate(&b)
		if sameExitAssignment(a, b) || sameExitAssignment(b, a) {
			t.Errorf("policy change allowed %+v", b)
		}
	}
	if retainExitDevice(nil) != nil {
		t.Fatal("retained missing interface")
	}
}

package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/solnet/netstack"
	"golang.zx2c4.com/wireguard/tun"
)

// sysStatus is the system-mode part of sol.solnet.status.
type sysStatus struct {
	Routing     string `json:"routing"`
	System      bool   `json:"system"`
	SystemError string `json:"system_error"`
	Interface   string `json:"interface"`
	Resolver    string `json:"resolver"`
	DNS         string `json:"dns"`
}

func sysCall(t *testing.T, d *sold.Daemon, args map[string]any) sysStatus {
	t.Helper()
	var st sysStatus
	action := "sol.solnet.status"
	if args != nil {
		action = "sol.solnet.set"
	}
	if err := admin(t, d)("POST", "/admin/v1/actions/call", map[string]any{"action": action, "args": args}, &st); err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return st
}

// fakeRouter hands out a user-space stack as the "host": it plays the OS kernel behind the
// interface, so the test's programs dial as host programs would. It records what it did.
type fakeRouter struct {
	mu     sync.Mutex
	host   *netstack.Net
	ups    []string
	downs  []string
	prefix netip.Prefix
	deny   bool
}

type idemDev struct {
	tun.Device
	once sync.Once
}

func (d *idemDev) Close() error { d.once.Do(func() { d.Device.Close() }); return nil }

func (r *fakeRouter) Up(addr netip.Addr, prefix netip.Prefix, dns netip.Addr) (tun.Device, string, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deny {
		return nil, "", "", context.DeadlineExceeded
	}
	dev, hnet, err := netstack.CreateNetTUN([]netip.Addr{addr}, 1280)
	if err != nil {
		return nil, "", "", err
	}
	r.host, r.prefix = hnet, prefix
	r.ups = append(r.ups, addr.String()+" "+prefix.String()+" dns "+dns.String())
	return &idemDev{Device: dev}, "solt0", "fake-resolved", nil
}

func (r *fakeRouter) Down(name string) {
	r.mu.Lock()
	r.downs = append(r.downs, name)
	r.mu.Unlock()
}

func (r *fakeRouter) net() *netstack.Net {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.host
}

// resolveVia asks the resolver for name's AAAA from the host, as the OS's resolver would.
func resolveVia(t *testing.T, h *netstack.Net, dns, name string) (netip.Addr, byte) {
	t.Helper()
	c, err := h.DialUDPAddrPort(netip.AddrPort{}, netip.AddrPortFrom(netip.MustParseAddr(dns), 53))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	q := []byte{0x12, 0x34, 0x01, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split(name, ".") {
		q = append(append(q, byte(len(l))), l...)
	}
	q = append(q, 0, 0, 28, 0, 1)
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write(q); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatalf("resolve %s: %v", name, err)
	}
	rcode := buf[3] & 0x0f
	if binary.BigEndian.Uint16(buf[6:8]) == 0 {
		return netip.Addr{}, rcode
	}
	return netip.AddrFrom16([16]byte(buf[n-16 : n])), rcode
}

// TestSolnetSystemMode: with system routing on, a host program resolves another device's .sol
// name and reaches its shared service; a port that is no service is refused; turning system
// routing off, or Solnet off, takes the interface away and reverts the resolver.
func TestSolnetSystemMode(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	b, c := joinNode(t, a, nil), joinNode(t, a, nil)
	eventually(t, "every signed list has three devices", func() bool {
		return len(a.Devices()) == 3 && len(b.Devices()) == 3 && len(c.Devices()) == 3
	})
	r := &fakeRouter{}
	b.SetSolnetRouter(r)
	solnetCall(t, c, "sol.solnet.set", map[string]any{"state": "on"})
	echoPort := echoServer(t)
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "git", Port: echoPort}, nil); err != nil {
		t.Fatal(err)
	}
	st := sysCall(t, b, map[string]any{"state": "on", "system": "on"})
	if st.Routing != "system" || !st.System || st.Interface != "solt0" || st.Resolver != "fake-resolved" || st.DNS == "" {
		t.Fatalf("status after system on: %+v", st)
	}
	if r.prefix.Bits() != 48 {
		t.Fatalf("routed prefix %s, want only the /48", r.prefix)
	}
	host, addr := self(t, c)
	eventually(t, "B reaches C over Solnet", func() bool { return reachable(t, b, c.DeviceID()) })

	h := r.net()
	got, rcode := resolveVia(t, h, st.DNS, host)
	if rcode != 0 || got.String() != addr {
		t.Fatalf("resolve %s: %v rcode %d, want %s", host, got, rcode, addr)
	}
	if _, rcode := resolveVia(t, h, st.DNS, "nobody-0000.sol"); rcode != 3 {
		t.Fatalf("unknown name: rcode %d", rcode)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := h.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(got, uint16(echoPort)))
	if err != nil {
		t.Fatalf("host program to C's service: %v", err)
	}
	echoCheck(t, conn, 1<<20)
	conn.Close()
	if conn, err := h.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(got, uint16(freePort(t)))); err == nil {
		conn.Close()
		t.Fatal("a port that is no service on C accepted the host")
	}

	// System routing off: the resolver is reverted, the interface detached, user mode stays.
	st = sysCall(t, b, map[string]any{"system": "off"})
	if st.Routing != "user" || st.System || st.Interface != "" {
		t.Fatalf("status after system off: %+v", st)
	}
	r.mu.Lock()
	downs := len(r.downs)
	r.mu.Unlock()
	if downs != 1 {
		t.Fatalf("resolver reverted %d times, want 1", downs)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if conn, err := h.DialContextTCPAddrPort(ctx2, netip.AddrPortFrom(got, uint16(echoPort))); err == nil {
		conn.Close()
		t.Fatal("the host still reaches C with system routing off")
	}

	// On again, then Solnet off altogether: the interface goes with it.
	if st = sysCall(t, b, map[string]any{"system": "on"}); st.Routing != "system" {
		t.Fatalf("status after system on again: %+v", st)
	}
	if st = sysCall(t, b, map[string]any{"state": "off"}); st.Routing != "off" {
		t.Fatalf("status after Solnet off: %+v", st)
	}
	r.mu.Lock()
	ups, downs := len(r.ups), len(r.downs)
	r.mu.Unlock()
	if ups != 2 || downs != 2 {
		t.Fatalf("interface installed %d and reverted %d times, want 2 and 2", ups, downs)
	}

	// No permission: Solnet stays in user mode and says why.
	r.mu.Lock()
	r.deny = true
	r.mu.Unlock()
	st = sysCall(t, b, map[string]any{"state": "on"})
	if st.Routing != "user" || !st.System || st.SystemError == "" {
		t.Fatalf("status without permission: %+v", st)
	}
	_ = bytes.MinRead
}

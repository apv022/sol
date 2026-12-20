package solnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/apv022/sol/internal/solnet/netstack"
	"golang.zx2c4.com/wireguard/tun"
)

// onceClose makes Close idempotent, as a real TUN's is.
type onceClose struct {
	tun.Device
	once sync.Once
}

func (o *onceClose) Close() error {
	o.once.Do(func() { o.Device.Close() })
	return nil
}

var dnsAddr = netip.MustParseAddr("fd12:3456:789a::53")

// withHost gives A a resolver and attaches a second user-space stack holding A's address as
// A's host: it plays the OS kernel behind a TUN in system mode (its programs dial and listen
// as host programs would).
func withHost(t *testing.T, tweak ...func(*Config)) (*pair, *netstack.Net) {
	t.Helper()
	p := newPair(t, func(c *Config) {
		c.DNS = dnsAddr
		c.Lookup = func(name string) (netip.Addr, bool) { return addrB, name == "b-0000000000000b.sol" }
		for _, f := range tweak {
			f(c)
		}
	})
	dev, hnet, err := netstack.CreateNetTUN([]netip.Addr{addrA}, MTU)
	if err != nil {
		t.Fatal(err)
	}
	dev = &onceClose{Device: dev}
	if err := p.a.AttachHost(dev); err != nil {
		t.Fatal(err)
	}
	if err := p.a.AttachHost(dev); !errors.Is(err, ErrHostAttached) {
		t.Fatalf("second attach: %v", err)
	}
	return p, hnet
}

// TestHostReachesServices: a host program reaches a device's service by its address, and a
// port that is no service there is refused.
func TestHostReachesServices(t *testing.T) {
	p, hnet := withHost(t)
	echo(t, p.b, 22)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(addrB, 22))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	roundTrip(t, c, bytes.Repeat([]byte("system "), 40000))
	if _, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(addrB, 23)); err == nil {
		t.Fatal("a port that is no service on B accepted the host")
	}
	// The user-space stack (proxy, sol nc) still works beside the host.
	c2, err := p.a.Dial(ctx, netip.AddrPortFrom(addrB, 22))
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	roundTrip(t, c2, []byte("user mode too"))
}

// TestHostNotExposed: a program listening on the host is never reached by another device,
// even with system mode on; a service on the stack still is.
func TestHostNotExposed(t *testing.T) {
	p, hnet := withHost(t)
	ln, err := hnet.ListenTCPAddrPort(netip.AddrPortFrom(addrA, 2222))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
			got <- struct{}{}
		}
	}()
	echo(t, p.a, 22) // a shared service: the stack's listener
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if c, err := p.b.Dial(ctx, netip.AddrPortFrom(addrA, 2222)); err == nil {
		c.Close()
		t.Fatal("B connected to a port that only the host listens on")
	}
	select {
	case <-got:
		t.Fatal("the host accepted a connection from B")
	case <-time.After(300 * time.Millisecond):
	}
	c, err := p.b.Dial(ctx, netip.AddrPortFrom(addrA, 22))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	roundTrip(t, c, []byte("service"))
}

// query builds a DNS query for name and type.
func query(id uint16, name string, qtype uint16) []byte {
	q := make([]byte, 12)
	binary.BigEndian.PutUint16(q[0:2], id)
	q[2] = 0x01 // RD
	binary.BigEndian.PutUint16(q[4:6], 1)
	for _, l := range bytes.Split([]byte(name), []byte(".")) {
		q = append(append(q, byte(len(l))), l...)
	}
	return append(q, 0, byte(qtype>>8), byte(qtype), 0, 1)
}

// TestResolver: the host resolves a device's .sol name to its address; unknown .sol names are
// NXDOMAIN, an A query gets no answer, other names are refused (no upstream).
func TestResolver(t *testing.T) {
	_, hnet := withHost(t)
	ask := func(name string, qtype uint16) []byte {
		t.Helper()
		c, err := hnet.DialUDPAddrPort(netip.AddrPort{}, netip.AddrPortFrom(dnsAddr, 53))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := c.Write(query(0x4242, name, qtype)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 512)
		n, err := c.Read(buf)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if binary.BigEndian.Uint16(buf[0:2]) != 0x4242 || buf[2]&0x80 == 0 {
			t.Fatalf("%s: not an answer to the query", name)
		}
		return buf[:n]
	}
	a := ask("B-0000000000000b.SOL", dnsTypeAAAA)
	b16 := addrB.As16()
	if a[3]&0x0f != rcodeNoError || binary.BigEndian.Uint16(a[6:8]) != 1 || !bytes.Equal(a[len(a)-16:], b16[:]) {
		t.Fatalf("AAAA answer: % x", a)
	}
	if a := ask("b-0000000000000b.sol", dnsTypeA); a[3]&0x0f != rcodeNoError || binary.BigEndian.Uint16(a[6:8]) != 0 {
		t.Fatalf("A query: % x", a)
	}
	if a := ask("nobody-1.sol", dnsTypeAAAA); a[3]&0x0f != rcodeNXDomain {
		t.Fatalf("unknown name: rcode %d", a[3]&0x0f)
	}
	if a := ask("example.com", dnsTypeAAAA); a[3]&0x0f != rcodeRefused {
		t.Fatalf("other name: rcode %d", a[3]&0x0f)
	}
}

// TestUpstream: with an upstream, other names are forwarded and its answer returned.
func TestUpstream(t *testing.T) {
	s := &Stack{cfg: Config{Upstream: func(ctx context.Context, q []byte) ([]byte, error) {
		a := append([]byte(nil), q...)
		a[2] |= 0x80
		return a, nil
	}}, ctx: context.Background()}
	q := query(7, "example.com", dnsTypeAAAA)
	if a := s.answer(q); a == nil || a[2]&0x80 == 0 || a[0] != 0 || a[1] != 7 {
		t.Fatalf("forwarded answer: % x", a)
	}
	s.cfg.Upstream = func(context.Context, []byte) ([]byte, error) { return nil, io.EOF }
	if a := s.answer(q); a == nil || a[3]&0x0f != rcodeServFail {
		t.Fatalf("failed upstream: % x", a)
	}
	if s.answer([]byte{1, 2, 3}) != nil {
		t.Fatal("garbage got an answer")
	}
}

// TestDetachHost: detaching closes the interface; the user-space stack stays up.
func TestDetachHost(t *testing.T) {
	p, hnet := withHost(t)
	echo(t, p.b, 22)
	p.a.DetachHost()
	if p.a.HostAttached() {
		t.Fatal("still attached")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(addrB, 22)); err == nil {
		c.Close()
		t.Fatal("the host still reaches B after detaching")
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	c, err := p.a.Dial(ctx2, netip.AddrPortFrom(addrB, 22))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

// TestFlows: only answers to host flows go to the host; a bare SYN never does; flows expire.
func TestFlows(t *testing.T) {
	now := time.Unix(0, 0)
	f := &flowTable{now: func() time.Time { return now }}
	out := syn(addrA, addrB, 22) // host's SYN from :1234 to B:22
	f.outbound(out)
	synack := syn(addrB, addrA, 1234)
	binary.BigEndian.PutUint16(synack[40:42], 22)
	synack[53] = 0x12 // SYN+ACK
	if !f.inbound(synack) {
		t.Fatal("the answer to the host's SYN was not the host's")
	}
	bare := syn(addrB, addrA, 1234)
	binary.BigEndian.PutUint16(bare[40:42], 22)
	if f.inbound(bare) {
		t.Fatal("a bare SYN went to the host")
	}
	other := append([]byte(nil), synack...)
	binary.BigEndian.PutUint16(other[40:42], 23)
	if f.inbound(other) {
		t.Fatal("a packet from another port went to the host")
	}
	now = now.Add(tcpIdle + time.Second)
	if f.inbound(synack) {
		t.Fatal("an expired flow still went to the host")
	}
	var _ net.Conn // keep net imported for helpers
}

// TestHostGone: an interface the OS closes (a revoked VPN) is forgotten.
func TestHostGone(t *testing.T) {
	p, _ := withHost(t)
	p.a.mu.Lock()
	h := p.a.host
	p.a.mu.Unlock()
	h.dev.Close()
	deadline := time.Now().Add(5 * time.Second)
	for p.a.HostAttached() {
		if time.Now().After(deadline) {
			t.Fatal("a closed interface is still attached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHomeOnlyOnHostTunnel(t *testing.T) {
	p := newPair(t, func(c *Config) {
		c.DNS = dnsAddr
		c.Lookup = func(string) (netip.Addr, bool) { return addrB, true }
		c.Home = func(l net.Listener) {
			if c, err := l.Accept(); err == nil {
				defer c.Close()
				_, _ = io.WriteString(c, "home")
			}
		}
		c.HomeTLS = c.Home
	})
	a := p.a.answer(query(1, "HOME.SOL", dnsTypeAAAA))
	expected := dnsAddr.As16()
	if !bytes.HasSuffix(a, expected[:]) {
		t.Fatalf("wrong address %x", a)
	}
	for range 2 {
		dev, netw, err := netstack.CreateNetTUN([]netip.Addr{addrA}, MTU)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.a.AttachHost(&onceClose{Device: dev}); err != nil {
			t.Fatal(err)
		}
		for _, port := range []uint16{80, 443} {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			c, err := netw.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dnsAddr, port))
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			_ = c.SetDeadline(time.Now().Add(time.Second))
			b, err := io.ReadAll(c)
			c.Close()
			if err != nil || string(b) != "home" {
				t.Fatalf("home: %s %v", b, err)
			}
			if _, err := p.b.Dial(t.Context(), netip.AddrPortFrom(dnsAddr, port)); err == nil {
				t.Fatal("peer reached local web server")
			}
		}
		p.a.DetachHost()
	}
}

// Private names must stay local even with the Android upstream installed.
func TestPrivateDNSNeverForwarded(t *testing.T) {
	s := &Stack{ctx: t.Context(), cfg: Config{
		Lookup: func(name string) (netip.Addr, bool) { return addrB, name == "known.sol" },
		Upstream: func(context.Context, []byte) ([]byte, error) {
			t.Fatal("private name reached upstream")
			return nil, io.EOF
		},
	}}
	for _, name := range []string{"sol", "missing.SoL", "known.SOL"} {
		for _, kind := range []uint16{dnsTypeA, dnsTypeAAAA, 65} {
			a := s.answer(query(7, name, kind))
			if len(a) < 12 || (name == "known.SOL" && a[3]&15 != rcodeNoError) || (name != "known.SOL" && a[3]&15 != rcodeNXDomain) {
				t.Fatalf("%s type %d: %x", name, kind, a)
			}
		}
	}
}

// Exercise the same resolver across a public failure and recovery. The
// upstream log must contain exactly the questions outside the private zone.
func TestSplitDNSRecovery(t *testing.T) {
	var forwarded [][]byte
	s := &Stack{ctx: t.Context(), cfg: Config{
		Lookup: func(name string) (netip.Addr, bool) { return addrB, name == "known.sol" },
		Upstream: func(_ context.Context, q []byte) ([]byte, error) {
			forwarded = append(forwarded, bytes.Clone(q))
			if len(forwarded) == 1 {
				return nil, io.EOF
			}
			a := bytes.Clone(q)
			a[2] |= 0x80
			return a, nil
		},
	}}
	for i, tc := range []struct {
		name string
		code byte
	}{
		{"known.sol.example", rcodeServFail},
		{"missing.child.SoL", rcodeNXDomain},
		{"known.sol", rcodeNoError},
		{"notsol", rcodeNoError},
		{"known.sol.example", rcodeNoError},
	} {
		a := s.answer(query(uint16(i), tc.name, dnsTypeAAAA))
		if len(a) < 12 || a[3]&15 != tc.code {
			t.Fatalf("%s: %x", tc.name, a)
		}
	}
	want := [][]byte{query(0, "known.sol.example", dnsTypeAAAA), query(3, "notsol", dnsTypeAAAA), query(4, "known.sol.example", dnsTypeAAAA)}
	if len(forwarded) != len(want) {
		t.Fatalf("got %d upstream questions", len(forwarded))
	}
	for i := range want {
		if !bytes.Equal(forwarded[i], want[i]) {
			t.Fatalf("unexpected upstream question at %d", i)
		}
	}
}

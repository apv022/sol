package transport

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"
)

func testAssignment(home ...string) ExitAssignment {
	a := ExitAssignment{Client4: netip.MustParsePrefix("10.90.0.2/30"), Client6: netip.MustParsePrefix("fd90::2/64"),
		Anchor4: netip.MustParseAddr("10.90.0.1"), Anchor6: netip.MustParseAddr("fd90::1")}
	for _, h := range home {
		a.HomeLAN = append(a.HomeLAN, netip.MustParsePrefix(h))
	}
	return a
}

// pipePair is a pair of connected TCP sockets: like a session stream, unlike net.Pipe it buffers.
func pipePair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ch := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		ch <- c
	}()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b := <-ch
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func TestExitAssignmentValid(t *testing.T) {
	if !testAssignment().Valid() || !testAssignment("10.77.0.0/24", "fd77::/64").Valid() {
		t.Fatal("good assignment rejected")
	}
	bad := []ExitAssignment{{}, testAssignment("8.8.8.0/24"), testAssignment("10.77.0.1/24"), testAssignment("10.90.0.0/24")}
	b := testAssignment()
	b.Anchor4 = netip.MustParseAddr("10.91.0.1")
	bad = append(bad, b)
	b = testAssignment()
	b.Anchor6 = b.Client6.Addr()
	bad = append(bad, b)
	for i, a := range bad {
		if a.Valid() {
			t.Errorf("%d: bad assignment accepted: %+v", i, a)
		}
	}
}

// TestExitTunnelCarriesOnlyAssignedSources: a hello exchange over one stream, then packets both
// ways through two WireGuard devices; a packet with a forged source never reaches the Anchor.
func TestExitTunnelCarriesOnlyAssignedSources(t *testing.T) {
	cc, ac := pipePair(t)
	type res struct {
		k   ExitKeys
		a   ExitAssignment
		err error
	}
	got := make(chan res, 1)
	go func() {
		k, a, err := ExitAnchorHello(ac, func(r ExitRequest) (ExitAssignment, error) {
			if r.HomeLAN {
				return testAssignment("10.77.0.0/24"), nil
			}
			return testAssignment(), nil
		})
		got <- res{k, a, err}
	}()
	ck, ca, err := ExitClientHello(cc, ExitRequest{HomeLAN: true})
	if err != nil {
		t.Fatal(err)
	}
	ar := <-got
	if ar.err != nil || len(ca.HomeLAN) != 1 || ca.HomeLAN[0].String() != "10.77.0.0/24" || ca.Client4 != ar.a.Client4 {
		t.Fatalf("assignment: %+v %+v %v", ca, ar.a, ar.err)
	}
	ctun, atun := tuntest.NewChannelTUN(), tuntest.NewChannelTUN()
	cl, err := StartExitLink(cc, ctun.TUN(), ck, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	al, err := StartExitLink(ac, atun.TUN(), ar.k, []netip.Prefix{netip.PrefixFrom(ca.Client4.Addr(), 32), netip.PrefixFrom(ca.Client6.Addr(), 128)}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()
	public, client := netip.MustParseAddr("198.51.100.10"), ca.Client4.Addr()
	expect := func(ch chan []byte, want []byte, what string) {
		t.Helper()
		select {
		case p := <-ch:
			if !bytes.Equal(p, want) {
				t.Fatalf("%s: unexpected packet", what)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: no packet", what)
		}
	}
	out := tuntest.Ping(public, client)
	ctun.Outbound <- out
	expect(atun.Inbound, out, "client to Anchor")
	back := tuntest.Ping(client, public)
	atun.Outbound <- back
	expect(ctun.Inbound, back, "Anchor to client")
	if h := cl.Handshake(time.Now()); h != "recent" {
		t.Fatalf("handshake %s", h)
	}
	// Forged source: the Anchor's peer allows only the assigned address.
	ctun.Outbound <- tuntest.Ping(public, netip.MustParseAddr("10.90.0.99"))
	ok := tuntest.Ping(public, client)
	ok[len(ok)-1] ^= 1 // a distinct valid packet after the forged one
	ctun.Outbound <- ok
	select {
	case p := <-atun.Inbound:
		if !bytes.Equal(p, ok) {
			t.Fatal("a forged source reached the Anchor")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no packet after the forged one")
	}
	// The stream ending ends both links.
	ac.Close()
	for _, l := range []*ExitLink{al, cl} {
		select {
		case <-l.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("link outlived its stream")
		}
	}
}

func TestExitHelloRejects(t *testing.T) {
	for _, tc := range []struct{ name, anchor, want string }{
		{"refused", `{"v":1,"error":"not authorized"}`, "refused: not authorized"},
		{"version", `{"v":2}`, "protocol 2"},
		{"garbage", `{"v":`, "malformed"},
		{"unrequested routes", `{"v":1,"key":"` + strings.Repeat("11", 32) + `","client4":"10.90.0.2/30","client6":"fd90::2/64","anchor4":"10.90.0.1","anchor6":"fd90::1","routes":["10.77.0.0/24"]}`, "invalid assignment"},
		{"public route", `{"v":1,"key":"` + strings.Repeat("11", 32) + `","client4":"10.90.0.2/30","client6":"fd90::2/64","anchor4":"10.90.0.1","anchor6":"fd90::1","routes":["1.1.1.0/24"]}`, "invalid assignment"},
		{"bad key", `{"v":1,"key":"00","client4":"10.90.0.2/30","client6":"fd90::2/64","anchor4":"10.90.0.1","anchor6":"fd90::1"}`, "bad peer key"},
	} {
		cc, ac := pipePair(t)
		go func() {
			_, _ = readHello(ac)
			_, _ = ac.Write([]byte(tc.anchor + "\n"))
		}()
		req := ExitRequest{HomeLAN: tc.name == "public route"}
		if _, _, err := ExitClientHello(cc, req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// The Anchor reports its refusal to the client and keeps nothing.
	cc, ac := pipePair(t)
	done := make(chan error, 1)
	go func() {
		_, _, err := ExitAnchorHello(ac, func(ExitRequest) (ExitAssignment, error) { return ExitAssignment{}, errors.New("not authorized here") })
		done <- err
	}()
	if _, _, err := ExitClientHello(cc, ExitRequest{}); err == nil || !strings.Contains(err.Error(), "not authorized here") {
		t.Fatalf("client saw %v", err)
	}
	if err := <-done; err == nil {
		t.Fatal("Anchor accepted")
	}
}

func TestExitPacketsFraming(t *testing.T) {
	a, b := pipePair(t)
	p := &exitPackets{Conn: a, done: make(chan struct{})}
	q := &exitPackets{Conn: b, done: make(chan struct{})}
	if _, err := q.WriteTo(make([]byte, exitFrameMax+1), nil); err == nil {
		t.Fatal("oversized datagram sent")
	}
	if _, err := q.WriteTo([]byte("test"), nil); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, exitFrameMax)
	if n, _, err := p.ReadFrom(buf); err != nil || string(buf[:n]) != "test" {
		t.Fatalf("frame: %q %v", buf[:n], err)
	}
	_, _ = b.Write([]byte{0, 0}) // a zero-length frame is a protocol error: the stream ends
	if _, _, err := p.ReadFrom(buf); err != net.ErrClosed {
		t.Fatal("zero frame accepted")
	}
	select {
	case <-p.done:
	default:
		t.Fatal("stream kept after a bad frame")
	}
	if _, err := p.WriteTo([]byte("x"), nil); err != net.ErrClosed {
		t.Fatal("wrote on a closed stream")
	}
}

func TestExitHandshakeAge(t *testing.T) {
	for state, want := range map[string]string{
		"": "unknown", "bad": "unknown", "0": "pending", "1": "stale", "999": "recent", "1001": "unknown",
	} {
		if got := ExitHandshakeAge("private_key=ignored\nlast_handshake_time_sec="+state+"\n", time.Unix(1000, 0)); got != want {
			t.Fatalf("%q: %s", state, got)
		}
	}
}

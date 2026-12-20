package solnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

var (
	inet4   = netip.MustParseAddr("198.18.0.1")
	inet6   = netip.MustParseAddr("2001:db8::1")
	anchor4 = netip.MustParseAddr("10.90.0.1")
	// Assigned addresses that differ from the host's own, so translation is exercised.
	client4 = netip.MustParseAddr("10.90.0.7")
	client6 = netip.MustParseAddr("fd99::7")
)

// fakeInternet is the far side of an exit tunnel: a netstack holding public addresses and the
// Anchor's resolver address, wired to an ExitPort as WireGuard would be. seen counts the packets
// that reached it.
type fakeInternet struct {
	net     *netstack.Net
	dev     tun.Device
	seen    atomic.Int64
	private atomic.Int64 // packets for my /48 (must never come through the exit)
}

func newFakeInternet(t *testing.T) *fakeInternet {
	t.Helper()
	dev, n, err := netstack.CreateNetTUN([]netip.Addr{inet4, inet6, anchor4}, nil, MTU)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dev.Close() })
	return &fakeInternet{net: n, dev: dev}
}

// connect pumps packets between port and the fake internet until either closes.
func (f *fakeInternet) connect(port *ExitPort) {
	go func() {
		bufs, sizes := [][]byte{make([]byte, maxFrame)}, []int{0}
		for {
			if _, err := port.Read(bufs, sizes, 0); err != nil {
				return
			}
			f.seen.Add(1)
			if pkt := bufs[0][:sizes[0]]; pkt[0]>>4 == 6 && len(pkt) >= 40 && prefix.Contains(netip.AddrFrom16([16]byte(pkt[24:40]))) {
				f.private.Add(1)
			}
			if _, err := f.dev.Write([][]byte{append([]byte(nil), bufs[0][:sizes[0]]...)}, 0); err != nil {
				return
			}
		}
	}()
	go func() {
		bufs, sizes := [][]byte{make([]byte, maxFrame)}, []int{0}
		for {
			n, err := f.dev.Read(bufs, sizes, 0)
			if err != nil {
				return
			}
			if n > 0 {
				if _, err := port.Write([][]byte{bufs[0][:sizes[0]]}, 0); err != nil {
					return
				}
			}
		}
	}()
}

// withExitHost is withHost with a host that also holds ExitLocal4, as an exit-mode VPN does.
func withExitHost(t *testing.T) (*pair, *netstack.Net) {
	t.Helper()
	p := newPair(t, func(c *Config) {
		c.DNS = dnsAddr
		c.Lookup = func(name string) (netip.Addr, bool) { return addrB, name == "b-0000000000000b.sol" }
	})
	dev, hnet, err := netstack.CreateNetTUN([]netip.Addr{addrA, ExitLocal4}, nil, MTU)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.a.AttachHost(&onceClose{Device: dev}); err != nil {
		t.Fatal(err)
	}
	return p, hnet
}

func echoOn(t *testing.T, n *netstack.Net, ap netip.AddrPort) {
	t.Helper()
	ln, err := n.ListenTCPAddrPort(ap)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 65536)
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					c.Write(buf[:n])
				}
			}()
		}
	}()
}

// TestExitCarriesBothFamilies: with an exit port set, the host's IPv4 and IPv6 connections to
// public addresses go through the tunnel (translated to the assigned addresses and back) while my
// devices stay on Solnet.
func TestExitCarriesBothFamilies(t *testing.T) {
	p, hnet := withExitHost(t)
	in := newFakeInternet(t)
	port, err := p.a.NewExitPort(ExitAddrs{Client4: client4, Client6: client6, Anchor4: anchor4})
	if err != nil {
		t.Fatal(err)
	}
	defer port.Close()
	p.a.SetExit(port)
	in.connect(port)
	echoOn(t, in.net, netip.AddrPortFrom(inet4, 80))
	echoOn(t, in.net, netip.AddrPortFrom(inet6, 80))
	// The far side sees the assigned client addresses, never the host's own.
	seenFrom := make(chan net.Addr, 2)
	ln, err := in.net.ListenTCPAddrPort(netip.AddrPortFrom(inet4, 81))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			seenFrom <- c.RemoteAddr()
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, dst := range []netip.Addr{inet4, inet6} {
		c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dst, 80))
		if err != nil {
			t.Fatalf("%s through the exit: %v", dst, err)
		}
		roundTrip(t, c, bytes.Repeat([]byte("exit "), 30000))
		c.Close()
	}
	c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(inet4, 81))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if from := <-seenFrom; !bytes.Contains([]byte(from.String()), []byte(client4.String())) {
		t.Fatalf("the internet saw %s, want the assigned %s", from, client4)
	}
	// My devices are still reached over Solnet, not the exit.
	echo(t, p.b, 22)
	sc, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(addrB, 22))
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, sc, []byte("private"))
	sc.Close()
	if in.private.Load() != 0 {
		t.Fatal("Solnet traffic went into the exit")
	}
}

// TestExitFailsClosed: without an exit port (the link is down) nothing the host sends to the
// internet leaves, in either family; Solnet still works.
func TestExitFailsClosed(t *testing.T) {
	p, hnet := withExitHost(t)
	in := newFakeInternet(t)
	port, _ := p.a.NewExitPort(ExitAddrs{Client4: client4, Client6: client6, Anchor4: anchor4})
	p.a.SetExit(port)
	in.connect(port)
	port.Close() // the link died
	if p.a.Exit() != nil {
		t.Fatal("a closed port is still the exit")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, dst := range []netip.Addr{inet4, inet6} {
		if c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dst, 80)); err == nil {
			c.Close()
			t.Fatalf("%s reached with no exit", dst)
		}
	}
	if n := in.seen.Load(); n != 0 {
		t.Fatalf("%d packets left with no exit", n)
	}
	echo(t, p.b, 22)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	sc, err := hnet.DialContextTCPAddrPort(ctx2, netip.AddrPortFrom(addrB, 22))
	if err != nil {
		t.Fatalf("Solnet with no exit: %v", err)
	}
	sc.Close()
}

// TestExitDropsSpoofedSolnet: a packet from the tunnel claiming a source in my /48 never reaches
// the host, nor one for another destination than the assigned address.
func TestExitDropsSpoofedSolnet(t *testing.T) {
	p, hnet := withExitHost(t)
	port, _ := p.a.NewExitPort(ExitAddrs{Client4: client4, Client6: client6, Anchor4: anchor4})
	defer port.Close()
	p.a.SetExit(port)
	u, err := hnet.ListenUDPAddrPort(netip.AddrPortFrom(addrA, 4000))
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	spoof := udpPacket(addrB, client6, 22, 4000, []byte("spoof"))
	other := udpPacket(inet6, addrA, 22, 4000, []byte("not for the client address"))
	good := udpPacket(inet6, client6, 22, 4000, []byte("ok"))
	port.Write([][]byte{spoof, other, good}, 0)
	_ = u.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 100)
	n, err := u.Read(buf)
	if err != nil || string(buf[:n]) != "ok" {
		t.Fatalf("first datagram the host got: %q %v", buf[:n], err)
	}
}

// TestExitQuery: the node's own lookups go to the Anchor's resolver through the tunnel, with the
// EDNS buffer clamped to one tunnel packet.
func TestExitQuery(t *testing.T) {
	p, _ := withExitHost(t)
	in := newFakeInternet(t)
	port, _ := p.a.NewExitPort(ExitAddrs{Client4: client4, Client6: client6, Anchor4: anchor4})
	defer port.Close()
	p.a.SetExit(port)
	in.connect(port)
	srv, err := in.net.ListenUDPAddrPort(netip.AddrPortFrom(anchor4, 53))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	gotSize := make(chan uint16, 1)
	go func() {
		buf := make([]byte, 2048)
		n, from, err := srv.ReadFrom(buf)
		if err != nil {
			return
		}
		q := buf[:n]
		gotSize <- binary.BigEndian.Uint16(q[n-11+3 : n-11+5])
		a := append([]byte(nil), q...)
		a[2] |= 0x80
		srv.WriteTo(a, from)
	}()
	q := query(0x7777, "example.com", dnsTypeA)
	binary.BigEndian.PutUint16(q[10:12], 1)
	q = append(q, 0, 0, 41, 0x10, 0x00, 0, 0, 0, 0, 0, 0) // OPT, 4096-byte buffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := port.Query(ctx, q)
	if err != nil || binary.BigEndian.Uint16(a[0:2]) != 0x7777 {
		t.Fatalf("query through the exit: % x %v", a, err)
	}
	if size := <-gotSize; size > MTU-28 {
		t.Fatalf("EDNS buffer %d reached the resolver", size)
	}
}

// TestRewriteChecksums: translation keeps IPv4 header and transport checksums valid (checked
// against a fresh computation, since the test stacks may not verify them).
func TestRewriteChecksums(t *testing.T) {
	pkt := udp4Packet(ExitLocal4, inet4, 5555, 53, []byte("payload!"))
	rewrite4(pkt, 20, 12, client4)
	want := udp4Packet(client4, inet4, 5555, 53, []byte("payload!"))
	if !bytes.Equal(pkt, want) {
		t.Fatalf("IPv4 rewrite:\n got % x\nwant % x", pkt, want)
	}
	p6 := udpPacket(addrA, inet6, 5555, 53, []byte("payload"))
	if !rewrite6(p6, 8, client6) {
		t.Fatal("UDP not rewritten")
	}
	if want := udpPacket(client6, inet6, 5555, 53, []byte("payload")); !bytes.Equal(p6, want) {
		t.Fatalf("IPv6 rewrite:\n got % x\nwant % x", p6, want)
	}
}

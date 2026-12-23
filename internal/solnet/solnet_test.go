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
)

var (
	prefix = netip.MustParsePrefix("fd12:3456:789a::/48")
	addrA  = netip.MustParseAddr("fd12:3456:789a::a")
	addrB  = netip.MustParseAddr("fd12:3456:789a::b")
	addrX  = netip.MustParseAddr("fd12:3456:789a::99")
)

// packet builds an IPv6 packet with a payload of n bytes.
func packet(src, dst netip.Addr, n int) []byte {
	p := make([]byte, 40+n)
	p[0] = 6 << 4
	binary.BigEndian.PutUint16(p[4:6], uint16(n))
	p[6], p[7] = 59, 64 // no next header, hop limit
	s, d := src.As16(), dst.As16()
	copy(p[8:24], s[:])
	copy(p[24:40], d[:])
	return p
}

// TestCheck: only a well-formed IPv6 packet from the stream's device to me passes; a forged
// source, another destination, a bad length or IPv4 is dropped.
func TestCheck(t *testing.T) {
	good := packet(addrA, addrB, 8)
	if !Check(good, addrA, addrB) {
		t.Fatal("a valid packet was rejected")
	}
	short := good[:len(good)-1]
	v4 := append([]byte(nil), good...)
	v4[0] = 4 << 4
	for name, p := range map[string][]byte{
		"forged source":     packet(addrX, addrB, 8),
		"other destination": packet(addrA, addrX, 8),
		"length mismatch":   short,
		"ipv4":              v4,
		"too short":         good[:39],
		"empty":             nil,
	} {
		if Check(p, addrA, addrB) {
			t.Errorf("%s passed the check", name)
		}
	}
}

func TestFrames(t *testing.T) {
	var b bytes.Buffer
	for _, n := range []int{0, 1, 1280, maxFrame} {
		if err := WriteFrame(&b, make([]byte, n)); err != nil {
			t.Fatal(err)
		}
	}
	if WriteFrame(&b, make([]byte, maxFrame+1)) == nil {
		t.Fatal("an oversized frame was written")
	}
	buf := make([]byte, maxFrame)
	for _, n := range []int{0, 1, 1280, maxFrame} {
		p, err := ReadFrame(&b, buf)
		if err != nil || len(p) != n {
			t.Fatalf("frame %d: %d %v", n, len(p), err)
		}
	}
}

// pair is two stacks whose Open is an in-memory pipe into the other's Serve.
type pair struct {
	a, b    *Stack
	mu      sync.Mutex
	refuse  map[string]bool // peer -> its side refuses streams
	forgeAB bool            // A's stream to B claims to come from addrX
}

func newPair(t *testing.T, tweakA ...func(*Config)) *pair {
	t.Helper()
	p := &pair{refuse: map[string]bool{}}
	mk := func(me netip.Addr, other netip.Addr, otherName string, target func() *Stack, src netip.Addr) *Stack {
		cfg := Config{Addr: me, Prefix: prefix,
			Route: func(dst netip.Addr) (string, bool) { return otherName, dst == other },
			Open: func(ctx context.Context, peer string) (net.Conn, error) {
				p.mu.Lock()
				refused, forge := p.refuse[peer], p.forgeAB && peer == "b"
				p.mu.Unlock()
				if refused {
					return nil, errors.New("refused")
				}
				c1, c2 := net.Pipe()
				from := src
				if forge {
					from = addrX
				}
				name := "a"
				if peer == "a" {
					name = "b"
				}
				accepted, served := make(chan struct{}), make(chan struct{})
				go func() {
					// The accepting side decides, as the daemon does: a refusal set before a
					// Cut is seen here, or the Cut finds the stream already registered.
					target().Serve(c2, name, from, func() error {
						p.mu.Lock()
						defer p.mu.Unlock()
						if p.refuse[peer] {
							return errors.New("refused")
						}
						close(accepted)
						return nil
					})
					close(served)
				}()
				select {
				case <-accepted:
					return c1, nil
				case <-served:
					c1.Close()
					return nil, errors.New("refused")
				}
			}}
		if me == addrA {
			for _, f := range tweakA {
				f(&cfg)
			}
		}
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	p.a = mk(addrA, addrB, "b", func() *Stack { return p.b }, addrA)
	p.b = mk(addrB, addrA, "a", func() *Stack { return p.a }, addrB)
	return p
}

func echo(t *testing.T, s *Stack, port uint16) {
	t.Helper()
	ln, err := s.Listen(port)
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
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
}

func roundTrip(t *testing.T, c net.Conn, msg []byte) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	go func() { _, _ = c.Write(msg) }()
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("round trip: %v", err)
	}
}

// TestStacks: TCP between two stacks over packet streams, a port nobody listens on is
// refused, a refusing device fails Dial at once, and Cut ends an open connection.
func TestStacks(t *testing.T) {
	p := newPair(t)
	echo(t, p.b, 22)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := p.a.Dial(ctx, netip.AddrPortFrom(addrB, 22))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	roundTrip(t, c, bytes.Repeat([]byte("solnet "), 50000))
	if !p.a.Reachable("b") {
		t.Fatal("A does not report B reachable")
	}
	if _, err := p.a.Dial(ctx, netip.AddrPortFrom(addrB, 23)); err == nil {
		t.Fatal("a port without a listener accepted")
	}
	if _, err := p.a.Dial(ctx, netip.AddrPortFrom(netip.MustParseAddr("fd00::1"), 22)); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("dial outside my network: %v", err)
	}

	// Set the gate before cutting. A queued TCP packet can reopen the link
	// between Cut and the next Dial, yielding a stale successful Ensure
	// while the far end is still closing that replacement stream.
	p.mu.Lock()
	p.refuse["b"] = true
	p.mu.Unlock()
	// Cut ends the open connection at once.
	p.a.Cut("b", addrB)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("connection survived the cut: %v", err)
	}

	// B refuses: A's Dial fails at once with a StreamError.
	p.b.Cut("a", addrA)
	var se *StreamError
	if _, err := p.a.Dial(ctx, netip.AddrPortFrom(addrB, 22)); !errors.As(err, &se) {
		t.Fatalf("dial to a refusing device: %v", err)
	}
}

// resetConn is what the stack hands out for a connection the other side has reset already.
type resetConn struct {
	net.Conn
	local  net.Addr
	remote net.Addr
}

func (c resetConn) LocalAddr() net.Addr  { return c.local }
func (c resetConn) RemoteAddr() net.Addr { return c.remote }

type connList struct{ cs []net.Conn }

func (l *connList) Accept() (net.Conn, error) {
	if len(l.cs) == 0 {
		return nil, net.ErrClosed
	}
	c := l.cs[0]
	l.cs = l.cs[1:]
	return c, nil
}
func (l *connList) Close() error   { return nil }
func (l *connList) Addr() net.Addr { return &net.TCPAddr{} }

// TestAcceptReset: a connection reset before it was accepted has no addresses. It is dropped,
// and the listener goes on; it used to bring all of Sol down.
func TestAcceptReset(t *testing.T) {
	p := newPair(t)
	end := func() net.Conn { a, b := net.Pipe(); t.Cleanup(func() { b.Close() }); return a }
	at := &net.TCPAddr{IP: addrA.AsSlice(), Port: 9}
	ln := &listener{s: p.b, Listener: &connList{cs: []net.Conn{resetConn{Conn: end()}, resetConn{Conn: end(), remote: at}, resetConn{Conn: end(), local: at, remote: at}}}}
	c, err := ln.Accept()
	if err != nil || c.RemoteAddr() != at || c.LocalAddr() != at {
		t.Fatalf("the good connection after two reset ones: %v", err)
	}
	c.Close()
	if _, err := ln.Accept(); err == nil {
		t.Fatal("accepted past the end")
	}
}

// syn builds a TCP SYN from src:1234 to dst:port with a valid checksum.
func syn(src, dst netip.Addr, port uint16) []byte {
	p := packet(src, dst, 20)
	p[6] = 6 // TCP
	tcp := p[40:]
	binary.BigEndian.PutUint16(tcp[0:2], 1234)
	binary.BigEndian.PutUint16(tcp[2:4], port)
	binary.BigEndian.PutUint32(tcp[4:8], 1)
	tcp[12] = 5 << 4 // data offset
	tcp[13] = 0x02   // SYN
	binary.BigEndian.PutUint16(tcp[14:16], 65535)
	var sum uint32
	add := func(b []byte) {
		for i := 0; i+1 < len(b); i += 2 {
			sum += uint32(binary.BigEndian.Uint16(b[i:]))
		}
	}
	add(p[8:40]) // source and destination
	sum += uint32(len(tcp)) + 6
	add(tcp)
	for sum > 0xffff {
		sum = sum&0xffff + sum>>16
	}
	binary.BigEndian.PutUint16(tcp[16:18], ^uint16(sum))
	return p
}

// TestForgedSourceDropped: on a stream from A, a packet claiming to come from X never reaches
// B's stack (B would answer it by opening a stream to X), while the same packet from A does.
func TestForgedSourceDropped(t *testing.T) {
	opened := make(chan string, 16)
	b, err := New(Config{Addr: addrB, Prefix: prefix,
		Route: func(dst netip.Addr) (string, bool) {
			switch dst {
			case addrA:
				return "a", true
			case addrX:
				return "x", true
			}
			return "", false
		},
		Open: func(ctx context.Context, peer string) (net.Conn, error) {
			opened <- peer
			return nil, errors.New("no")
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	echo(t, b, 22)
	c1, c2 := net.Pipe()
	defer c1.Close()
	go b.Serve(c2, "a", addrA, nil)
	if p := <-opened; p != "a" { // Serve opens the reverse stream to a new device
		t.Fatalf("opened %q", p)
	}
	if err := WriteFrame(c1, syn(addrX, addrB, 22)); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-opened:
		t.Fatalf("B answered a forged packet (opened a stream to %q)", p)
	case <-time.After(RetryAfter + 500*time.Millisecond):
	}
	time.Sleep(RetryAfter) // the failed open above holds new opens back this long
	if err := WriteFrame(c1, syn(addrA, addrB, 22)); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-opened:
		if p != "a" {
			t.Fatalf("answered towards %q", p)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("B never answered the genuine SYN: the test packet is malformed")
	}
}

// A late refusal must not consume the only signal that the peer just came online.
func TestInboundDuringRefusal(t *testing.T) {
	started, refuse, reopened := make(chan struct{}), make(chan struct{}), make(chan struct{})
	p := newPair(t, func(c *Config) {
		var once sync.Once
		c.Open = func(ctx context.Context, peer string) (net.Conn, error) {
			first := false
			once.Do(func() { first = true; close(started) })
			if first {
				select {
				case <-refuse:
					return nil, ErrRefused
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			close(reopened)
			return nil, ErrRefused
		}
	})
	p.a.Connect("b")
	<-started
	x, y := net.Pipe()
	defer x.Close()
	go p.a.Serve(y, "b", addrB, nil)
	// Serve reads the first frame only after recording the inbound connection.
	x.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := x.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	close(refuse)
	select {
	case <-reopened:
	case <-time.After(5 * time.Second):
		t.Fatal("lost inbound wake-up")
	}
}

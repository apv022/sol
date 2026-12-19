package solnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

// TestResolverTCP: the host reaches the resolver over TCP too (a stub retries over TCP after a
// truncated answer, and some always use it), with or without the Home landing page.
func TestResolverTCP(t *testing.T) {
	_, hnet := withHost(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dnsAddr, 53))
	if err != nil {
		t.Fatalf("TCP to the resolver: %v", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	for i := range 2 { // two queries on one connection (RFC 7766 pipelining)
		q := query(uint16(0x5000+i), "b-0000000000000b.sol", dnsTypeAAAA)
		if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
			t.Fatal(err)
		}
		var h [2]byte
		if _, err := io.ReadFull(c, h[:]); err != nil {
			t.Fatalf("answer %d: %v", i, err)
		}
		a := make([]byte, binary.BigEndian.Uint16(h[:]))
		if _, err := io.ReadFull(c, a); err != nil {
			t.Fatal(err)
		}
		b16 := addrB.As16()
		if binary.BigEndian.Uint16(a[0:2]) != uint16(0x5000+i) || !bytes.Equal(a[len(a)-16:], b16[:]) {
			t.Fatalf("answer %d: % x", i, a)
		}
	}
}

// TestResolverOtherTCPRefused: TCP to the resolver on another port (Android's Private DNS probes
// port 853) is reset at once instead of hanging until the prober's timeout.
func TestResolverOtherTCPRefused(t *testing.T) {
	_, hnet := withHost(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dnsAddr, 853))
	if err == nil {
		c.Close()
		t.Fatal("port 853 accepted")
	}
	if !errors.Is(err, syscall.ECONNREFUSED) && time.Since(start) > time.Second {
		t.Fatalf("port 853 not refused at once: %v after %v", err, time.Since(start))
	}
}

// TestResolverTruncates: an upstream answer too large for one packet to the host comes back
// truncated (TC set, the question kept) instead of being dropped, so the stub retries over TCP.
func TestResolverTruncates(t *testing.T) {
	big := func(_ context.Context, q []byte) ([]byte, error) {
		a := append([]byte(nil), q...)
		a[2] |= 0x80
		binary.BigEndian.PutUint16(a[6:8], 200)
		for range 200 {
			a = append(a, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 198, 18, 0, 1)
		}
		return a, nil
	}
	_, hnet := withHost(t, func(c *Config) { c.Upstream = big })
	c, err := hnet.DialUDPAddrPort(netip.AddrPort{}, netip.AddrPortFrom(dnsAddr, 53))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	q := query(0x6161, "big.example", dnsTypeA)
	if _, err := c.Write(q); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatalf("no answer to an oversized lookup: %v", err)
	}
	a := buf[:n]
	if n > MTU-48 || binary.BigEndian.Uint16(a[0:2]) != 0x6161 || a[2]&0x82 != 0x82 || binary.BigEndian.Uint16(a[4:6]) != 1 {
		t.Fatalf("not a truncated answer (%d bytes): % x", n, a[:12])
	}
	// The whole answer still arrives over TCP.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tc, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dnsAddr, 53))
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = tc.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...))
	var h [2]byte
	if _, err := io.ReadFull(tc, h[:]); err != nil {
		t.Fatal(err)
	}
	if l := binary.BigEndian.Uint16(h[:]); int(l) != len(q)+200*16 {
		t.Fatalf("TCP answer is %d bytes, want %d", l, len(q)+200*16)
	}
}

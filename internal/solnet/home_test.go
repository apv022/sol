package solnet

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"testing"
	"time"
)

// TestResolverAddressRefusesTCPAtOnce: a browser that tries https:// (typed, HTTPS-First or
// HTTPS-Only) or another port on a name that resolves to the resolver address (home.sol and
// named services do) must be refused at once with a reset, not left to a connect timeout.
func TestResolverAddressRefusesTCPAtOnce(t *testing.T) {
	_, hnet := withHost(t)
	for _, port := range []uint16{443, 8080} {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		start := time.Now()
		c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dnsAddr, port))
		cancel()
		if err == nil {
			c.Close()
			t.Fatalf("port %d accepted", port)
		}
		if errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
			t.Fatalf("port %d black-holed (%v after %s); want an immediate reset", port, err, time.Since(start))
		}
	}
}

// TestResolverOverTCP: DNS over TCP on port 53 gets the same answers as UDP.
func TestResolverOverTCP(t *testing.T) {
	_, hnet := withHost(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	c, err := hnet.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(dnsAddr, 53))
	if err != nil {
		t.Fatalf("no DNS over TCP: %v", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	for i, name := range []string{"b-0000000000000b.sol", "nobody.sol"} {
		q := query(uint16(0x100+i), name, dnsTypeAAAA)
		if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
			t.Fatal(err)
		}
		var n [2]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			t.Fatal(err)
		}
		a := make([]byte, binary.BigEndian.Uint16(n[:]))
		if _, err := io.ReadFull(c, a); err != nil {
			t.Fatal(err)
		}
		want := byte(rcodeNoError)
		if i == 1 {
			want = rcodeNXDomain
		}
		if binary.BigEndian.Uint16(a[0:2]) != uint16(0x100+i) || a[3]&0x0f != want {
			t.Fatalf("%s: wrong answer %x", name, a)
		}
	}
}

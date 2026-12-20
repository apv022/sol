package solnet

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

// TestTruncatedAnswer: an answer too big for one packet becomes header and question with TC
// set, instead of being dropped.
func TestTruncatedAnswer(t *testing.T) {
	q := query(7, "big.example", 16)
	big := append(append([]byte(nil), q...), make([]byte, 2000)...)
	big[2] |= 0x80
	binary.BigEndian.PutUint16(big[6:8], 3)
	tr := fitUDP(q, big, MTU-48)
	if len(tr) != len(q) || tr[2]&0x02 == 0 || tr[2]&0x80 == 0 || binary.BigEndian.Uint16(tr[6:8]) != 0 || binary.BigEndian.Uint16(tr[0:2]) != 7 {
		t.Fatalf("wrong truncated answer %x", tr)
	}
}

// TestResolverEDNS: a query with an EDNS(0) OPT record gets an OPT back, so systemd-resolved
// does not log "Using degraded feature set UDP instead of UDP+EDNS0" and re-probe; a later
// EDNS version gets BADVERS.
func TestResolverEDNS(t *testing.T) {
	p := newPair(t, func(c *Config) {
		c.DNS = dnsAddr
		c.Lookup = func(name string) (netip.Addr, bool) { return addrB, name == "b.sol" }
	})
	opt := func(version byte) []byte {
		q := query(9, "b.sol", dnsTypeAAAA)
		binary.BigEndian.PutUint16(q[10:12], 1)
		return append(q, 0, 0, 41, 0x04, 0xd0, 0, version, 0x80, 0, 0, 0) // DO set, size 1232
	}
	a := p.a.answer(opt(0))
	if binary.BigEndian.Uint16(a[6:8]) != 1 || binary.BigEndian.Uint16(a[10:12]) != 1 || a[3]&0x0f != 0 {
		t.Fatalf("no OPT in the answer: %x", a)
	}
	tail := a[len(a)-11:]
	if tail[0] != 0 || binary.BigEndian.Uint16(tail[1:3]) != 41 || tail[6] != 0 || tail[7]&0x80 != 0 {
		t.Fatalf("wrong OPT record: %x", tail)
	}
	a = p.a.answer(opt(1))
	tail = a[len(a)-11:]
	if binary.BigEndian.Uint16(a[6:8]) != 0 || tail[5] != 1 || a[3]&0x0f != 0 {
		t.Fatalf("EDNS version 1 not BADVERS: %x", a)
	}
}

package solnet

// The resolver (design/SOLNET.md "Names"): in system mode the OS asks the resolver address
// (Config.DNS, an address in my /48 that is no device's) for `*.sol` names. It is answered in
// the host path, so it needs no privileged port and is reachable only from this host: devices'
// packets must be for this device's address (Check), never the resolver's.
//
// Answers: a listed device's name gets its AAAA (TTL 60); its A and other types get an empty
// answer; an unknown .sol name is NXDOMAIN. Other names are forwarded to Config.Upstream when
// set (Android routes all DNS to a VPN's resolver), and refused otherwise (Linux sends only
// ~sol here).

import (
	"context"
	"encoding/binary"
	"net/netip"
	"strings"
)

// DNS record types and codes used here.
const (
	dnsTypeA    = 1
	dnsTypeAAAA = 28
	dnsTypeOPT  = 41
	// ednsUDPSize is the payload size this resolver offers (fits the 1280 MTU).
	ednsUDPSize = 1232
	dnsTTL      = 60

	rcodeNoError  = 0
	rcodeServFail = 2
	rcodeNXDomain = 3
	rcodeRefused  = 5
)

// query answers a UDP packet the host sent to the resolver address (port 53; anything else
// is dropped). The answer is built here as a packet back to the host, so the resolver never
// passes through the user-space stack, which drops packets from its own address.
func (s *Stack) query(h *host, pkt []byte) {
	if pkt[6] != protoUDP || len(pkt) < 48 || binary.BigEndian.Uint16(pkt[42:44]) != 53 {
		return
	}
	sport := binary.BigEndian.Uint16(pkt[40:42])
	q := append([]byte(nil), pkt[48:]...)
	go func() {
		a := s.answer(q)
		if a == nil {
			return
		}
		if len(a) > MTU-48 {
			a = truncated(q, a) // too big for one packet: the client retries over TCP (home.go)
		}
		if a != nil {
			h.write(udpPacket(s.cfg.DNS, s.cfg.Addr, 53, sport, a))
		}
	}()
}

// udpPacket builds an IPv6 UDP packet with a valid checksum.
func udpPacket(src, dst netip.Addr, sport, dport uint16, payload []byte) []byte {
	n := 8 + len(payload)
	p := make([]byte, 40+n)
	p[0] = 6 << 4
	binary.BigEndian.PutUint16(p[4:6], uint16(n))
	p[6], p[7] = protoUDP, 64
	s16, d16 := src.As16(), dst.As16()
	copy(p[8:24], s16[:])
	copy(p[24:40], d16[:])
	u := p[40:]
	binary.BigEndian.PutUint16(u[0:2], sport)
	binary.BigEndian.PutUint16(u[2:4], dport)
	binary.BigEndian.PutUint16(u[4:6], uint16(n))
	copy(u[8:], payload)
	var sum uint32
	add := func(b []byte) {
		for i := 0; i+1 < len(b); i += 2 {
			sum += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		if len(b)%2 == 1 {
			sum += uint32(b[len(b)-1]) << 8
		}
	}
	add(p[8:40])
	sum += uint32(n) + protoUDP
	add(u)
	for sum > 0xffff {
		sum = sum&0xffff + sum>>16
	}
	c := ^uint16(sum)
	if c == 0 {
		c = 0xffff
	}
	binary.BigEndian.PutUint16(u[6:8], c)
	return p
}

// answer builds the response to one query (nil: drop it).
func (s *Stack) answer(q []byte) []byte {
	name, qtype, end, ok := question(q)
	if !ok {
		return nil
	}
	lname := strings.TrimSuffix(strings.ToLower(name), ".")
	if lname != "sol" && !strings.HasSuffix(lname, ".sol") {
		if s.cfg.Upstream != nil {
			ctx, cancel := context.WithTimeout(s.ctx, upstreamTimeout)
			defer cancel()
			if a, err := s.cfg.Upstream(ctx, q); err == nil && len(a) >= 12 && a[0] == q[0] && a[1] == q[1] {
				return a
			}
			return reply(q, end, rcodeServFail, nil)
		}
		return reply(q, end, rcodeRefused, nil)
	}
	var addr netip.Addr
	if lname == "home.sol" && s.cfg.Home != nil && s.cfg.DNS.IsValid() {
		addr, ok = s.cfg.DNS, true
	} else if s.cfg.Lookup != nil {
		addr, ok = s.cfg.Lookup(lname)
	} else {
		ok = false
	}
	if !ok {
		return reply(q, end, rcodeNXDomain, nil)
	}
	if qtype != dnsTypeAAAA {
		return reply(q, end, rcodeNoError, nil)
	}
	a16 := addr.As16()
	return reply(q, end, rcodeNoError, a16[:])
}

// truncated cuts an answer to its header and question with TC set (RFC 1035 4.1.1), so the
// client asks again over TCP; nil if the query cannot be parsed.
func truncated(q, a []byte) []byte {
	_, _, end, ok := question(q)
	if !ok || len(a) < end {
		return nil
	}
	out := append([]byte(nil), a[:end]...)
	out[2] |= 0x02
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	return out
}

// question parses a standard query with exactly one question: its name, type, and where the
// question ends.
func question(q []byte) (name string, qtype uint16, end int, ok bool) {
	if len(q) < 12 || q[2]&0x80 != 0 || q[2]&0x78 != 0 || binary.BigEndian.Uint16(q[4:6]) != 1 {
		return "", 0, 0, false // a response, not a QUERY, or not one question
	}
	var labels []string
	i := 12
	for {
		if i >= len(q) {
			return "", 0, 0, false
		}
		l := int(q[i])
		i++
		if l == 0 {
			break
		}
		if l > 63 || i+l > len(q) {
			return "", 0, 0, false // compression has no place in a question
		}
		labels = append(labels, string(q[i:i+l]))
		i += l
	}
	if i+4 > len(q) || len(labels) == 0 {
		return "", 0, 0, false
	}
	return strings.Join(labels, "."), binary.BigEndian.Uint16(q[i : i+2]), i + 4, true
}

// reply answers q (its question ends at end) with rcode and, given an address, one AAAA. A
// query with an EDNS(0) OPT record gets one back (RFC 6891), so resolvers such as
// systemd-resolved keep their full feature set instead of degrading to plain UDP; a query for a
// later EDNS version gets BADVERS.
func reply(q []byte, end int, rcode byte, aaaa []byte) []byte {
	edns, version := ednsOf(q, end)
	if edns && version != 0 {
		rcode, aaaa = 0, nil
	}
	out := append([]byte(nil), q[:end]...)
	out[2] = 0x84 | q[2]&0x01 // QR, AA, and the client's RD
	out[3] = rcode            // RA 0: this resolver does not recurse
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	if aaaa != nil {
		binary.BigEndian.PutUint16(out[6:8], 1)
		rr := []byte{0xc0, 0x0c, 0, dnsTypeAAAA, 0, 1, 0, 0, 0, dnsTTL, 0, 16}
		out = append(append(out, rr...), aaaa...)
	}
	if edns {
		binary.BigEndian.PutUint16(out[10:12], 1)
		var extRcode byte
		if version != 0 {
			extRcode = 1 // BADVERS (16): upper bits in the OPT TTL, lower 4 in the header
		}
		// root name, type OPT, our UDP payload size, ext-rcode, version 0, flags 0 (no DO), no options
		out = append(out, 0, 0, dnsTypeOPT, byte(ednsUDPSize>>8), byte(ednsUDPSize&0xff), extRcode, 0, 0, 0, 0, 0)
	}
	return out
}

// ednsOf reports whether q carries an OPT record right after its question (where every
// resolver puts it) and its EDNS version.
func ednsOf(q []byte, end int) (bool, byte) {
	if binary.BigEndian.Uint16(q[10:12]) == 0 || end+11 > len(q) || q[end] != 0 || binary.BigEndian.Uint16(q[end+1:end+3]) != dnsTypeOPT {
		return false, 0
	}
	return true, q[end+6]
}

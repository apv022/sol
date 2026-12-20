package solnet

// The resolver (design/SOLNET.md "Names"): in system mode the OS asks the resolver address
// (Config.DNS, an address in my /48 that is no device's) for `*.sol` names. It is answered in
// the host path, so it needs no privileged port and is reachable only from this host: devices'
// packets must be for this device's address (Check), never the resolver's.
//
// Answers: a listed device's name gets its AAAA (TTL 60); its A and other types get an empty
// answer; an unknown .sol name is NXDOMAIN. Other names are forwarded to Config.Upstream when
// set (Android routes all DNS to a VPN's resolver), and refused otherwise (Linux sends only
// ~sol here). Queries come over UDP (query) and TCP (serveDNSTCP, on the host-side stack of
// home.go); a UDP answer too large for one packet is truncated (TC) so the stub retries over TCP.

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
)

// DNS record types and codes used here.
const (
	dnsTypeA    = 1
	dnsTypeAAAA = 28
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
		if a := s.answer(q); a != nil {
			h.write(udpPacket(s.cfg.DNS, s.cfg.Addr, 53, sport, fitUDP(q, a, MTU-48)))
		}
	}()
}

// fitUDP returns a, or when it is larger than max (one packet to the host) a truncated answer:
// its header with TC set and the query's question, no records, so the stub asks again over TCP
// (serveDNSTCP) instead of waiting for an answer that was never sent.
func fitUDP(q, a []byte, max int) []byte {
	if len(a) <= max {
		return a
	}
	var parser dns.Parser
	header, err := parser.Start(a)
	var request dns.Message
	if err != nil || request.Unpack(q) != nil {
		return nil
	}
	header.Truncated = true
	msg := dns.Message{Header: header, Questions: request.Questions}
	out, _ := msg.Pack()
	return out
}

// dnsTCPIdle bounds how long a DNS-over-TCP connection to the resolver may wait for its next
// query; dnsTCPConns bounds how many are served at once.
const (
	dnsTCPIdle  = 10 * time.Second
	dnsTCPConns = 16
)

// serveDNSTCP answers DNS over TCP (RFC 7766 framing, several queries per connection) on the
// resolver address, for the host only (the listener lives on the host-side stack).
func (s *Stack) serveDNSTCP(ln net.Listener) {
	defer s.wg.Done()
	defer ln.Close()
	slots := make(chan struct{}, dnsTCPConns)
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		s.wg.Go(func() {
			defer func() { <-slots }()
			defer c.Close()
			var h [2]byte
			for {
				_ = c.SetDeadline(time.Now().Add(dnsTCPIdle))
				if _, err := io.ReadFull(c, h[:]); err != nil {
					return
				}
				q := make([]byte, binary.BigEndian.Uint16(h[:]))
				if _, err := io.ReadFull(c, q); err != nil {
					return
				}
				a := s.answer(q)
				if a == nil || len(a) > 0xffff {
					return
				}
				if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...)); err != nil {
					return
				}
			}
		})
	}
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
	var req dns.Message
	if req.Unpack(q) != nil || req.Response || req.OpCode != 0 || len(req.Questions) != 1 {
		return nil
	}
	question := req.Questions[0]
	lname := strings.TrimSuffix(strings.ToLower(question.Name.String()), ".")
	if lname == "" {
		return nil
	}
	reply := func(code dns.RCode, addr netip.Addr) []byte {
		msg := dns.Message{Header: dns.Header{ID: req.ID, Response: true, Authoritative: true, RecursionDesired: req.RecursionDesired, RCode: code}, Questions: req.Questions}
		for _, rr := range req.Additionals {
			if rr.Header.Type != dns.TypeOPT {
				continue
			}
			opt := dns.Resource{Header: dns.ResourceHeader{Name: dns.MustNewName("."), Class: MTU - 48}, Body: &dns.OPTResource{}}
			if uint8(rr.Header.TTL>>16) != 0 {
				// BADVERS is extended RCODE 16.
				opt.Header.TTL = 1 << 24
				msg.RCode = 0
				addr = netip.Addr{}
			}
			msg.Additionals = []dns.Resource{opt}
			break
		}
		if addr.IsValid() {
			msg.Answers = []dns.Resource{{Header: dns.ResourceHeader{Name: question.Name, Class: dns.ClassINET, TTL: dnsTTL}, Body: &dns.AAAAResource{AAAA: addr.As16()}}}
		}
		out, _ := msg.Pack()
		return out
	}
	if question.Class != dns.ClassINET {
		return reply(rcodeRefused, netip.Addr{})
	}
	var ok bool
	if lname != "sol" && !strings.HasSuffix(lname, ".sol") {
		if s.cfg.Upstream != nil {
			ctx, cancel := context.WithTimeout(s.ctx, upstreamTimeout)
			defer cancel()
			if a, err := s.cfg.Upstream(ctx, q); err == nil {
				var parser dns.Parser
				if h, e := parser.Start(a); e == nil && h.Response && h.ID == req.ID {
					return a
				}
			}
			return reply(rcodeServFail, netip.Addr{})
		}
		return reply(rcodeRefused, netip.Addr{})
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
		return reply(rcodeNXDomain, netip.Addr{})
	}
	if question.Type != dnsTypeAAAA {
		return reply(rcodeNoError, netip.Addr{})
	}
	return reply(rcodeNoError, addr)
}

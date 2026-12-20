package solnet

// Internet via Anchor on a host that captures everything (Android's VpnService in exit mode,
// design/ANCHOR_EXIT_REVIEW.md): the attached host interface carries every app's packets, and
// this file splits them. Packets for my /48 (devices and the resolver) stay on Solnet exactly as
// in private mode; every other IPv4 and IPv6 packet goes to the exit port, the plaintext side of
// the exit tunnel (a tun.Device the tunnel's WireGuard reads and writes).
//
// Invariants:
//   - Fail closed: with no exit port set, a non-Solnet packet from the host is dropped, never
//     sent anywhere else. (Before exit existed such packets were dropped too; private mode never
//     routes them here.)
//   - The host uses fixed addresses: IPv4 ExitLocal4 and IPv6 its own Solnet address, so its VPN
//     need not change when a link (and the addresses the Anchor assigned) changes. The port
//     translates them one to one to the assigned client addresses on the way out and back on the
//     way in, fixing checksums incrementally. Packets with any other source are dropped.
//   - From the tunnel only packets for the assigned client addresses reach the host, and never
//     one whose source claims to be in my /48 (a device address cannot come from the internet).
//   - Lookups the node itself sends through the tunnel (Query) use ports at or above
//     exitDNSPortMin, outside Android's and Linux's ephemeral ranges, so their answers are never
//     confused with a host flow's.

import (
	"context"
	"encoding/binary"
	"errors"
	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"

	"golang.zx2c4.com/wireguard/tun"
)

// ExitLocal4 is the host's IPv4 address on an exit-mode VPN.
var ExitLocal4 = netip.MustParseAddr("10.90.0.2")

// ExitAddrs are the addresses of one exit link, as the Anchor assigned them.
type ExitAddrs struct {
	Client4 netip.Addr // the source the Anchor accepts for my IPv4
	Client6 netip.Addr // the source the Anchor accepts for my IPv6
	Anchor4 netip.Addr // the Anchor's tunnel address: the resolver through the tunnel
}

// exitQueue bounds packets waiting for the tunnel; past it they are dropped and TCP backs off.
const exitQueue = 512

// exitDNSPortMin is the lowest local port of the node's own lookups through the tunnel.
const exitDNSPortMin = 61000

// ErrNoExit means no exit link is up.
var ErrNoExit = errors.New("solnet: no exit link")

// ExitPort is the plaintext side of one exit tunnel. Read yields the host's packets (already
// translated to the client addresses); Write takes the Anchor's packets for the host.
type ExitPort struct {
	s      *Stack
	a      ExitAddrs
	out    chan []byte
	done   chan struct{}
	once   sync.Once
	events chan tun.Event

	mu      sync.Mutex
	pending map[uint16]chan []byte // the node's own lookups in flight, by local port
	next    uint16

	dropped atomic.Uint64
}

// NewExitPort returns a port for the link with addresses a. It carries nothing until SetExit.
func (s *Stack) NewExitPort(a ExitAddrs) (*ExitPort, error) {
	if !a.Client4.Is4() || !a.Client6.Is6() || a.Client6.Is4In6() || !a.Anchor4.Is4() || s.cfg.Prefix.Contains(a.Anchor4) {
		return nil, errors.New("solnet: invalid exit addresses")
	}
	p := &ExitPort{s: s, a: a, out: make(chan []byte, exitQueue), done: make(chan struct{}),
		events: make(chan tun.Event, 1), pending: map[uint16]chan []byte{}}
	p.events <- tun.EventUp
	return p, nil
}

// SetExit makes p the destination of the host's non-Solnet packets (nil: drop them). It
// returns the port it replaced, which the caller closes.
func (s *Stack) SetExit(p *ExitPort) *ExitPort { return s.exit.Swap(p) }

// Exit returns the current exit port (nil: none).
func (s *Stack) Exit() *ExitPort { return s.exit.Load() }

// exitFromHost takes a packet the host sent when it is not for Solnet: true means it was
// handled (sent to the exit or dropped), false that the Solnet path should route it.
func (s *Stack) exitFromHost(pkt []byte) bool {
	if len(pkt) == 0 {
		return true
	}
	switch pkt[0] >> 4 {
	case 4:
		if p := s.exit.Load(); p != nil {
			p.fromHost4(pkt)
		}
		return true
	case 6:
		_, dst, ok := addrs(pkt)
		if !ok || s.cfg.Prefix.Contains(dst) || dst.IsLinkLocalUnicast() || dst.IsMulticast() || dst.IsLoopback() {
			return false // Solnet (or chatter the Solnet path drops)
		}
		if p := s.exit.Load(); p != nil {
			p.fromHost6(pkt)
		}
		return true
	}
	return true
}

func (p *ExitPort) send(pkt []byte) {
	select {
	case <-p.done:
	case p.out <- pkt:
	default:
		p.dropped.Add(1)
	}
}

func (p *ExitPort) fromHost4(pkt []byte) {
	hl, ok := ipv4Header(pkt)
	if !ok || netip.AddrFrom4([4]byte(pkt[12:16])) != ExitLocal4 {
		return
	}
	pkt = append([]byte(nil), pkt...)
	rewrite4(pkt, hl, 12, p.a.Client4)
	p.send(pkt)
}

func (p *ExitPort) fromHost6(pkt []byte) {
	if netip.AddrFrom16([16]byte(pkt[8:24])) != p.s.cfg.Addr {
		return
	}
	pkt = append([]byte(nil), pkt...)
	if !rewrite6(pkt, 8, p.a.Client6) {
		return
	}
	p.send(pkt)
}

// deliver hands one packet from the tunnel to the host, or to a lookup of the node's own.
func (p *ExitPort) deliver(pkt []byte) {
	if len(pkt) == 0 {
		return
	}
	var h *host
	p.s.mu.Lock()
	h = p.s.host
	p.s.mu.Unlock()
	switch pkt[0] >> 4 {
	case 4:
		hl, ok := ipv4Header(pkt)
		if !ok || netip.AddrFrom4([4]byte(pkt[16:20])) != p.a.Client4 {
			return
		}
		if pkt[9] == protoUDP && len(pkt) >= hl+8 && netip.AddrFrom4([4]byte(pkt[12:16])) == p.a.Anchor4 &&
			binary.BigEndian.Uint16(pkt[hl:hl+2]) == 53 && binary.BigEndian.Uint16(pkt[hl+2:hl+4]) >= exitDNSPortMin {
			p.answer(binary.BigEndian.Uint16(pkt[hl+2:hl+4]), pkt[hl+8:])
			return
		}
		if h == nil {
			return
		}
		pkt = append([]byte(nil), pkt...)
		rewrite4(pkt, hl, 16, ExitLocal4)
		h.write(pkt)
	case 6:
		src, dst, ok := addrs(pkt)
		if !ok || dst != p.a.Client6 || p.s.cfg.Prefix.Contains(src) || h == nil {
			return
		}
		pkt = append([]byte(nil), pkt...)
		if rewrite6(pkt, 24, p.s.cfg.Addr) {
			h.write(pkt)
		}
	}
}

// Query sends one DNS query through the tunnel to the Anchor's resolver and returns its answer.
// The query's EDNS buffer is clamped so the answer fits one tunnel packet (a larger one comes
// back truncated).
func (p *ExitPort) Query(ctx context.Context, q []byte) ([]byte, error) {
	if len(q) < 12 || len(q) > MTU-28 {
		return nil, errors.New("solnet: bad query")
	}
	q = clampEDNS(q, MTU-28)
	var req dns.Parser
	header, err := req.Start(q)
	if err != nil || header.Response {
		return nil, errors.New("invalid query")
	}
	question, err := req.Question()
	if err != nil {
		return nil, err
	}
	ch := make(chan []byte, 1)
	p.mu.Lock()
	var port uint16
	for range 0x10000 - exitDNSPortMin {
		p.next++
		if p.next < exitDNSPortMin {
			p.next = exitDNSPortMin
		}
		if _, used := p.pending[p.next]; !used {
			port = p.next
			break
		}
	}
	if port == 0 {
		p.mu.Unlock()
		return nil, errors.New("solnet: too many lookups in flight")
	}
	p.pending[port] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, port)
		p.mu.Unlock()
	}()
	p.send(udp4Packet(p.a.Client4, p.a.Anchor4, port, 53, q))
	for {
		select {
		case a := <-ch:
			var reply dns.Parser
			if h, err := reply.Start(a); err == nil && h.ID == header.ID && h.Response {
				if actual, err := reply.Question(); err != nil || actual != question {
					continue
				}
				return a, nil
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.done:
			return nil, ErrNoExit
		}
	}
}

func (p *ExitPort) answer(port uint16, payload []byte) {
	p.mu.Lock()
	ch := p.pending[port]
	p.mu.Unlock()
	if ch != nil {
		select {
		case ch <- append([]byte(nil), payload...):
		default:
		}
	}
}

// Dropped counts host packets dropped because the tunnel's queue was full.
func (p *ExitPort) Dropped() uint64 { return p.dropped.Load() }

// --- tun.Device ---

// File is nil: the port is not a kernel device.
func (p *ExitPort) File() *os.File { return nil }

// Read returns the host's next packets for the tunnel.
func (p *ExitPort) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case <-p.done:
		return 0, os.ErrClosed
	case pkt := <-p.out:
		sizes[0] = copy(bufs[0][offset:], pkt)
	}
	n := 1
	for n < len(bufs) {
		select {
		case pkt := <-p.out:
			sizes[n] = copy(bufs[n][offset:], pkt)
			n++
		default:
			return n, nil
		}
	}
	return n, nil
}

// Write takes the Anchor's packets for the host.
func (p *ExitPort) Write(bufs [][]byte, offset int) (int, error) {
	select {
	case <-p.done:
		return 0, os.ErrClosed
	default:
	}
	for _, b := range bufs {
		p.deliver(b[offset:])
	}
	return len(bufs), nil
}

// MTU is the tunnel's MTU.
func (p *ExitPort) MTU() (int, error) { return MTU, nil }

// Name names the port.
func (p *ExitPort) Name() (string, error) { return "solexit", nil }

// Events reports the port up once.
func (p *ExitPort) Events() <-chan tun.Event { return p.events }

// BatchSize is the most packets one Read returns.
func (p *ExitPort) BatchSize() int { return 16 }

// Close detaches the port from its stack if it is still the current one and ends the tunnel's
// reads. It is idempotent.
func (p *ExitPort) Close() error {
	p.once.Do(func() {
		p.s.exit.CompareAndSwap(p, nil)
		close(p.done)
		close(p.events)
	})
	return nil
}

// --- packet helpers ---

// ipv4Header checks an IPv4 packet (version, header length, total length, not a fragment) and
// returns its header length.
func ipv4Header(pkt []byte) (int, bool) {
	if len(pkt) < 20 || pkt[0]>>4 != 4 {
		return 0, false
	}
	hl := int(pkt[0]&0x0f) * 4
	if hl < 20 || hl > len(pkt) || int(binary.BigEndian.Uint16(pkt[2:4])) != len(pkt) {
		return 0, false
	}
	if binary.BigEndian.Uint16(pkt[6:8])&0x3fff != 0 { // MF or a fragment offset
		return 0, false
	}
	return hl, true
}

// csumAdjust updates a ones'-complement checksum for a 16-bit-word change (RFC 1624 eq. 3).
func csumAdjust(sum uint16, old, new []byte) uint16 {
	s := uint32(^sum)
	for i := 0; i+1 < len(old); i += 2 {
		s += uint32(^binary.BigEndian.Uint16(old[i:])) & 0xffff
		s += uint32(binary.BigEndian.Uint16(new[i:]))
	}
	for s > 0xffff {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

// l4Checksum returns where the transport checksum of proto sits (its offset from the transport
// header), and whether proto has one covering the addresses.
func l4Checksum(proto byte, v6 bool) (int, bool) {
	switch proto {
	case protoTCP:
		return 16, true
	case protoUDP:
		return 6, true
	case protoICMPv6:
		return 2, v6
	}
	return 0, false
}

// rewrite4 replaces the IPv4 address at off (12 source, 16 destination) and fixes the header and
// transport checksums.
func rewrite4(pkt []byte, hl, off int, to netip.Addr) {
	old := append([]byte(nil), pkt[off:off+4]...)
	nw := to.As4()
	if string(old) == string(nw[:]) {
		return
	}
	copy(pkt[off:off+4], nw[:])
	binary.BigEndian.PutUint16(pkt[10:12], csumAdjust(binary.BigEndian.Uint16(pkt[10:12]), old, nw[:]))
	if c, ok := l4Checksum(pkt[9], false); ok && len(pkt) >= hl+c+2 {
		at := pkt[hl+c : hl+c+2]
		sum := binary.BigEndian.Uint16(at)
		if pkt[9] == protoUDP && sum == 0 {
			return // no UDP checksum over IPv4
		}
		sum = csumAdjust(sum, old, nw[:])
		if pkt[9] == protoUDP && sum == 0 {
			sum = 0xffff
		}
		binary.BigEndian.PutUint16(at, sum)
	}
}

// rewrite6 replaces the IPv6 address at off (8 source, 24 destination) and fixes the transport
// checksum. Only TCP, UDP and ICMPv6 directly after the header are carried (false otherwise).
func rewrite6(pkt []byte, off int, to netip.Addr) bool {
	c, ok := l4Checksum(pkt[6], true)
	if !ok || len(pkt) < 40+c+2 {
		return false
	}
	old := append([]byte(nil), pkt[off:off+16]...)
	nw := to.As16()
	if string(old) == string(nw[:]) {
		return true
	}
	copy(pkt[off:off+16], nw[:])
	at := pkt[40+c : 40+c+2]
	sum := csumAdjust(binary.BigEndian.Uint16(at), old, nw[:])
	if pkt[6] == protoUDP && sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(at, sum)
	return true
}

// udp4Packet builds an IPv4 UDP packet with valid checksums.
func udp4Packet(src, dst netip.Addr, sport, dport uint16, payload []byte) []byte {
	n := 8 + len(payload)
	p := make([]byte, 20+n)
	p[0], p[8], p[9] = 0x45, 64, protoUDP
	binary.BigEndian.PutUint16(p[2:4], uint16(20+n))
	s4, d4 := src.As4(), dst.As4()
	copy(p[12:16], s4[:])
	copy(p[16:20], d4[:])
	binary.BigEndian.PutUint16(p[10:12], ^ones(p[:20], 0))
	u := p[20:]
	binary.BigEndian.PutUint16(u[0:2], sport)
	binary.BigEndian.PutUint16(u[2:4], dport)
	binary.BigEndian.PutUint16(u[4:6], uint16(n))
	copy(u[8:], payload)
	sum := ones(p[12:20], uint32(protoUDP)+uint32(n))
	sum = ones(u, uint32(sum))
	c := ^sum
	if c == 0 {
		c = 0xffff
	}
	binary.BigEndian.PutUint16(u[6:8], c)
	return p
}

// ones adds b to a ones'-complement sum.
func ones(b []byte, start uint32) uint16 {
	s := start
	for i := 0; i+1 < len(b); i += 2 {
		s += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	if len(b)%2 == 1 {
		s += uint32(b[len(b)-1]) << 8
	}
	for s > 0xffff {
		s = s&0xffff + s>>16
	}
	return uint16(s)
}

// clampEDNS lowers the UDP payload size of q's EDNS record (if any) to at most max. Only a query
// whose additional section is exactly one OPT record at the end is changed.
func clampEDNS(q []byte, max int) []byte {
	var m dns.Message
	if m.Unpack(q) != nil || len(m.Questions) != 1 || len(m.Answers) != 0 || len(m.Authorities) != 0 || len(m.Additionals) != 1 {
		return q
	}
	h := &m.Additionals[0].Header
	if h.Type != dns.TypeOPT || int(h.Class) <= max {
		return q
	}
	h.Class = dns.Class(max)
	if out, err := m.Pack(); err == nil && len(out) <= max {
		return out
	}
	return q
}

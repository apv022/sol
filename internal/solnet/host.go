package solnet

// System mode (design/SOLNET.md): a real interface (a Linux TUN, an Android VpnService) carries
// the host's own programs onto Solnet, beside the user-space stack, which stays up for the
// proxy, `sol nc` and every inbound connection.
//
// Invariants:
//   - The host is attached with only my /48 routed to it (the caller installs the interface;
//     this package moves packets). Packets the host sends are forwarded only if their source is
//     this device and their destination a listed device (or the resolver address).
//   - The host never sees an unsolicited packet from another device. A packet from a stream goes
//     to the host only when it answers a flow the host started (flowTable); everything else,
//     and every bare TCP SYN, goes to the user-space stack, whose listeners are exactly my
//     shared services. So system mode exposes nothing that user mode does not: a program
//     listening on the host is reached over Solnet only as a `sol service`, through the stack.
//   - DetachHost (and Close) closes the interface, which removes its address and route with it.

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// hostOffset is the headroom before each packet in host buffers: a Linux TUN with offloads
// needs room for its virtio header (10 bytes) in front of a packet it writes.
const hostOffset = 16

// ErrHostAttached means a host interface is already attached.
var ErrHostAttached = errors.New("solnet: a host interface is already attached")

// host is an attached host interface.
type host struct {
	home tun.Device
	dev  tun.Device
	done chan struct{}
	mu   sync.Mutex // serialises writes into dev
	buf  []byte
}

// AttachHost attaches a host interface (system mode): packets it sends to my devices go onto
// their streams, and answers to its flows come back to it. The stack takes ownership of dev:
// DetachHost and Close close it.
func (s *Stack) AttachHost(dev tun.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		dev.Close()
		return ErrClosed
	}
	if s.host != nil {
		return ErrHostAttached
	}
	h := &host{dev: dev, done: make(chan struct{}), buf: make([]byte, hostOffset+maxFrame)}
	if s.cfg.DNS.IsValid() {
		if err := s.attachHome(h); err != nil {
			dev.Close()
			return err
		}
	}
	s.host = h
	s.flows.reset()
	s.wg.Add(1)
	go s.readHost(h)
	s.changed()
	return nil
}

// DetachHost closes the host interface, if one is attached (system mode off): the OS removes
// its address and route with it, and the flows it had end.
func (s *Stack) DetachHost() {
	s.mu.Lock()
	h := s.host
	s.host = nil
	s.flows.reset()
	s.mu.Unlock()
	if h != nil {
		h.close()
		s.changed()
	}
}

// HostAttached reports whether a host interface is attached.
func (s *Stack) HostAttached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.host != nil
}

func (h *host) close() {
	select {
	case <-h.done:
	default:
		close(h.done)
		h.dev.Close()
	}
}

// write hands one packet to the host.
func (h *host) write(pkt []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := copy(h.buf[hostOffset:], pkt)
	_, _ = h.dev.Write([][]byte{h.buf[:hostOffset+n]}, hostOffset)
}

// toHost returns the host to hand pkt (from a stream, already checked) to, or nil when the
// stack should take it.
func (s *Stack) toHost(pkt []byte) *host {
	s.mu.Lock()
	h := s.host
	s.mu.Unlock()
	if h == nil || !s.flows.inbound(pkt) {
		return nil
	}
	return h
}

// readHost forwards what the host sends: to a device's stream, or to the resolver in the stack.
func (s *Stack) readHost(h *host) {
	defer s.wg.Done()
	if h.home != nil {
		defer h.home.Close()
	}
	defer func() {
		// The interface went away (closed here, or by the OS: Android revoking the VPN):
		// forget it, so status stops claiming system routing.
		h.close()
		s.mu.Lock()
		gone := s.host == h
		if gone {
			s.host = nil
			s.flows.reset()
		}
		s.mu.Unlock()
		if gone {
			s.changed()
		}
	}()
	n := h.dev.BatchSize()
	if n < 1 {
		n = 1
	}
	bufs, sizes := make([][]byte, n), make([]int, n)
	for i := range bufs {
		bufs[i] = make([]byte, hostOffset+maxFrame)
	}
	for {
		cnt, err := h.dev.Read(bufs, sizes, hostOffset)
		if err != nil {
			return
		}
		for i := 0; i < cnt; i++ {
			s.fromHost(h, bufs[i][hostOffset:hostOffset+sizes[i]])
		}
	}
}

// fromHost routes one packet the host sent.
func (s *Stack) fromHost(h *host, pkt []byte) {
	if s.exitFromHost(pkt) {
		return
	}
	src, dst, ok := addrs(pkt)
	if !ok || src != s.cfg.Addr {
		return // link-local chatter, another source: never leaves
	}
	if s.cfg.DNS.IsValid() && dst == s.cfg.DNS {
		// TCP for the resolver address (the Home page on 80, DNS over TCP on 53) goes to its own
		// small stack, which also resets every other port at once (Private DNS probes 853).
		if h.home != nil && len(pkt) >= 60 && pkt[6] == protoTCP {
			_, _ = h.home.Write([][]byte{append([]byte(nil), pkt...)}, 0)
			return
		}
		s.query(h, pkt)
		return
	}
	if dst == s.cfg.Addr || !s.cfg.Prefix.Contains(dst) {
		return
	}
	peer, ok := s.cfg.Route(dst)
	if !ok {
		return
	}
	s.flows.outbound(pkt)
	l := s.link(peer, false)
	if l == nil {
		return
	}
	select {
	case l.q <- append([]byte(nil), pkt...):
	default:
	}
}

// --- flows ---

// Flow idle timeouts: an idle ssh session without keepalives must survive, a DNS-like UDP
// exchange need not linger.
const (
	tcpIdle  = 24 * time.Hour
	udpIdle  = 3 * time.Minute
	icmpIdle = time.Minute
	// maxFlows bounds the table; past it, new host flows are not tracked (their answers go to
	// the stack, which resets them) rather than evicting live ones.
	maxFlows = 65536
)

const (
	protoTCP    = 6
	protoUDP    = 17
	protoICMPv6 = 58
)

// flowKey is a host flow seen from this device: protocol, my port (an ICMPv6 echo's id), and
// the remote address and port.
type flowKey struct {
	proto  uint8
	local  uint16
	remote netip.Addr
	rport  uint16
}

// flowTable remembers the flows the host started, so their answers go back to it.
type flowTable struct {
	mu   sync.Mutex
	m    map[flowKey]time.Time
	adds int
	now  func() time.Time
}

func (f *flowTable) reset() {
	f.mu.Lock()
	f.m = nil
	f.mu.Unlock()
}

func (f *flowTable) clock() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

// parse returns pkt's protocol and ports (an echo's id as the port on both sides), whether it
// is a bare TCP SYN, and whether it is a protocol flows track. Packets with extension headers
// are not tracked.
func parse(pkt []byte) (proto uint8, sport, dport uint16, bareSYN, ok bool) {
	proto = pkt[6]
	l4 := pkt[40:]
	switch proto {
	case protoTCP:
		if len(l4) < 20 {
			return 0, 0, 0, false, false
		}
		flags := l4[13]
		return proto, binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), flags&0x02 != 0 && flags&0x10 == 0, true
	case protoUDP:
		if len(l4) < 8 {
			return 0, 0, 0, false, false
		}
		return proto, binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), false, true
	case protoICMPv6:
		if len(l4) < 8 || (l4[0] != 128 && l4[0] != 129) { // echo request, reply
			return 0, 0, 0, false, false
		}
		id := binary.BigEndian.Uint16(l4[4:6])
		return proto, id, id, false, true
	}
	return 0, 0, 0, false, false
}

func idle(proto uint8) time.Duration {
	switch proto {
	case protoTCP:
		return tcpIdle
	case protoUDP:
		return udpIdle
	}
	return icmpIdle
}

// outbound records (or refreshes) the flow of a packet the host sends. Only an echo request
// starts an ICMPv6 flow; an echo reply from the host would answer a peer's ping, which the
// host never receives.
func (f *flowTable) outbound(pkt []byte) {
	proto, sport, dport, _, ok := parse(pkt)
	if !ok || proto == protoICMPv6 && pkt[40] != 128 {
		return
	}
	_, dst, _ := addrs(pkt)
	k := flowKey{proto: proto, local: sport, remote: dst, rport: dport}
	if proto == protoICMPv6 {
		k.rport = 0
	}
	now := f.clock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[flowKey]time.Time{}
	}
	if _, known := f.m[k]; !known {
		f.adds++
		if f.adds%1024 == 0 || len(f.m) >= maxFlows {
			for key, t := range f.m {
				if now.Sub(t) > idle(key.proto) {
					delete(f.m, key)
				}
			}
		}
		if len(f.m) >= maxFlows {
			return
		}
	}
	f.m[k] = now
}

// inbound reports whether pkt (from a stream) answers a live host flow, refreshing it. A bare
// TCP SYN never does: a new connection from a device always meets the service gate.
func (f *flowTable) inbound(pkt []byte) bool {
	proto, sport, dport, bare, ok := parse(pkt)
	if !ok || bare || proto == protoICMPv6 && pkt[40] != 129 {
		return false
	}
	src, _, _ := addrs(pkt)
	k := flowKey{proto: proto, local: dport, remote: src, rport: sport}
	if proto == protoICMPv6 {
		k.rport = 0
	}
	now := f.clock()
	f.mu.Lock()
	defer f.mu.Unlock()
	t, known := f.m[k]
	if !known {
		return false
	}
	if now.Sub(t) > idle(proto) {
		delete(f.m, k)
		return false
	}
	f.m[k] = now
	return true
}

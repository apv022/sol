// Package solnet carries IP packets between my own devices over Sol sessions, in a user-space
// TCP/IP stack (design/SOLNET.md "How traffic flows", user mode).
//
// The device holds its derived Solnet address in a gVisor stack (wireguard-go's tun/netstack,
// the only third-party code the daemon uses). Packets the stack sends to another address in my
// /48 go onto a packet stream with that device; packets arriving on a stream from a device go
// into the stack. The daemon decides who may open streams and maps addresses to devices; this
// package moves and checks packets.
//
// Invariants:
//   - Streams are one-way: the device that opens one sends packets on it, the device that
//     accepted it only reads. Each side opens its own stream for its own packets, so nothing
//     needs a tie-break, and each packet is checked by the device it is going to.
//   - Every packet read from a stream is checked (Check): IPv6, a length that matches its
//     header, its source the address of the device that opened the stream, its destination
//     this device. Anything else is dropped.
//   - A packet the stack sends is forwarded only if its source is this device and Route maps
//     its destination to a device; nothing else leaves the stack.
//   - A stream is a byte stream of frames: u16 big-endian length | packet. Frames are at most
//     65535 bytes; the stack's MTU (MTU) keeps packets far below that.
//   - Cut and Close end everything at once: streams, and every TCP connection on the stack
//     with the device, so an open ssh session ends rather than hanging.
//   - Nothing is polled: queues wake writers, stream ends wake their owners.
package solnet

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apv022/sol/internal/solnet/netstack"
	"golang.zx2c4.com/wireguard/tun"
)

// MTU is the stack's link MTU: the IPv6 minimum, so a packet always fits whatever path the
// session underneath takes (WireGuard, Tor, Bluetooth).
const MTU = 1280

// maxFrame is the largest packet a frame can carry (its length is a u16).
const maxFrame = 0xffff

// queueLen bounds the packets waiting for one device's stream, like a NIC's ring: when it is
// full, packets are dropped and TCP backs off.
const queueLen = 512

// RetryAfter is how long packets for a device whose stream could not be opened are dropped
// before the next packet tries again (an explicit Dial always tries at once).
var RetryAfter = time.Second

// openTimeout bounds opening a stream (dialing the session if needed, and the upgrade).
const openTimeout = 20 * time.Second

// Errors.
var (
	ErrClosed  = errors.New("solnet: stopped")
	ErrNoRoute = errors.New("solnet: not a device on my network")
	// ErrRefused, wrapped by Config.Open, means the device answered and refused the stream
	// (Solnet off there, or it no longer counts me as its device): a definite no, so the
	// stack ends its connections with that device instead of letting them hang.
	ErrRefused = errors.New("solnet: the device refused the stream")
)

// Check reports whether pkt is a well-formed IPv6 packet from src to dst: version 6, a payload
// length that matches the packet's size, and exactly those addresses. Packets from a stream
// are checked against the device that opened it and this device.
func Check(pkt []byte, src, dst netip.Addr) bool {
	s, d, ok := addrs(pkt)
	return ok && s == src && d == dst
}

// addrs returns a well-formed IPv6 packet's source and destination.
func addrs(pkt []byte) (src, dst netip.Addr, ok bool) {
	if len(pkt) < 40 || pkt[0]>>4 != 6 || int(binary.BigEndian.Uint16(pkt[4:6]))+40 != len(pkt) {
		return netip.Addr{}, netip.Addr{}, false
	}
	return netip.AddrFrom16([16]byte(pkt[8:24])), netip.AddrFrom16([16]byte(pkt[24:40])), true
}

// WriteFrame writes one packet as a frame.
func WriteFrame(w io.Writer, pkt []byte) error {
	if len(pkt) > maxFrame {
		return errors.New("solnet: packet too large")
	}
	var h [2]byte
	binary.BigEndian.PutUint16(h[:], uint16(len(pkt)))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	_, err := w.Write(pkt)
	return err
}

// ReadFrame reads one frame into buf (at least maxFrame bytes) and returns the packet.
func ReadFrame(r io.Reader, buf []byte) ([]byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(h[:]))
	if _, err := io.ReadFull(r, buf[:n]); err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// Config configures a Stack.
type Config struct {
	// Addr is this device's Solnet address; Prefix is my personal /48.
	Addr   netip.Addr
	Prefix netip.Prefix
	// Route maps an address to the device it belongs to (a key the daemon understands, the
	// device ID); false for anything that is not another listed device of mine.
	Route func(dst netip.Addr) (peer string, ok bool)
	// Open opens a packet stream to peer: an accepted, upgraded session stream. The daemon
	// gates it (both ends opted in, the device on my signed list).
	Open func(ctx context.Context, peer string) (net.Conn, error)
	// OnChange, if set, is called (in its own goroutine) when a stream to a device came up or
	// ended, so the status can be pushed.
	OnChange func()
	Log      *slog.Logger

	// DNS, if valid, is the resolver's address (in Prefix, no device's): `*.sol` queries the
	// host sends there are answered (dns.go). Lookup maps a lower-case .sol
	// name to a listed device's address; Upstream, if set, answers every other name (Android,
	// where the VPN's resolver gets all of the phone's queries).
	// Home and HomeTLS serve host-only listeners at the resolver address.
	// Neither listener is registered on the peer-facing stack.
	Home, HomeTLS func(net.Listener)
	DNS           netip.Addr
	Lookup        func(name string) (netip.Addr, bool)
	Upstream      func(ctx context.Context, query []byte) ([]byte, error)
}

// upstreamTimeout bounds forwarding one query to Config.Upstream.
const upstreamTimeout = 5 * time.Second

// Stack is one device's Solnet stack. Safe for concurrent use.
type Stack struct {
	exit atomic.Pointer[ExitPort]
	cfg  Config
	dev  tun.Device
	net  *netstack.Net
	ctx  context.Context

	cancel context.CancelFunc
	wg     sync.WaitGroup // the router and the links' goroutines
	serves sync.WaitGroup // Serve calls in progress

	mu      sync.Mutex
	closed  bool
	links   map[string]*link                     // outbound stream per device
	failed  map[string]time.Time                 // when opening a stream to a device last failed
	inbound map[string]map[net.Conn]struct{}     // streams devices opened to me
	conns   map[netip.Addr]map[net.Conn]struct{} // TCP connections on the stack, by remote address
	host    *host                                // the attached host interface (system mode)
	flows   flowTable                            // flows the host started (host.go)
}

// link is the outbound packet stream to one device.
type link struct {
	peer      string
	q         chan []byte
	ready     chan struct{} // closed once opening finished (err says how)
	err       error
	conn      net.Conn
	up        time.Time
	done      chan struct{} // closed by stop
	once      sync.Once
	peerReady bool // accepted an inbound stream during this open, under Stack.mu
	cut       bool // stopped on purpose (Cut, Close): do not reopen; under Stack.mu
}

func (l *link) stop() { l.once.Do(func() { close(l.done) }) }

// New starts a stack holding cfg.Addr.
func New(cfg Config) (*Stack, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if !cfg.Addr.Is6() || !cfg.Prefix.Contains(cfg.Addr) {
		return nil, errors.New("solnet: the address must be inside the prefix")
	}
	if cfg.DNS.IsValid() && (!cfg.Prefix.Contains(cfg.DNS) || cfg.DNS == cfg.Addr) {
		return nil, errors.New("solnet: the resolver address must be another address inside the prefix")
	}
	dev, tnet, err := netstack.CreateNetTUN([]netip.Addr{cfg.Addr}, MTU)
	if err != nil {
		return nil, err
	}
	s := &Stack{cfg: cfg, dev: dev, net: tnet, links: map[string]*link{}, failed: map[string]time.Time{},
		inbound: map[string]map[net.Conn]struct{}{}, conns: map[netip.Addr]map[net.Conn]struct{}{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.wg.Add(1)
	go s.route()
	return s, nil
}

// Addr returns this device's address on the stack.
func (s *Stack) Addr() netip.Addr { return s.cfg.Addr }

// Close stops the stack: every stream and TCP connection ends.
func (s *Stack) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	h := s.host
	s.host = nil
	links := s.links
	s.links = map[string]*link{}
	for _, l := range links {
		l.cut = true
	}
	var cs []net.Conn
	for _, m := range s.inbound {
		for c := range m {
			cs = append(cs, c)
		}
	}
	for _, m := range s.conns {
		for c := range m {
			cs = append(cs, c)
		}
	}
	s.mu.Unlock()
	if h != nil {
		h.close()
	}
	s.cancel()
	for _, l := range links {
		l.stop()
	}
	for _, c := range cs {
		c.Close()
	}
	s.serves.Wait() // nothing writes into the stack once it is closing
	// The router keeps reading while the device closes, so a packet the stack is handing over
	// is never left blocked.
	err := s.dev.Close()
	s.wg.Wait()
	return err
}

// route forwards packets the stack sends onto the destination device's stream.
func (s *Stack) route() {
	defer s.wg.Done()
	bufs, sizes := [][]byte{make([]byte, maxFrame)}, []int{0}
	for {
		n, err := s.dev.Read(bufs, sizes, 0)
		if err != nil {
			return
		}
		if n == 0 {
			continue
		}
		pkt := bufs[0][:sizes[0]]
		src, dst, ok := addrs(pkt)
		if !ok || src != s.cfg.Addr || dst == s.cfg.Addr || !s.cfg.Prefix.Contains(dst) {
			continue
		}
		peer, ok := s.cfg.Route(dst)
		if !ok {
			continue
		}
		l := s.link(peer, false)
		if l == nil {
			continue
		}
		select {
		case l.q <- append([]byte(nil), pkt...):
		default: // full: drop, as a NIC would
		}
	}
}

// link returns the outbound link to peer, starting one if there is none. A packet (force
// false) does not start one within RetryAfter of a failed open; a Dial (force true) does.
func (s *Stack) link(peer string, force bool) *link {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if l := s.links[peer]; l != nil {
		return l
	}
	if t, ok := s.failed[peer]; ok && !force && time.Since(t) < RetryAfter {
		return nil
	}
	l := &link{peer: peer, q: make(chan []byte, queueLen), ready: make(chan struct{}), done: make(chan struct{})}
	s.links[peer] = l
	s.wg.Add(1)
	go s.run(l)
	return l
}

// Ensure opens the stream to peer now if there is none and waits for it: callers learn at
// once that a device refuses (Solnet off there) instead of waiting for TCP to give up.
func (s *Stack) Ensure(ctx context.Context, peer string) error {
	l := s.link(peer, true)
	if l == nil {
		return ErrClosed
	}
	select {
	case <-l.ready:
		return l.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Connect opens the stream to peer in the background, if there is none.
func (s *Stack) Connect(peer string) { s.link(peer, true) }

// run opens a link's stream and writes its queued packets until the stream or the link ends.
func (s *Stack) run(l *link) {
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(s.ctx, openTimeout)
	go func() { // a Cut while opening abandons the open
		select {
		case <-l.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	conn, err := s.cfg.Open(ctx, l.peer)
	cancel()
	s.mu.Lock()
	if err == nil && (s.closed || s.links[l.peer] != l) {
		conn.Close()
		err = ErrClosed
	}
	if err != nil {
		retry := l.peerReady && s.links[l.peer] == l && !s.closed && !l.cut
		if s.links[l.peer] == l {
			delete(s.links, l.peer)
		}
		s.failed[l.peer] = time.Now()
		l.err = err
		close(l.ready)
		var cs []net.Conn
		if errors.Is(err, ErrRefused) {
			for a, m := range s.conns {
				if p, ok := s.cfg.Route(a); ok && p == l.peer {
					for c := range m {
						cs = append(cs, c)
					}
				}
			}
		}
		s.mu.Unlock()
		for _, c := range cs {
			c.Close()
		}
		if retry {
			s.Connect(l.peer)
		}
		s.cfg.Log.Debug("solnet: no stream to device", "peer", short(l.peer), "err", err)
		return
	}
	delete(s.failed, l.peer)
	l.conn, l.up = conn, time.Now()
	close(l.ready)
	s.mu.Unlock()
	s.changed()

	// The far end never writes: a read returns only when the stream ends (it was cut there,
	// or the session died), which ends the link at once rather than at the next packet.
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		l.stop()
	}()
	bw := bufio.NewWriterSize(conn, 64<<10)
	err = nil
write:
	for err == nil {
		select {
		case p := <-l.q:
			err = WriteFrame(bw, p)
			for more := true; more && err == nil; { // batch whatever else is queued, then flush
				select {
				case p := <-l.q:
					err = WriteFrame(bw, p)
				default:
					more = false
				}
			}
			if err == nil {
				err = bw.Flush()
			}
		case <-l.done:
			break write
		}
	}
	l.stop()
	conn.Close()
	s.mu.Lock()
	if s.links[l.peer] == l {
		delete(s.links, l.peer)
	}
	// A stream that ended by itself (its session was replaced by one on a better path, a
	// network blip, or the device turned Solnet off) is reopened, so the device stays
	// reachable without waiting for a packet, and a refusal ends the connections with it. One
	// that dies straight away is retried only after RetryAfter, so a flapping device never
	// spins.
	reopen := !s.closed && !l.cut
	wait := RetryAfter - time.Since(l.up)
	s.mu.Unlock()
	s.changed()
	if reopen {
		if wait <= 0 {
			s.link(l.peer, true)
		} else {
			time.AfterFunc(wait, func() { s.link(l.peer, true) })
		}
	}
}

func (s *Stack) changed() {
	if s.cfg.OnChange != nil {
		go s.cfg.OnChange()
	}
}

// Reachable reports whether a packet stream to peer is up: that device has Solnet on and
// accepted this one.
func (s *Stack) Reachable(peer string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.links[peer]
	return l != nil && l.conn != nil
}

// Serve takes a stream peer opened to this device: it registers the stream (so Cut, Prune and
// Close reach it), checks that src is still peer's routed address, and only then calls accept
// (which answers the opener, e.g. with 101). It then puts the stream's valid packets into the
// stack until the stream ends or is cut. Every packet must come from src (Check). It closes
// conn. Registering before the check and the answer means a device removed at the same moment
// is either seen as gone by the check or cut by the Prune that follows the new routes: its
// stream never outlives the removal.
func (s *Stack) Serve(conn net.Conn, peer string, src netip.Addr, accept func() error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		conn.Close()
		return
	}
	if s.inbound[peer] == nil {
		s.inbound[peer] = map[net.Conn]struct{}{}
	}
	s.inbound[peer][conn] = struct{}{}
	s.serves.Add(1)
	s.mu.Unlock()
	defer func() {
		conn.Close()
		s.mu.Lock()
		delete(s.inbound[peer], conn)
		if len(s.inbound[peer]) == 0 {
			delete(s.inbound, peer)
		}
		s.mu.Unlock()
		s.serves.Done()
	}()
	if p, ok := s.cfg.Route(src); !ok || p != peer {
		return
	}
	if accept != nil && accept() != nil {
		return
	}
	// The previous outgoing open may still be receiving a refusal from
	// before this peer turned Solnet on. Remember this one wake-up if
	// Connect would coalesce it with the pending open.
	s.mu.Lock()
	pending := s.links[peer]
	if pending != nil && pending.conn == nil {
		pending.peerReady = true
	}
	s.mu.Unlock()
	if pending == nil {
		// The device just turned Solnet on (or came back): open my stream to it too, so it
		// shows as reachable here and its first answer does not wait for the open.
		s.Connect(peer)
	}
	br := bufio.NewReaderSize(conn, 64<<10)
	buf := make([]byte, maxFrame)
	dropped := 0
	for {
		pkt, err := ReadFrame(br, buf)
		if err != nil {
			if dropped > 0 {
				s.cfg.Log.Info("solnet: dropped packets with a wrong address", "peer", short(peer), "count", dropped)
			}
			return
		}
		if !Check(pkt, src, s.cfg.Addr) {
			dropped++
			continue
		}
		if h := s.toHost(pkt); h != nil { // an answer to a flow the host started
			h.write(pkt)
			continue
		}
		// The stack copies the packet, so buf is reused.
		if _, err := s.dev.Write([][]byte{pkt}, 0); err != nil {
			return
		}
	}
}

// Cut ends everything with one device: its streams both ways and every TCP connection on the
// stack with addr (its address).
func (s *Stack) Cut(peer string, addr netip.Addr) {
	s.Prune(func(p string) bool { return p != peer }, func(a netip.Addr) bool { return a != addr })
}

// Prune cuts every device keep rejects and every TCP connection whose remote address keepAddr
// rejects (devices removed from my list).
func (s *Stack) Prune(keep func(peer string) bool, keepAddr func(netip.Addr) bool) {
	s.mu.Lock()
	var ls []*link
	var cs []net.Conn
	for p, l := range s.links {
		if !keep(p) {
			l.cut = true
			ls = append(ls, l)
			delete(s.links, p)
		}
	}
	for p, m := range s.inbound {
		if !keep(p) {
			for c := range m {
				cs = append(cs, c)
			}
		}
	}
	for a, m := range s.conns {
		if !keepAddr(a) {
			for c := range m {
				cs = append(cs, c)
			}
		}
	}
	s.mu.Unlock()
	for _, l := range ls {
		l.stop()
	}
	for _, c := range cs {
		c.Close()
	}
	if len(ls) > 0 {
		s.changed()
	}
}

// Dial opens a TCP connection through the stack to a device of mine (or this one). It makes
// sure the packet stream to that device is up first, so a refusal is an immediate error.
func (s *Stack) Dial(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
	if to.Addr() != s.cfg.Addr {
		peer, ok := s.cfg.Route(to.Addr())
		if !ok || !s.cfg.Prefix.Contains(to.Addr()) {
			return nil, ErrNoRoute
		}
		if err := s.Ensure(ctx, peer); err != nil {
			return nil, &StreamError{Err: err}
		}
	}
	c, err := s.net.DialContextTCPAddrPort(ctx, to)
	if err != nil {
		return nil, err
	}
	return s.track(c, to.Addr())
}

// StreamError means the packet stream to the device could not be opened: it is offline, has
// Solnet off, or is not mine.
type StreamError struct{ Err error }

func (e *StreamError) Error() string {
	return "solnet: the device is not reachable over Solnet: " + e.Err.Error()
}
func (e *StreamError) Unwrap() error { return e.Err }

// Listen accepts TCP connections to port on this device's address. Accepted connections are
// tracked, so Cut and Close end them.
func (s *Stack) Listen(port uint16) (net.Listener, error) {
	ln, err := s.net.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.Addr, port))
	if err != nil {
		return nil, err
	}
	return &listener{Listener: ln, s: s}, nil
}

type listener struct {
	net.Listener
	s *Stack
}

// Accept returns the next connection, tracked by its remote address.
func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ra := c.RemoteAddr()
		if ra == nil { // reset by the other side before it was accepted
			c.Close()
			continue
		}
		ap, err := netip.ParseAddrPort(ra.String())
		if err != nil {
			c.Close()
			continue
		}
		if tc, err := l.s.track(c, ap.Addr().Unmap()); err == nil {
			return tc, nil
		}
	}
}

// track registers c under its remote address until it is closed.
func (s *Stack) track(c net.Conn, remote netip.Addr) (net.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		c.Close()
		return nil, ErrClosed
	}
	tc := &conn{Conn: c, s: s, remote: remote, la: c.LocalAddr(), ra: c.RemoteAddr()}
	if tc.la == nil || tc.ra == nil { // it ended meanwhile
		c.Close()
		return nil, net.ErrClosed
	}
	if s.conns[remote] == nil {
		s.conns[remote] = map[net.Conn]struct{}{}
	}
	s.conns[remote][tc] = struct{}{}
	return tc, nil
}

// conn is a TCP connection on the stack.
type conn struct {
	net.Conn
	s      *Stack
	remote netip.Addr
	la, ra net.Addr
	once   sync.Once
}

// LocalAddr and RemoteAddr are the ends the connection had when it opened. The stack forgets
// them once the other side resets it and answers nil, which callers of net.Conn don't expect.
func (c *conn) LocalAddr() net.Addr  { return c.la }
func (c *conn) RemoteAddr() net.Addr { return c.ra }

// Close closes the connection and forgets it.
func (c *conn) Close() error {
	c.once.Do(func() {
		c.s.mu.Lock()
		delete(c.s.conns[c.remote], c)
		if len(c.s.conns[c.remote]) == 0 {
			delete(c.s.conns, c.remote)
		}
		c.s.mu.Unlock()
	})
	return c.Conn.Close()
}

// CloseWrite half-closes the connection (sends FIN), so a client's end of input reaches the
// far side while its answer still flows back.
func (c *conn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Close()
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

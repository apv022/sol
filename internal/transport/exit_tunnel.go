package transport

// Anchor exit tunnel: the packet path of "Internet via Anchor" (design/ANCHOR_EXIT_REVIEW.md).
//
// The tunnel is one wireguard-go peer carried inside a stream of an already authenticated Sol
// session to a sibling device. No UDP socket is opened and no endpoint can roam: packetBind's
// only "endpoint" is the stream. Each side generates a fresh X25519 key per stream, so a key
// never outlives the session that carried it. The Anchor's peer accepts only the client's
// assigned tunnel addresses as sources (cryptokey routing drops anything else), which is the
// first of two independent anti-spoofing checks (the Anchor's nftables policy is the second).
//
// The OS layer is not part of this file: the caller passes in a tun.Device (a kernel TUN on
// Linux, the VpnService fd on Android, a gVisor netstack in tests).

import (
	"bufio"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// ExitProtocol is the version of the exit stream's hello messages.
const ExitProtocol = 1

// ExitMTU is the MTU of both ends of the tunnel. It leaves room for WireGuard's 32-byte header,
// its 16-byte tag and the 2-byte frame length inside the 2048-byte frame limit.
const ExitMTU = 1280

// exitFrameMax bounds one framed WireGuard datagram on the stream.
const exitFrameMax = 2048

// exitHelloMax bounds one hello line, so a peer cannot make the other side buffer without end.
const exitHelloMax = 4096

// ExitRequest is what a client asks for. It carries no address, route or command: the Anchor
// decides everything else from its own local configuration.
type ExitRequest struct {
	// HomeLAN asks for the Anchor's approved home subnets too. The Anchor grants them only
	// when its owner enabled them locally and authorized this client for them.
	HomeLAN bool
}

// ExitAssignment is what the Anchor assigned to one client for one stream.
type ExitAssignment struct {
	Client4, Client6 netip.Prefix // the client's tunnel addresses (with the link's prefix length)
	Anchor4, Anchor6 netip.Addr   // the Anchor's tunnel addresses; also the client's DNS servers
	HomeLAN          []netip.Prefix
}

// Valid reports whether a is well formed: both families present, each Anchor address on the
// client's link, and every home subnet private.
func (a ExitAssignment) Valid() bool {
	if !a.Client4.IsValid() || !a.Client4.Addr().Is4() || !a.Client6.IsValid() || !a.Client6.Addr().Is6() || a.Client6.Addr().Is4In6() ||
		!a.Anchor4.Is4() || !a.Anchor6.Is6() || a.Anchor6.Is4In6() || !a.Client4.Contains(a.Anchor4) || !a.Client6.Contains(a.Anchor6) ||
		a.Client4.Addr() == a.Anchor4 || a.Client6.Addr() == a.Anchor6 {
		return false
	}
	for _, p := range a.HomeLAN {
		if !p.IsValid() || p != p.Masked() || !p.Addr().IsPrivate() || p.Overlaps(a.Client4) || p.Overlaps(a.Client6) {
			return false
		}
	}
	return true
}

// exitHello is one line of JSON each side sends after the stream upgrade.
type exitHello struct {
	V       int      `json:"v"`
	Key     string   `json:"key,omitempty"`
	Error   string   `json:"error,omitempty"`
	HomeLAN *bool    `json:"home_lan,omitempty"` // client: request
	Client4 string   `json:"client4,omitempty"`
	Client6 string   `json:"client6,omitempty"`
	Anchor4 string   `json:"anchor4,omitempty"`
	Anchor6 string   `json:"anchor6,omitempty"`
	Routes  []string `json:"routes,omitempty"` // granted home subnets
}

// ExitKeys is one side's fresh key and the peer's public key after the hello exchange.
type ExitKeys struct {
	private *ecdh.PrivateKey
	peer    []byte
}

func writeHello(c net.Conn, h exitHello) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	_, err = c.Write(append(b, '\n'))
	return err
}

// readHello reads exactly one line without reading past it: the framed datagrams follow.
func readHello(c net.Conn) (exitHello, error) {
	var line []byte
	var b [1]byte
	for len(line) < exitHelloMax {
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return exitHello{}, err
		}
		if b[0] == '\n' {
			var h exitHello
			if err := json.Unmarshal(line, &h); err != nil {
				return exitHello{}, errors.New("exit: malformed hello")
			}
			if h.V != ExitProtocol {
				return exitHello{}, fmt.Errorf("exit: protocol %d not supported", h.V)
			}
			return h, nil
		}
		line = append(line, b[0])
	}
	return exitHello{}, errors.New("exit: hello too long")
}

func newExitKey() (*ecdh.PrivateKey, string, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	return k, hex.EncodeToString(k.PublicKey().Bytes()), nil
}

func parsePeerKey(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, errors.New("exit: bad peer key")
	}
	if _, err := ecdh.X25519().NewPublicKey(b); err != nil {
		return nil, errors.New("exit: bad peer key")
	}
	return b, nil
}

// ExitClientHello sends the client's request on a freshly upgraded stream and reads the Anchor's
// assignment. The deadline bounds the whole exchange; it is cleared on success.
func ExitClientHello(c net.Conn, req ExitRequest) (ExitKeys, ExitAssignment, error) {
	_ = c.SetDeadline(time.Now().Add(12 * time.Second))
	k, pub, err := newExitKey()
	if err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	home := req.HomeLAN
	if err := writeHello(c, exitHello{V: ExitProtocol, Key: pub, HomeLAN: &home}); err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	h, err := readHello(c)
	if err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	if h.Error != "" {
		return ExitKeys{}, ExitAssignment{}, fmt.Errorf("the Anchor refused: %s", clip(h.Error))
	}
	peer, err := parsePeerKey(h.Key)
	if err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	var a ExitAssignment
	a.Client4, err = netip.ParsePrefix(h.Client4)
	if err == nil {
		a.Client6, err = netip.ParsePrefix(h.Client6)
	}
	if err == nil {
		a.Anchor4, err = netip.ParseAddr(h.Anchor4)
	}
	if err == nil {
		a.Anchor6, err = netip.ParseAddr(h.Anchor6)
	}
	for _, r := range h.Routes {
		if err != nil {
			break
		}
		var p netip.Prefix
		if p, err = netip.ParsePrefix(r); err == nil {
			a.HomeLAN = append(a.HomeLAN, p)
		}
	}
	if err != nil || !a.Valid() || (len(a.HomeLAN) > 0 && !req.HomeLAN) {
		return ExitKeys{}, ExitAssignment{}, errors.New("exit: invalid assignment from the Anchor")
	}
	_ = c.SetDeadline(time.Time{})
	return ExitKeys{private: k, peer: peer}, a, nil
}

// ExitAnchorHello reads a client's request and answers with the assignment that assign returns
// for it (or with its error, which the client shows). The deadline bounds the exchange.
func ExitAnchorHello(c net.Conn, assign func(ExitRequest) (ExitAssignment, error)) (ExitKeys, ExitAssignment, error) {
	_ = c.SetDeadline(time.Now().Add(12 * time.Second))
	h, err := readHello(c)
	if err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	peer, err := parsePeerKey(h.Key)
	if err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	req := ExitRequest{HomeLAN: h.HomeLAN != nil && *h.HomeLAN}
	a, err := assign(req)
	if err == nil && !a.Valid() {
		err = errors.New("internal assignment error")
	}
	if err != nil {
		_ = writeHello(c, exitHello{V: ExitProtocol, Error: clip(err.Error())})
		return ExitKeys{}, ExitAssignment{}, err
	}
	k, pub, err := newExitKey()
	if err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	reply := exitHello{V: ExitProtocol, Key: pub, Client4: a.Client4.String(), Client6: a.Client6.String(),
		Anchor4: a.Anchor4.String(), Anchor6: a.Anchor6.String()}
	for _, p := range a.HomeLAN {
		reply.Routes = append(reply.Routes, p.String())
	}
	if err := writeHello(c, reply); err != nil {
		return ExitKeys{}, ExitAssignment{}, err
	}
	_ = c.SetDeadline(time.Time{})
	return ExitKeys{private: k, peer: peer}, a, nil
}

func clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// exitPackets carries framed WireGuard datagrams on the stream for packetBind. The UDP
// address it reports is a fixed placeholder: there is exactly one peer and no socket.
type exitPackets struct {
	net.Conn
	mu   sync.Mutex
	done chan struct{}
	once sync.Once
}

var exitPlaceholder = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}

func (p *exitPackets) LocalAddr() net.Addr { return exitPlaceholder }

func (p *exitPackets) Close() error {
	p.once.Do(func() { close(p.done); p.Conn.Close() })
	return nil
}

func (p *exitPackets) ReadFrom(buf []byte) (int, net.Addr, error) {
	var size [2]byte
	if _, err := io.ReadFull(p.Conn, size[:]); err != nil {
		p.Close()
		return 0, nil, net.ErrClosed
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n == 0 || n > len(buf) || n > exitFrameMax {
		p.Close()
		return 0, nil, net.ErrClosed
	}
	if _, err := io.ReadFull(p.Conn, buf[:n]); err != nil {
		p.Close()
		return 0, nil, net.ErrClosed
	}
	return n, exitPlaceholder, nil
}

func (p *exitPackets) WriteTo(b []byte, _ net.Addr) (int, error) {
	if len(b) == 0 || len(b) > exitFrameMax {
		return 0, errors.New("exit: datagram size")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.done:
		return 0, net.ErrClosed
	default:
	}
	frame := binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(b)), uint16(len(b)))
	if _, err := p.Conn.Write(append(frame, b...)); err != nil {
		p.Close()
		return 0, err
	}
	return len(b), nil
}

// ExitLink is a running tunnel. Closing it closes the WireGuard device, which closes the
// tun.Device it was given (on Linux that removes the interface), and the stream.
type ExitLink struct {
	dev  *device.Device
	pc   *exitPackets
	once sync.Once
}

// StartExitLink starts WireGuard over the stream c with the keys from the hello exchange. tdev
// is the OS's capture device (client) or transit device (Anchor). allowed are the sources the
// peer may use: the client allows everything (public sources come back from the internet);
// the Anchor allows only the client's assigned addresses. keepalive makes the client keep the
// handshake fresh, so Health reflects a live peer.
func StartExitLink(c net.Conn, tdev tun.Device, k ExitKeys, allowed []netip.Prefix, keepalive bool) (*ExitLink, error) {
	if k.private == nil || len(k.peer) != 32 || len(allowed) == 0 {
		return nil, errors.New("exit: link not negotiated")
	}
	pc := &exitPackets{Conn: c, done: make(chan struct{})}
	bind := &packetBind{open: func() (net.PacketConn, error) {
		select {
		case <-pc.done:
			return nil, net.ErrClosed
		default:
			return pc, nil
		}
	}}
	dev := device.NewDevice(tdev, bind, device.NewLogger(device.LogLevelSilent, ""))
	var cfg strings.Builder
	cfg.WriteString("private_key=" + hex.EncodeToString(k.private.Bytes()) + "\n")
	cfg.WriteString("public_key=" + hex.EncodeToString(k.peer) + "\n")
	cfg.WriteString("endpoint=" + exitPlaceholder.String() + "\n")
	if keepalive {
		cfg.WriteString("persistent_keepalive_interval=15\n")
	}
	for _, p := range allowed {
		cfg.WriteString("allowed_ip=" + p.String() + "\n")
	}
	if err := dev.IpcSet(cfg.String()); err != nil {
		dev.Close()
		pc.Close()
		return nil, errors.New("exit: could not configure the tunnel")
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		pc.Close()
		return nil, errors.New("exit: could not start the tunnel")
	}
	l := &ExitLink{dev: dev, pc: pc}
	go func() {
		<-pc.done
		l.Close()
	}()
	return l, nil
}

// Done is closed when the stream ends (the session died, the peer closed it, or Close).
func (l *ExitLink) Done() <-chan struct{} { return l.pc.done }

// Stopped closes when WireGuard has stopped all workers, including the
// reader of the shared TUN queue. Done alone only reports stream closure.
func (l *ExitLink) Stopped() <-chan struct{} { return l.dev.Wait() }

// Close stops the tunnel. It is idempotent.
func (l *ExitLink) Close() {
	l.once.Do(func() {
		l.pc.Close()
		l.dev.Close()
	})
}

// Handshake reports the age of the last WireGuard handshake: "recent" (under 3 minutes),
// "stale", "pending" (none yet) or "unknown". It never exposes the IPC dump (it holds keys).
func (l *ExitLink) Handshake(now time.Time) string {
	state, err := l.dev.IpcGet()
	if err != nil {
		return "unknown"
	}
	return ExitHandshakeAge(state, now)
}

// ExitHandshakeAge parses last_handshake_time_sec from a WireGuard IPC dump.
func ExitHandshakeAge(state string, now time.Time) string {
	sc := bufio.NewScanner(strings.NewReader(state))
	for sc.Scan() {
		v, ok := strings.CutPrefix(sc.Text(), "last_handshake_time_sec=")
		if !ok {
			continue
		}
		sec, err := strconv.ParseInt(v, 10, 64)
		switch {
		case err != nil || sec < 0 || sec > now.Unix():
			return "unknown"
		case sec == 0:
			return "pending"
		case now.Sub(time.Unix(sec, 0)) > 3*time.Minute:
			return "stale"
		}
		return "recent"
	}
	return "unknown"
}

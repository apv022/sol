package daemon

// The Anchor's in-tunnel DNS forwarder. While a client's exit is active, the client sends every
// DNS query (UDP and TCP port 53, whatever server its resolv.conf names) to the Anchor's tunnel
// address, and this forwarder relays it to the Anchor's own resolvers. That keeps DNS on the
// same path as the traffic it resolves, works after the client changes networks (its new
// resolv.conf may name a LAN resolver the Anchor must never reach), and needs no change to the
// client's resolver configuration (so Off has nothing to restore). It is the in-tunnel resolver
// pattern of Mullvad and Tailscale exit nodes, re-implemented here.
//
// It checks the question before relaying public messages unchanged. It does not cache or
// log names. Private Sol names must never reach the Anchor’s upstream resolvers. Sockets are bound to the Anchor's tunnel addresses only.

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
)

const (
	// NAT mappings survive a fast Anchor restart. A returning client may
	// immediately reuse the same source port, so its redirect must still
	// reach the same socket address. Bind only the assigned tunnel IP.
	exitDNSPort    = 21327
	exitDNSMin     = 12 // a DNS header
	exitDNSMax     = 65535
	exitDNSUDPMax  = 4096
	exitDNSTimeout = 4 * time.Second
	exitDNSWorkers = 128
)

// exitDNS is one client's forwarder: UDP and TCP on each tunnel address.
type exitDNS struct {
	ctx     context.Context
	cancel  context.CancelFunc
	udp     []*net.UDPConn
	tcp     []net.Listener
	ports   map[netip.Addr][2]int // address -> {udp port, tcp port}
	sem     chan struct{}
	wg      sync.WaitGroup
	once    sync.Once
	resolvs func() []string
}

// startExitDNS listens on a stable, unprivileged UDP and TCP port on each address. The transit policy
// redirects port 53 on the tunnel to these ports, so the daemon needs no privileged port.
func startExitDNS(addrs []netip.Addr, resolvers func() []string) (*exitDNS, error) {
	f := &exitDNS{ports: map[netip.Addr][2]int{}, sem: make(chan struct{}, exitDNSWorkers), resolvs: resolvers}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	for _, a := range addrs {
		u, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, exitDNSPort)))
		if err != nil {
			f.Close()
			return nil, err
		}
		f.udp = append(f.udp, u)
		t, err := net.Listen("tcp", netip.AddrPortFrom(a, exitDNSPort).String())
		if err != nil {
			f.Close()
			return nil, err
		}
		f.tcp = append(f.tcp, t)
		f.ports[a] = [2]int{u.LocalAddr().(*net.UDPAddr).Port, t.Addr().(*net.TCPAddr).Port}
		f.wg.Add(2)
		go f.serveUDP(u)
		go f.serveTCP(t)
	}
	return f, nil
}

// Close stops the forwarder and waits for its listeners.
func (f *exitDNS) Close() {
	f.once.Do(func() {
		// Stopping listeners alone leaves persistent stub connections and
		// outstanding resolver exchanges holding the slot until their deadlines.
		f.cancel()
		for _, u := range f.udp {
			u.Close()
		}
		for _, t := range f.tcp {
			t.Close()
		}
	})
	f.wg.Wait()
}

func (f *exitDNS) serveUDP(u *net.UDPConn) {
	defer f.wg.Done()
	buf := make([]byte, exitDNSUDPMax)
	for {
		n, from, err := u.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		if n < exitDNSMin {
			continue
		}
		q := append([]byte(nil), buf[:n]...)
		select {
		case f.sem <- struct{}{}:
		default:
			continue // overloaded: drop, the client retries
		}
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			defer func() { <-f.sem }()
			if r, err := f.exchange(q, false); err == nil && len(r) <= exitDNSUDPMax {
				_, _ = u.WriteToUDPAddrPort(r, from)
			}
		}()
	}
}

func (f *exitDNS) serveTCP(l net.Listener) {
	defer f.wg.Done()
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		select {
		case f.sem <- struct{}{}:
		default:
			c.Close()
			continue
		}
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			defer func() { <-f.sem }()
			defer c.Close()
			stop := context.AfterFunc(f.ctx, func() { c.Close() })
			defer stop()
			f.pipelineTCP(c)
		}()
	}
}

// RFC 7766 allows replies in any order on a persistent connection. In
// particular, a slow PTR lookup must not hold up address queries from the
// same system stub. Limit both per-stream work and total work per peer.
func (f *exitDNS) pipelineTCP(c net.Conn) {
	slots := make(chan struct{}, 8)
	var writes sync.Mutex
	var pending sync.WaitGroup
	defer pending.Wait() // a half-close still permits replies
	for {
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		q, err := readDNSTCP(c)
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		case <-f.ctx.Done():
			return
		}
		select {
		case f.sem <- struct{}{}:
		default:
			// No more capacity. Do not wait for a slot held by an idle stream.
			return
		}
		pending.Add(1)
		go func() {
			defer pending.Done()
			defer func() { <-f.sem; <-slots }()
			r, err := f.exchange(q, true)
			if err != nil {
				c.Close()
				return
			}
			writes.Lock()
			defer writes.Unlock()
			_ = c.SetWriteDeadline(time.Now().Add(exitDNSTimeout))
			if writeDNSTCP(c, r) != nil {
				c.Close()
			}
		}()
	}
}

func readDNSTCP(r io.Reader) ([]byte, error) {
	var n uint16
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if n < exitDNSMin {
		return nil, errors.New("short DNS message")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func writeDNSTCP(w io.Writer, b []byte) error {
	if len(b) > exitDNSMax {
		return errors.New("long DNS message")
	}
	_, err := w.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
	return err
}

// exchange sends q to the Anchor's resolvers ("ip:port") in turn and returns the first answer whose ID
// matches. A truncated UDP answer is passed on as is: the client retries over TCP.
func (f *exitDNS) exchange(q []byte, overTCP bool) ([]byte, error) {
	// If split DNS is unavailable on a client, its stub may send a private
	// question to the ordinary resolver. A negative answer here prevents
	// the Anchor from handing a Sol name to its LAN or public DNS service.
	var p dns.Parser
	h, err := p.Start(q)
	if err != nil || h.Response || h.OpCode != 0 || binary.BigEndian.Uint16(q[4:6]) != 1 {
		return nil, errors.New("invalid DNS query")
	}
	question, err := p.Question()
	if err != nil {
		return nil, err
	}
	name := strings.TrimSuffix(strings.ToLower(question.Name.String()), ".")
	if name == "sol" || strings.HasSuffix(name, ".sol") {
		negative := dns.Message{
			Header: dns.Header{ID: h.ID, Response: true, RecursionDesired: h.RecursionDesired,
				RecursionAvailable: true, RCode: dns.RCodeNameError},
			Questions: []dns.Question{question},
		}
		return negative.Pack()
	}
	for _, server := range f.resolvs() {
		r, err := dnsExchange(f.ctx, server, q, overTCP)
		if err == nil && len(r) >= exitDNSMin && r[0] == q[0] && r[1] == q[1] {
			return r, nil
		}
	}
	if overTCP {
		// Fail this query without tearing down unrelated in-flight lookups.
		failure := dns.Message{Header: dns.Header{ID: h.ID, Response: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true, RCode: dns.RCodeServerFailure}, Questions: []dns.Question{question}}
		return failure.Pack()
	}
	return nil, errors.New("no resolver answered")
}

func dnsExchange(ctx context.Context, server string, q []byte, overTCP bool) ([]byte, error) {
	network := "udp"
	if overTCP {
		network = "tcp"
	}
	d := net.Dialer{Timeout: exitDNSTimeout}
	c, err := d.DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	_ = c.SetDeadline(time.Now().Add(exitDNSTimeout))
	if overTCP {
		if err := writeDNSTCP(c, q); err != nil {
			return nil, err
		}
		return readDNSTCP(bufio.NewReader(c))
	}
	if _, err := c.Write(q); err != nil {
		return nil, err
	}
	buf := make([]byte, exitDNSUDPMax)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// systemResolvers reads the nameservers of the Anchor's resolv.conf at the time of the query,
// so a change of the Anchor's own network is picked up. Addresses inside the exit pool are
// skipped: the forwarder never sends a query back into a tunnel.
func systemResolvers(path string) func() []string {
	return func() []string {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var out []string
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || f[0] != "nameserver" {
				continue
			}
			a, err := netip.ParseAddr(f[1])
			if err != nil || exitPool4.Contains(a.Unmap()) || exitPool6.Contains(a) {
				continue
			}
			out = append(out, net.JoinHostPort(a.String(), "53"))
		}
		return out
	}
}

var (
	exitPool4 = netip.MustParsePrefix("10.90.0.0/24")
	exitPool6 = netip.MustParsePrefix("fd90::/48")
)

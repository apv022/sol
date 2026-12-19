package solnet

// The resolver address on the host side (system mode). Besides the UDP resolver (dns.go), a
// private user-space stack holds the resolver address so that:
//   - TCP to it never black-holes: a port without a listener answers with a reset, so a browser
//     that tries https:// (typed, HTTPS-First or HTTPS-Only) on a name that resolves here fails
//     over at once instead of waiting for a connect timeout;
//   - DNS over TCP on port 53 gets the same answers as UDP (resolvers retry over TCP);
//   - the daemon's host-local HTTP front (Config.Home) listens on port 80.
//
// Invariants: only fromHost injects packets into this stack, so no peer, LAN socket or OS port
// forward ever reaches it; it exists only while a host interface is attached, and closing that
// interface closes it with every connection on it.

import (
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/tun/netstack"
)

// homeConns bounds concurrent connections to the host-local front (a browser opens about six
// per origin, and a page may span several origins).
const homeConns = 64

// attachHome starts the host-only stack at the resolver address.
func (s *Stack) attachHome(h *host) error {
	dev, local, err := netstack.CreateNetTUN([]netip.Addr{s.cfg.DNS}, nil, MTU)
	if err != nil {
		return err
	}
	dnsLn, err := local.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.DNS, 53))
	if err != nil {
		dev.Close()
		return err
	}
	var httpLn net.Listener
	if s.cfg.Home != nil {
		if httpLn, err = local.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.DNS, 80)); err != nil {
			dnsLn.Close()
			dev.Close()
			return err
		}
	}
	h.home = dev
	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		buf, sizes := [][]byte{make([]byte, maxFrame)}, []int{0}
		for {
			n, err := dev.Read(buf, sizes, 0)
			if err != nil {
				return
			}
			if n > 0 {
				h.write(buf[0][:sizes[0]])
			}
		}
	}()
	go func() {
		defer s.wg.Done()
		s.serveTCPDNS(dnsLn)
	}()
	if httpLn != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer httpLn.Close()
			s.cfg.Home(&boundedListener{Listener: httpLn, slots: make(chan struct{}, homeConns)})
		}()
	}
	return nil
}

// serveTCPDNS answers DNS over TCP (RFC 7766 framing, several queries per connection) with the
// same answers as UDP.
func (s *Stack) serveTCPDNS(ln net.Listener) {
	defer ln.Close()
	slots := make(chan struct{}, 16)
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
			for {
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				var n [2]byte
				if _, err := io.ReadFull(c, n[:]); err != nil {
					return
				}
				q := make([]byte, binary.BigEndian.Uint16(n[:]))
				if _, err := io.ReadFull(c, q); err != nil {
					return
				}
				a := s.answer(q)
				if a == nil || len(a) > 0xffff {
					return
				}
				out := binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(a)), uint16(len(a)))
				if _, err := c.Write(append(out, a...)); err != nil {
					return
				}
			}
		})
	}
}

// boundedListener limits how many accepted connections are open at once; past the limit a new
// connection waits in the backlog rather than being dropped.
type boundedListener struct {
	net.Listener
	slots chan struct{}
}

// Accept waits for a free slot, then for a connection.
func (l *boundedListener) Accept() (net.Conn, error) {
	l.slots <- struct{}{}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &slotConn{Conn: c, free: func() { <-l.slots }}, nil
}

// slotConn frees its listener slot once, when first closed.
type slotConn struct {
	net.Conn
	free func()
	once sync.Once
}

// Close closes the connection and frees its slot.
func (c *slotConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.free)
	return err
}

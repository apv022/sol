package solnet

import (
	"net"
	"net/netip"
	"time"

	"github.com/apv022/sol/internal/solnet/netstack"
)

// attachHome keeps the redirect and DNS over TCP on the host side of the TUN.
// Only fromHost injects packets here. No peer, LAN socket or OS port forwards
// to this stack. Port 80 is the Home redirect (when configured), port 53 the
// resolver over TCP; any other port gets the stack's reset.
func (s *Stack) attachHome(h *host) error {
	dev, local, err := netstack.CreateNetTUN([]netip.Addr{s.cfg.DNS}, MTU)
	if err != nil {
		return err
	}
	dns, err := local.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.DNS, 53))
	if err != nil {
		dev.Close()
		return err
	}
	var ln net.Listener
	if s.cfg.Home != nil {
		if ln, err = local.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.DNS, 80)); err != nil {
			dns.Close()
			dev.Close()
			return err
		}
	}
	h.home = dev
	s.wg.Add(1)
	go s.serveDNSTCP(dns)
	s.wg.Add(1)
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
	if ln == nil {
		return nil
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer ln.Close()
		slots := make(chan struct{}, 16)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				s.wg.Go(func() {
					defer func() { <-slots }()
					defer c.Close()
					_ = c.SetDeadline(time.Now().Add(5 * time.Second))
					s.cfg.Home(c)
				})
			default:
				c.Close()
			}
		}
	}()
	return nil
}

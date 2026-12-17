package solnet

import (
	"net/netip"
	"time"

	"golang.zx2c4.com/wireguard/tun/netstack"
)

// attachHome keeps the redirect on the host side of the TUN. Only fromHost
// injects packets here. No peer, LAN socket or OS port forwards to this stack.
func (s *Stack) attachHome(h *host) error {
	dev, local, err := netstack.CreateNetTUN([]netip.Addr{s.cfg.DNS}, nil, MTU)
	if err != nil {
		return err
	}
	ln, err := local.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.DNS, 80))
	if err != nil {
		dev.Close()
		return err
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

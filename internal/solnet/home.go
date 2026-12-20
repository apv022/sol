package solnet

import (
	"net"
	"net/netip"

	"github.com/apv022/sol/internal/solnet/netstack"
)

// attachHome keeps web traffic and DNS over TCP on the host side of the TUN.
// Only fromHost injects packets here. No peer, LAN socket or OS port forwards
// to this stack. Ports 80 and 443 are optional, port 53 the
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
	var listeners []net.Listener
	for _, web := range []struct {
		port  uint16
		serve func(net.Listener)
	}{{80, s.cfg.Home}, {443, s.cfg.HomeTLS}} {
		if web.serve == nil {
			continue
		}
		ln, err := local.ListenTCPAddrPort(netip.AddrPortFrom(s.cfg.DNS, web.port))
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			dns.Close()
			dev.Close()
			return err
		}
		listeners = append(listeners, ln)
	}
	for _, ln := range listeners {
		serve := s.cfg.Home
		if ln.Addr().(*net.TCPAddr).Port == 443 {
			serve = s.cfg.HomeTLS
		}
		s.wg.Go(func() { defer ln.Close(); serve(ln) })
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
	return nil
}

//go:build linux && sol_android_exit

package daemon

import (
	"bytes"
	"net/netip"
	"testing"
	"time"

	"github.com/apv022/sol/internal/solnet"
	"github.com/apv022/sol/internal/solnet/netstack"
	"golang.zx2c4.com/wireguard/tun"
)

// Exercise the real Android client OS lifecycle with userspace TUNs on
// either side. Only the VpnService and peer transport are simulated.
func TestAndroidExitLifecycle(t *testing.T) {
	t.Setenv("SOL_ANDROID_SHELL", "1")
	t.Setenv("SOL_ANDROID_VPN", "2")
	t.Setenv("SOL_PLATFORM_DNS", "missing")
	d := testDaemon(t)
	on := true
	if _, err := d.setSolnet(&on, nil, &on, false); err != nil {
		t.Fatal(err)
	}
	sn, _ := d.solnetNow()
	attach := func(mode string) *netstack.Net {
		t.Helper()
		addresses := []netip.Addr{sn.addr}
		if mode == vpnExit {
			addresses = append(addresses, solnet.ExitLocal4)
		}
		dev, n, e := netstack.CreateNetTUN(addresses, solnet.MTU)
		if e != nil {
			t.Fatal(e)
		}
		if e = d.attachVPN(dev, nil, mode); e != nil {
			t.Fatal(e)
		}
		return n
	}
	private := attach(vpnPrivate)
	ask := func(host *netstack.Net, q []byte, rcode byte) {
		t.Helper()
		c, e := host.DialUDPAddrPort(netip.AddrPort{}, netip.AddrPortFrom(solnetDNS(sn.prefix), 53))
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, e = c.Write(q); e != nil {
			t.Fatal(e)
		}
		a := make([]byte, 1024)
		n, e := c.Read(a)
		if e != nil || n < 12 || a[3]&15 != rcode || !bytes.Equal(q[:2], a[:2]) {
			t.Fatalf("DNS want %d, got %x %v", rcode, a[:n], e)
		}
	}
	home := append(dnsQuery(33)[:12:12], 4, 'h', 'o', 'm', 'e', 3, 's', 'o', 'l', 0, 0, 28, 0, 1)
	ask(private, home, 0)
	x := androidExitClient(d)
	if e := d.vpnSetExit(true); e != nil {
		t.Fatal(e)
	}
	host := attach(vpnExit)
	if e := x.Guard(netip.PrefixFrom(sn.addr, 48).Masked()); e != nil {
		t.Fatal(e)
	}
	ask(host, dnsQuery(1), 2)
	a := exitSlotAssignment(0)
	port, e := x.Open(a)
	if e != nil {
		t.Fatal(e)
	}
	defer x.Close()
	if e = x.Switch(a); e != nil {
		t.Fatal(e)
	}
	if why := x.Health(); why != "" {
		t.Fatal(why)
	}
	v4, v6 := netip.MustParseAddr("198.51.100.10"), netip.MustParseAddr("2001:db8:100::10")
	dev, remote, e := netstack.CreateNetTUN([]netip.Addr{v4, v6, a.Anchor4}, solnet.MTU)
	if e != nil {
		t.Fatal(e)
	}
	defer dev.Close()
	pump := func(src, dst tun.Device) {
		buf, sizes := [][]byte{make([]byte, 2048)}, []int{0}
		for {
			n, e := src.Read(buf, sizes, 0)
			if e != nil {
				return
			}
			if n > 0 {
				if _, e = dst.Write([][]byte{bytes.Clone(buf[0][:sizes[0]])}, 0); e != nil {
					return
				}
			}
		}
	}
	go pump(port, dev)
	go pump(dev, port)
	for _, addr := range []netip.Addr{v4, v6, a.Anchor4} {
		p := uint16(7080)
		if addr == a.Anchor4 {
			p = 53
		}
		ap := netip.AddrPortFrom(addr, p)
		server, e := remote.ListenUDPAddrPort(ap)
		if e != nil {
			t.Fatal(e)
		}
		defer server.Close()
		go func() {
			b := make([]byte, 2048)
			n, source, e := server.ReadFrom(b)
			if e != nil {
				return
			}
			if p == 53 {
				b[2] |= 0x80
			}
			server.WriteTo(b[:n], source)
		}()
		if p == 53 {
			ask(host, dnsQuery(2), 0)
			continue
		}
		c, e := host.DialUDPAddrPort(netip.AddrPort{}, ap)
		if e != nil {
			t.Fatal(e)
		}
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if _, e = c.Write([]byte("voice")); e != nil {
			t.Fatal(e)
		}
		b := make([]byte, 64)
		n, e := c.Read(b)
		c.Close()
		if e != nil || string(b[:n]) != "voice" {
			t.Fatalf("%s: %v", addr, e)
		}
	}
	ask(host, home, 0)
	if e = x.Close(); e != nil {
		t.Fatal(e)
	}
	if ok, e := x.Guarded(); !ok || e != nil {
		t.Fatal("guard lost", e)
	}
	ask(host, dnsQuery(3), 2)
	ask(host, home, 0)
	if e = d.vpnSetExit(false); e != nil {
		t.Fatal(e)
	}
	private = attach(vpnPrivate)
	if e = x.Unguard(); e != nil {
		t.Fatal(e)
	}
	ask(private, home, 0)
	if ok, e := x.Guarded(); ok || e != nil {
		t.Fatal("guard after Off", e)
	}
}

package daemon

// Solnet system mode (design/SOLNET.md "How traffic flows"): an opt-in real interface, so
// every program on this device (ssh, git, a browser) reaches my devices' shared services by
// their .sol names without a proxy. It runs beside user mode, which stays up: the proxy, `sol
// nc` and every inbound connection still go through the user-space stack and its service gate
// (solnet.Stack.AttachHost), so system mode exposes nothing new.
//
// Invariants:
//   - Opt-in twice: Solnet on, and system routing on (config solnet_system). Off, or Solnet
//     off, removes the interface (closing it takes its address and its one route) and reverts
//     the resolver change.
//   - Only my personal /48 is routed to the interface; the default route and every other
//     route stay as they were. A /48 (or anything inside it) already routed elsewhere is a
//     conflict, and system mode stays off with that reason.
//   - The resolver answers `*.sol` only (Linux: split DNS for ~sol; Android: a VPN gets every
//     query, so other names are forwarded to the phone's own resolvers).
//   - Without the OS permission (CAP_NET_ADMIN on Linux, the VPN consent on Android) Solnet
//     keeps working in user mode and the status says what is missing.

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// SolnetRouter installs and removes the host interface of Solnet system mode. The daemon uses
// the OS's (newSolnetRouter); tests inject one (SetSolnetRouter).
type SolnetRouter interface {
	// Up creates the interface: addr, with only prefix routed to it, and the .sol resolver at
	// dns where the OS supports split DNS. It returns the device (the stack owns and closes
	// it), the interface's name and the resolver's state for status.
	Up(addr netip.Addr, prefix netip.Prefix, dns netip.Addr) (dev tun.Device, name, resolver string, err error)
	// Down reverts what Up changed outside the interface (the resolver); closing the device
	// removes the interface with its address and route.
	Down(name string)
}

// errSolnetPending means the OS hands the interface over later (Android: the VPN service sends
// it once the user consented); system mode is not an error meanwhile.
var errSolnetPending = errors.New("waiting for the system VPN: switch System routing on in the Sol app, which asks Android once")

// SetSolnetRouter replaces the OS router (tests).
func (d *Daemon) SetSolnetRouter(r SolnetRouter) {
	d.snMu.Lock()
	d.snRouter = r
	d.snMu.Unlock()
}

func (d *Daemon) solnetRouter() SolnetRouter {
	if d.snRouter == nil {
		d.snRouter = newSolnetRouter(d)
	}
	return d.snRouter
}

// solnetDNS is the resolver's address: subnet zero, interface ID ::53 of my /48. Device
// addresses are 64 hash bits, so none is ever this one.
func solnetDNS(prefix [16]byte) netip.Addr {
	a := prefix
	a[15] = 0x53
	return netip.AddrFrom16(a)
}

// sysState is system mode's state for status.
var errRoutingPermission = errors.New("Linux needs permission to create a network interface (CAP_NET_ADMIN). After an update this may need reauthorization. Open shared websites directly from Devices without system routing. DNS is separate")

type sysState struct {
	permission bool
	name       string // the interface (empty: none)
	resolver   string
	err        string
}

// syncSystem brings the host interface in line with want. Called with d.snMu held.
func (sn *solnetNet) syncSystem(want bool) {
	r := sn.d.solnetRouter()
	attached := sn.stack.HostAttached()
	sn.mu.Lock()
	st := sn.sys
	sn.mu.Unlock()
	if !want {
		if st.name != "" {
			r.Down(st.name)
		}
		sn.stack.DetachHost()
		sn.setSys(sysState{})
		return
	}
	if attached {
		return
	}
	if st.name != "" { // the OS closed it (a revoked VPN): revert, then try again
		r.Down(st.name)
	}
	prefix := netip.PrefixFrom(netip.AddrFrom16(sn.prefix), 48)
	dev, name, resolver, err := r.Up(sn.addr, prefix, solnetDNS(sn.prefix))
	if err != nil {
		sn.setSys(sysState{err: err.Error(), permission: errors.Is(err, errRoutingPermission)})
		if !errors.Is(err, errSolnetPending) {
			sn.d.log.Warn("solnet: system routing is off", "err", err)
		}
		return
	}
	if err := sn.stack.AttachHost(dev); err != nil {
		r.Down(name)
		sn.setSys(sysState{err: err.Error(), permission: errors.Is(err, errRoutingPermission)})
		return
	}
	sn.setSys(sysState{name: name, resolver: resolver})
	sn.d.log.Info("solnet: system routing up", "interface", name, "resolver", resolver)
}

func (sn *solnetNet) setSys(s sysState) {
	sn.mu.Lock()
	sn.sys = s
	sn.mu.Unlock()
}

// attachVPN takes the interface Android's VPN service handed over (system mode there), with
// the phone's own resolvers for names that are not .sol.
func (d *Daemon) attachVPN(dev tun.Device, upstream []netip.AddrPort) error {
	d.snMu.Lock()
	sn := d.sn
	if sn == nil {
		d.snMu.Unlock()
		dev.Close()
		return errors.New("Solnet is off on this device")
	}
	d.trMu.Lock()
	cfg := d.cfg
	cfg.SolnetSystem = true
	var err error
	if !d.cfg.SolnetSystem {
		if err = writeConfig(d.dir, cfg); err == nil {
			d.cfg.SolnetSystem = true
		}
	}
	d.trMu.Unlock()
	if err != nil {
		d.snMu.Unlock()
		dev.Close()
		return err
	}
	sn.upstream.Store(&upstream)
	sn.stack.DetachHost()
	if err = sn.stack.AttachHost(dev); err == nil {
		sn.setSys(sysState{name: "vpn", resolver: "vpn"})
		d.log.Info("solnet: system routing up (VPN)")
	}
	d.snMu.Unlock()
	d.emitStatus()
	return err
}

// lookup is the resolver's solnet.Config.Lookup: a listed device's .sol name.
func (sn *solnetNet) lookup(name string) (netip.Addr, bool) {
	m := sn.names.Load()
	if m == nil {
		return netip.Addr{}, false
	}
	a, ok := (*m)[name]
	if !ok && siblingBrowserEnabled() {
		if _, _, found := sn.serviceAlias(name); found {
			return solnetDNS(sn.prefix), true
		}
	}
	return a, ok
}

// forwardDNS is the resolver's solnet.Config.Upstream when the OS gave resolvers (Android): the
// query goes to each in turn over the phone's own network (Sol's traffic stays outside its
// VPN). Without resolvers it is not set, and other names are refused.
func (sn *solnetNet) forwardDNS(ctx context.Context, q []byte) ([]byte, error) {
	ups := sn.upstream.Load()
	if ups == nil || len(*ups) == 0 {
		return nil, errors.New("no upstream resolver")
	}
	var last error
	for _, ap := range *ups {
		var dl net.Dialer
		c, err := dl.DialContext(ctx, "udp", ap.String())
		if err != nil {
			last = err
			continue
		}
		dl2, _ := ctx.Deadline()
		if dl2.IsZero() || time.Until(dl2) > 2*time.Second {
			dl2 = time.Now().Add(2 * time.Second)
		}
		_ = c.SetDeadline(dl2)
		if _, err = c.Write(q); err == nil {
			buf := make([]byte, 1500)
			var n int
			if n, err = c.Read(buf); err == nil {
				c.Close()
				return buf[:n], nil
			}
		}
		c.Close()
		last = err
	}
	return nil, last
}

// upstreamList is the Android resolvers (nil: none).
type upstreamList = atomic.Pointer[[]netip.AddrPort]

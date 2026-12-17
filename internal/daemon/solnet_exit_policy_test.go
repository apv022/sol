package daemon

import (
	"net/netip"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
)

// exitGrant is local to the serving device. An Anchor flag alone never grants
// transit. Re-evaluate against the current keyring on each session/list change.
type exitGrant struct {
	Enabled  bool
	ClientID string
}

func (g exitGrant) permits(k *identity.Keyring, p session.Peer) bool {
	if !g.Enabled || p.Relation != session.Self || !k.Person().Equal(p.Person) ||
		p.Device.Equal(k.DevicePublic()) || g.ClientID != identity.ID(p.Device) {
		return false
	}
	b, err := k.Bundle()
	if err != nil {
		return false
	}
	me, listed := b.Devices.Find(k.DevicePublic())
	_, paired := b.Devices.Find(p.Device)
	return listed && me.Anchor() && paired
}

// exitCapture describes established OS enforcement, never a UI preference.
// A missing mechanism blocks the whole public path, including DNS. The
// transport must protect only its own authenticated control sockets.
type exitCapture struct {
	IPv4, IPv6, DNS, KillSwitch, ProtectedControl bool
	WireGuardReady, Authorized                    bool
}

type exitPath uint8

const (
	exitBlock exitPath = iota
	exitSystem
	exitPrivate
	exitWireGuard
)

// exitPlan is deliberately independent of the split tunnel. Do not install
// default routes until the OS can maintain the block across process death.
type exitPlan struct {
	prefix netip.Prefix
	public exitPath
}

// selected is the saved explicit device ID. Loss of connectivity or membership
// must never clear it. Only switching back to Solnet only clears enabled.
func planExit(k *identity.Keyring, enabled bool, selected string, peer session.Peer, c exitCapture) exitPlan {
	plan := exitPlan{prefix: netip.PrefixFrom(netip.AddrFrom16(solnetPrefix(k.Person())), 48)}
	if !enabled {
		plan.public = exitSystem
		return plan
	}
	if !c.IPv4 || !c.IPv6 || !c.DNS || !c.KillSwitch || !c.ProtectedControl || !c.WireGuardReady || !c.Authorized {
		return plan
	}
	if selected == "" || peer.Relation != session.Self || !peer.Person.Equal(k.Person()) || peer.Device.Equal(k.DevicePublic()) || identity.ID(peer.Device) != selected {
		return plan
	}
	b, err := k.Bundle()
	if err != nil {
		return plan
	}
	dev, listed := b.Devices.Find(peer.Device)
	_, self := b.Devices.Find(k.DevicePublic())
	if self && listed && dev.Anchor() {
		plan.public = exitWireGuard
	}
	return plan
}

// exitPrivate still requires normal Solnet peer and destination checks.
func (p exitPlan) route(ip netip.Addr) exitPath {
	if !ip.IsValid() || ip.Zone() != "" {
		return exitBlock
	}
	if p.prefix.Contains(ip) {
		return exitPrivate
	}
	return p.public
}

// dns accepts a parsed DNS question name. Never send a private name upstream.
func (p exitPlan) dns(name string) exitPath {
	n := strings.ToLower(strings.TrimSuffix(name, "."))
	if n == "" || strings.HasSuffix(n, ".") || strings.Contains(n, "..") {
		return exitBlock
	}
	if n == "sol" || strings.HasSuffix(n, ".sol") {
		return exitPrivate
	}
	return p.public
}

package daemon

import (
	"net/netip"
	"testing"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
)

func TestExitPolicy(t *testing.T) {
	now := time.Now()
	client, err := identity.Create(t.TempDir(), "Alice", "Phone", now)
	if err != nil {
		t.Fatal(err)
	}
	add := func(flags uint64) *identity.Keyring {
		d, e := identity.NewDevice(t.TempDir(), now)
		if e != nil {
			t.Fatal(e)
		}
		dl, e := client.AddDevice(d.DeviceKey(), d.PairKey(), "device", flags, now.Add(time.Second))
		if e != nil {
			t.Fatal(e)
		}
		b, e := client.Bundle()
		if e != nil {
			t.Fatal(e)
		}
		if e = d.Adopt(b.Person, dl); e != nil {
			t.Fatal(e)
		}
		return d
	}
	ordinary := add(0)
	anchor := add(identity.FlagAnchor)
	peer := func(k *identity.Keyring) session.Peer {
		return session.Peer{Person: k.Person(), Device: k.DevicePublic(), Relation: session.Self}
	}
	id := identity.ID(anchor.DevicePublic())
	grant := exitGrant{Enabled: true, ClientID: identity.ID(client.DevicePublic())}
	contact := peer(client)
	contact.Relation = session.Contact
	if !grant.permits(anchor, peer(client)) || grant.permits(ordinary, peer(client)) || grant.permits(anchor, contact) || grant.permits(anchor, peer(ordinary)) || (exitGrant{}).permits(anchor, peer(client)) {
		t.Fatal("incorrect serving authorization")
	}
	ready := exitCapture{IPv4: true, IPv6: true, DNS: true, KillSwitch: true, ProtectedControl: true, Authorized: true, WireGuardReady: true}
	check := func(p exitPlan, want exitPath) {
		t.Helper()
		for _, ip := range []string{"192.0.2.9", "2001:db8::1", "::ffff:192.0.2.9"} {
			if p.route(netip.MustParseAddr(ip)) != want {
				t.Errorf("wrong path for %s", ip)
			}
		}
		if p.dns("example.org.") != want || p.dns("private.sol.example") != want || p.dns("HomeLab.SOL.") != exitPrivate || p.route(solnetAddr(solnetPrefix(client.Person()), anchor.DevicePublic())) != exitPrivate {
			t.Error("incorrect DNS or private routing")
		}
	}
	check(planExit(client, false, "", session.Peer{}, exitCapture{}), exitSystem)
	check(planExit(client, true, id, peer(anchor), ready), exitWireGuard)
	check(planExit(client, true, id, session.Peer{}, ready), exitBlock)
	check(planExit(client, true, identity.ID(ordinary.DevicePublic()), peer(ordinary), ready), exitBlock)
	check(planExit(client, true, id, peer(ordinary), ready), exitBlock)
	for i := range 7 {
		c := ready
		fields := []*bool{&c.IPv4, &c.IPv6, &c.DNS, &c.KillSwitch, &c.ProtectedControl, &c.WireGuardReady, &c.Authorized}
		*fields[i] = false
		check(planExit(client, true, id, peer(anchor), c), exitBlock)
	}
	if _, err = client.RemoveDevice(anchor.DevicePublic(), now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	check(planExit(client, true, id, peer(anchor), ready), exitBlock)
}

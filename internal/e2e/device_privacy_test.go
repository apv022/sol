package e2e

// Device privacy (PROTOCOL.md §Device privacy): a contact gets the contact form of my device
// list (no names, no added times) and shows me as one person; my own devices keep the full
// list; showing my devices to one contact gives them the names, hiding them again takes the
// names out of what they hold, and the phone (no P) learns the contact form from the laptop.

import (
	"context"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
)

// heldList is the device list of person that viewer holds (and would show or relay).
func heldList(t *testing.T, viewer *sold.Daemon, person string) identity.DeviceList {
	t.Helper()
	pk, _ := identity.ParseID(person)
	_, dl, ok := viewer.Cache.Latest(pk)
	if !ok {
		t.Fatalf("no list of %s", person)
	}
	return dl
}

// personAt is how viewer's admin API shows person.
func personAt(viewer *sold.Daemon, person string) (sold.PersonInfo, bool) {
	for _, p := range viewer.People() {
		if p.ID == person {
			return p, true
		}
	}
	return sold.PersonInfo{}, false
}

// leaks reports whether p carries any device name or per-device presence.
func leaks(p sold.PersonInfo) bool {
	for _, d := range p.Devices {
		if d.Name != "" || d.Online {
			return true
		}
	}
	return p.DevicesShown
}

func TestDevicePrivacy(t *testing.T) {
	ctx := context.Background()
	clear := []sold.TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}
	laptop := startNet(t, netNode{o: sold.InitOptions{Name: "Ada", Device: "Ada's laptop"}, transports: clear})
	phone := startNet(t, netNode{o: sold.InitOptions{Join: true, Device: "Ada's phone"}, transports: clear})
	bob := startNet(t, netNode{o: sold.InitOptions{Name: "Bob", Device: "desktop"}, transports: clear})
	join, err := laptop.Invite(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := phone.Pair(ctx, join); err != nil {
		t.Fatal(err)
	}
	waitSession(t, laptop, phone)
	pairNodes(t, laptop, bob)
	waitSession(t, bob, laptop)
	waitSession(t, bob, phone)
	ada, bobID := laptop.PersonID(), bob.PersonID()

	// My own devices see each other by name.
	eventually(t, "the phone holds the full list", func() bool {
		b, err := phone.Keyring.Bundle()
		return err == nil && len(b.Devices.Devices) == 2 && !b.Devices.IsRedacted()
	})
	// Bob holds only the contact form, from either of my devices, and shows me as one person.
	eventually(t, "Bob holds the contact form of both devices", func() bool {
		dl := heldList(t, bob, ada)
		p, ok := personAt(bob, ada)
		return dl.IsRedacted() && len(dl.Devices) == 2 && ok && p.Online && !leaks(p)
	})
	eventually(t, "the phone sends the contact form too", func() bool {
		_, red, err := phone.Keyring.ContactBundle(false, false)
		return err == nil && red
	})
	if p, _ := personAt(laptop, bobID); p.ShowDevices {
		t.Fatal("devices shown by default")
	}

	// Show my devices to Bob: the list is re-signed and Bob gets the names.
	if p, err := laptop.SetShowDevices(bobID, true); err != nil || !p.ShowDevices {
		t.Fatalf("show devices: %+v %v", p, err)
	}
	eventually(t, "Bob sees Ada's devices by name", func() bool {
		p, _ := personAt(bob, ada)
		if !p.DevicesShown || len(p.Devices) != 2 {
			return false
		}
		names := map[string]bool{}
		for _, d := range p.Devices {
			names[d.Name] = true
		}
		return names["Ada's laptop"] && names["Ada's phone"]
	})
	// The choice replicated: the phone sends Bob the full form too.
	eventually(t, "the phone shows Bob the devices", func() bool {
		pk, _ := identity.ParseID(bobID)
		return phone.Sessions.ShowsDevices(pk)
	})

	// Hide them again from the phone (no P): the laptop re-signs and Bob's copy loses the names.
	if _, err := phone.SetShowDevices(bobID, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Bob holds the contact form again", func() bool {
		p, _ := personAt(bob, ada)
		return heldList(t, bob, ada).IsRedacted() && !leaks(p) && p.Online
	})

}

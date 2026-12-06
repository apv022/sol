package e2e

import (
	"context"
	"errors"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/sdk/go/sol"
)

// TestMakeAnotherDeviceAdmin: the laptop makes the phone an admin; the phone then holds the
// person key and manages Sol itself (it re-signs the device list, which the laptop adopts).
// Made not an admin again from the laptop, the phone lets go of the key. Promoting a device
// that is offline fails and leaves the device list as it was.
func TestMakeAnotherDeviceAdmin(t *testing.T) {
	ctx := context.Background()
	laptop := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	phone := joinNode(t, laptop, nil)
	waitSession(t, laptop, phone)
	waitSession(t, phone, laptop)
	if phone.Keyring.IsAdmin() {
		t.Fatal("a joined device starts as an admin")
	}
	devOf := func(d *sold.Daemon, id string) sold.DeviceInfo {
		for _, x := range d.Devices() {
			if x.ID == id {
				return x
			}
		}
		return sold.DeviceInfo{}
	}
	// Before: the phone may not change the device list.
	newName := "laptop 2"
	if _, err := phone.UpdateDevice(ctx, laptop.DeviceID(), sold.DevicePatch{Name: &newName}); err == nil {
		t.Fatal("a non-admin device changed the device list")
	}

	on, off := true, false
	if _, err := laptop.UpdateDevice(ctx, phone.DeviceID(), sold.DevicePatch{Admin: &on}); err != nil {
		t.Fatal(err)
	}
	if !phone.Keyring.IsAdmin() || !devOf(laptop, phone.DeviceID()).Admin {
		t.Fatal("the phone did not become an admin")
	}
	eventually(t, "the phone sees itself as admin", func() bool { return devOf(phone, phone.DeviceID()).Admin })

	// The phone manages Sol now: it renames the laptop, and the laptop adopts the new list.
	if _, err := phone.UpdateDevice(ctx, laptop.DeviceID(), sold.DevicePatch{Name: &newName}); err != nil {
		t.Fatalf("the new admin could not change the device list: %v", err)
	}
	eventually(t, "the laptop adopts the phone's list", func() bool { return devOf(laptop, laptop.DeviceID()).Name == newName })
	if !laptop.Keyring.IsAdmin() {
		t.Fatal("the laptop lost its key when the phone became admin")
	}

	// Not an admin any more: the phone drops P.
	if _, err := laptop.UpdateDevice(ctx, phone.DeviceID(), sold.DevicePatch{Admin: &off}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the phone lets go of the person key", func() bool { return !phone.Keyring.IsAdmin() })
	if _, err := phone.UpdateDevice(ctx, laptop.DeviceID(), sold.DevicePatch{Name: &newName}); err == nil {
		t.Fatal("a demoted device still changes the device list")
	}

	// Offline: the handover fails and the list stays as it was.
	phone.Close()
	sold.AdminGrantTimeout = 3 * time.Second
	defer func() { sold.AdminGrantTimeout = 30 * time.Second }()
	_, err := laptop.UpdateDevice(ctx, phone.DeviceID(), sold.DevicePatch{Admin: &on})
	var se *sol.Error
	if !errors.As(err, &se) || se.Code != "unavailable" {
		t.Fatalf("promoting an offline device: %v", err)
	}
	if devOf(laptop, phone.DeviceID()).Admin {
		t.Fatal("the list names an admin that does not hold the key")
	}
}

package identity

import (
	"errors"
	"testing"
	"time"
)

// The admin signs a contact form beside every list; a contact gets keys and flags but no
// names or added times; it survives a restart; a sibling without P adopts it.
func TestContactFormOfTheDeviceList(t *testing.T) {
	dir := t.TempDir()
	admin, err := Create(dir, "Ada", "Ada's laptop", t0)
	if err != nil {
		t.Fatal(err)
	}
	phone, err := NewDevice(t.TempDir(), t0)
	if err != nil {
		t.Fatal(err)
	}
	dl, err := admin.AddDevice(phone.DeviceKey(), phone.PairKey(), "Ada's phone", FlagAnchor, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	full := mustBundle(t, admin)
	if err := phone.Adopt(full.Person, dl); err != nil {
		t.Fatal(err)
	}

	cb, redacted, err := admin.ContactBundle(false, false)
	if err != nil || !redacted {
		t.Fatalf("admin contact bundle: redacted=%v %v", redacted, err)
	}
	if !cb.Devices.IsRedacted() || cb.Devices.Seq != dl.Seq || len(cb.Devices.Devices) != 2 {
		t.Fatalf("contact form: %+v", cb.Devices)
	}
	if !SameMembers(cb.Devices, dl) {
		t.Fatal("contact form lists other devices")
	}
	if _, err := VerifyBundle(cb, admin.DevicePublic()); err != nil {
		t.Fatalf("contact form does not verify: %v", err)
	}
	if d, _ := cb.Devices.Find(phone.DevicePublic()); !d.Anchor() {
		t.Fatal("contact form lost the anchor flag")
	}
	// Shown to the contact: the full list.
	if fb, red, _ := admin.ContactBundle(false, true); red || fb.Devices.IsRedacted() {
		t.Fatal("full form requested but redacted")
	}
	// Anonymous contacts get the contact form too.
	if ab, red, _ := admin.ContactBundle(true, false); !red || !ab.Devices.IsRedacted() {
		t.Fatal("anonymous bundle carries device names")
	}

	// Restart: the contact form is read back.
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, red, _ := again.ContactBundle(false, false); !red {
		t.Fatal("contact form lost on restart")
	}

	// The phone holds no P: until it gets the contact form it can only send the full list.
	if _, red, _ := phone.ContactBundle(false, false); red {
		t.Fatal("phone made a contact form without P")
	}
	cl, ok := admin.ContactList()
	if !ok {
		t.Fatal("admin has no contact list")
	}
	if err := phone.AdoptContactList(cl); err != nil {
		t.Fatal(err)
	}
	if pb, red, _ := phone.ContactBundle(false, false); !red || !pb.Devices.IsRedacted() {
		t.Fatal("phone still sends names after adopting the contact form")
	}
	// The full list offered as the contact form is refused.
	if err := phone.AdoptContactList(dl); !errors.Is(err, ErrNotContactForm) {
		t.Fatalf("full list adopted as contact form: %v", err)
	}

	// Re-signing bumps the seq of both forms.
	nl, err := admin.ResignDevices(t0.Add(time.Minute))
	if err != nil || nl.Seq <= dl.Seq {
		t.Fatalf("resign: %v seq %d", err, nl.Seq)
	}
	if cb2, red, _ := admin.ContactBundle(false, false); !red || cb2.Devices.Seq != nl.Seq {
		t.Fatal("contact form not re-signed with the list")
	}
	// The phone's old contact form no longer matches its list once it adopts the new one.
	if err := phone.Adopt(full.Person, nl); err != nil {
		t.Fatal(err)
	}
	if _, red, _ := phone.ContactBundle(false, false); red {
		t.Fatal("phone sent a contact form of an older seq")
	}
	if err := phone.AdoptContactList(cl); !errors.Is(err, ErrStale) {
		t.Fatalf("older contact form: %v", err)
	}
	if _, err := phone.ResignDevices(t0); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("phone resign: %v", err)
	}
}

// A contact holding one form of a seq is not refused when the other form arrives.
func TestCacheKeepsEitherFormOfOneSeq(t *testing.T) {
	admin, err := Create(t.TempDir(), "Ada", "laptop", t0)
	if err != nil {
		t.Fatal(err)
	}
	cb, _, _ := admin.ContactBundle(false, false)
	full := mustBundle(t, admin)
	c := NewCache()
	if _, err := c.Accept(cb, admin.DevicePublic()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Accept(full, admin.DevicePublic()); err != nil {
		t.Fatalf("full form after contact form: %v", err)
	}
	if _, dl, _ := c.Latest(full.Person.Person); !dl.IsRedacted() {
		t.Fatal("cache replaced the contact form it held with the full form of the same seq")
	}
}

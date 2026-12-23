package identity

// The contact form of the device list (design/PROTOCOL.md §Device privacy).
//
// A device list names my devices and says when each was added. My own devices need that; a
// contact needs only the keys (to verify my devices and reach them) and the flags. So an admin
// device signs two forms of every list at the same seq: the full one, kept in the keyring file
// and sent to my own devices, and the contact form (Redacted: no names, no added times), sent to
// contacts unless I chose to show them my devices. The contact form lives in its own file next
// to the keyring (ContactListFile), so an older Sol that reads only the keyring file still
// starts after a downgrade.
//
// Two forms of one seq differ only in names and times. A receiver that holds one form and gets
// the other at the same seq keeps the one it has (SameMembers) instead of calling it a
// conflict; switching a contact between forms re-signs at a new seq (ResignDevices) so the
// switch reaches them.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/sol/internal/fsutil"
)

// ContactListFile holds the signed contact form of the current device list (0600).
const ContactListFile = "contact-devices.list"

// Redacted returns l as a contact sees it by default: the same person, seq, keys, pair keys
// and flags, with every name and added time left out. The copy is unsigned.
func (l DeviceList) Redacted() DeviceList {
	r := DeviceList{Person: l.Person, Seq: l.Seq}
	for _, d := range l.Devices {
		r.Devices = append(r.Devices, Device{Key: d.Key, Pair: d.Pair, Flags: d.Flags})
	}
	return r
}

// IsRedacted reports whether no device in l carries a name or an added time: the person did
// not show their devices to whoever holds l.
func (l DeviceList) IsRedacted() bool {
	for _, d := range l.Devices {
		if d.Name != "" || d.Added != 0 {
			return false
		}
	}
	return true
}

// SameMembers reports whether a and b are two forms of one list: same person and seq, and the
// same devices in the same order with the same pair keys and flags (names and added times
// aside).
func SameMembers(a, b DeviceList) bool {
	if !bytes.Equal(a.Person, b.Person) || a.Seq != b.Seq || len(a.Devices) != len(b.Devices) {
		return false
	}
	for i := range a.Devices {
		x, y := a.Devices[i], b.Devices[i]
		if !bytes.Equal(x.Key, y.Key) || !bytes.Equal(x.Pair, y.Pair) || x.Flags != y.Flags {
			return false
		}
	}
	return true
}

func (k *Keyring) contactPath() string { return filepath.Join(k.dir, ContactListFile) }

// loadContactList reads the stored contact form, keeping it only if it verifies under the
// current person key. Called from Open.
func (k *Keyring) loadContactList() {
	b, err := os.ReadFile(k.contactPath())
	if err != nil || k.st.pc == nil {
		return
	}
	cl, err := ParseDeviceList(b)
	if err != nil || !bytes.Equal(cl.Person, k.st.pc.Person) || cl.Verify(k.st.pc.Key) != nil || !cl.IsRedacted() {
		return
	}
	k.cl = &cl
}

// storeContactList persists cl and makes it current. Callers hold k.mu.
func (k *Keyring) storeContactList(cl DeviceList) error {
	if err := fsutil.WriteFileAtomic(k.contactPath(), cl.Marshal(), 0o600); err != nil {
		return fmt.Errorf("writing the contact device list: %w", err)
	}
	k.cl = &cl
	return nil
}

// signContactLocked signs the contact form of the current list when this device holds P and
// has none for the current seq. A failure leaves contacts on the full form for now (the next
// change tries again); it never fails the change itself. Callers hold k.mu.
func (k *Keyring) signContactLocked() {
	s := k.st
	if s.dl == nil || s.person.IsZero() || (k.cl != nil && k.cl.Seq == s.dl.Seq && bytes.Equal(k.cl.Person, s.dl.Person)) {
		return
	}
	cl := s.dl.Redacted()
	if cl.Sign(s.person) != nil {
		return
	}
	_ = k.storeContactList(cl)
}

// contactListLocked returns the contact form for the current list, if this device has it.
func (k *Keyring) contactListLocked() (DeviceList, bool) {
	if k.st.dl == nil {
		return DeviceList{}, false
	}
	if k.st.dl.IsRedacted() {
		return *k.st.dl, true // nothing to hide: the full form is the contact form
	}
	if k.cl == nil || k.cl.Seq != k.st.dl.Seq || !SameMembers(*k.cl, k.st.dl.Redacted()) {
		return DeviceList{}, false
	}
	return *k.cl, true
}

// ContactList returns the signed contact form of the current device list, to hand to my
// other devices (which may not hold P). ok is false while this device has none for the
// current seq.
func (k *Keyring) ContactList() (DeviceList, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	cl, ok := k.contactListLocked()
	cl.Devices = append([]Device(nil), cl.Devices...)
	return cl, ok
}

// ErrNotContactForm refuses a list offered as the contact form that is not one.
var ErrNotContactForm = errors.New("identity: not the contact form of my device list")

// AdoptContactList stores the contact form of my device list that another of my devices
// signed. It must verify under my current person key, be redacted, and either match my
// current list (same seq, same members) or be for a newer seq (kept until the newer full list
// arrives). Anything else is refused; an older one is ErrStale.
func (k *Keyring) AdoptContactList(cl DeviceList) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.pc == nil || k.st.dl == nil {
		return ErrNoPerson
	}
	if !bytes.Equal(cl.Person, k.st.pc.Person) || !cl.IsRedacted() {
		return ErrNotContactForm
	}
	if err := cl.Verify(k.st.pc.Key); err != nil {
		return fmt.Errorf("contact device list: %w", err)
	}
	switch {
	case cl.Seq < k.st.dl.Seq:
		return ErrStale
	case cl.Seq == k.st.dl.Seq && !SameMembers(cl, k.st.dl.Redacted()):
		return ErrNotContactForm
	}
	if k.cl != nil && k.cl.Seq >= cl.Seq && bytes.Equal(k.cl.Person, cl.Person) {
		return nil // already have it (or a newer one)
	}
	return k.storeContactList(cl)
}

// ContactBundle returns this device's bundle as a contact may see it. full shows my device
// names (the person chose to show their devices to this contact); anonymous gives the
// onion-only endpoint record (AnonymousBundle). Without full, the device list is the contact
// form; redacted is false when this device holds no contact form for the current list yet (a
// device without P waiting for an admin device of mine), and the full list goes out instead,
// since a contact must still be able to verify and reach this device.
func (k *Keyring) ContactBundle(anonymous, full bool) (b Bundle, redacted bool, err error) {
	k.mu.Lock() // once for all of it: the list must not change between the two forms
	defer k.mu.Unlock()
	if anonymous {
		b, err = k.anonymousBundleLocked()
	} else {
		b, err = k.bundleLocked()
	}
	if err != nil || full {
		return b, false, err
	}
	cl, ok := k.contactListLocked()
	if !ok {
		return b, false, nil
	}
	cl.Devices = append([]Device(nil), cl.Devices...)
	b.Devices = cl
	return b, true, nil
}

// ResignDevices signs the current device list again at a new seq (both forms), so a contact
// that holds one form gets the other: used when the person shows or hides their devices from
// a contact. Admin only (ErrNotAdmin).
func (k *Keyring) ResignDevices(now time.Time) (DeviceList, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.dl == nil {
		return DeviceList{}, ErrNoPerson
	}
	return k.signList(append([]Device(nil), k.st.dl.Devices...), now)
}

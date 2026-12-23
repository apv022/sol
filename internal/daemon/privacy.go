package daemon

// Per-person privacy (design/PROTOCOL.md §Anonymous contacts). My devices and buddies (every
// contact by default) use WireGuard direct first, then TLS direct, Tor last; an anonymous
// contact is Tor only, both ways, and never learns an address of mine. The flag lives in my
// contacts feed, so all my devices agree; each device applies a change it sees (made here or
// replicated) to its own sessions and re-signs its own endpoint record with a higher seq, so
// no contact ever holds both forms (full and onion-only) of one record.

import (
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// AnonymousWarning is what the Sol app and the CLI say when a contact is made anonymous.
const AnonymousWarning = "From now on they only reach you over Tor and only learn your onion address. " +
	"Any IP address of yours they have already seen can't be taken back."

// SetAnonymous makes a contact anonymous (Tor only, both ways) or, with false, a buddy.
func (d *Daemon) SetAnonymous(id string, anonymous bool) (PersonInfo, error) {
	pub, err := identity.ParseID(id)
	if err != nil || !d.Contacts.IsContact(pub) {
		return PersonInfo{}, sol.Errorf("not_found", "not a contact: "+id)
	}
	if err := d.Contacts.SetAnonymous(pub, anonymous); err != nil {
		return PersonInfo{}, err
	}
	d.privacyChanged()
	d.API.PersonChanged(id)
	p, _ := d.person(id)
	return p, nil
}

// notePrivacy records who is anonymous now, without acting on it (at start, before the network is
// up: whatever arrives after it is a change).
func (d *Daemon) notePrivacy() {
	d.privMu.Lock()
	defer d.privMu.Unlock()
	d.known, d.anon, d.shown = map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range d.Contacts.List() {
		d.known[id] = true
		if pub, err := identity.ParseID(id); err == nil {
			d.anon[id] = d.Contacts.Anonymous(pub)
			d.shown[id] = d.Contacts.ShowsDevices(pub)
		}
	}
}

// privacyChanged applies every change of a known contact between anonymous and buddy since
// the last call: sessions that no longer fit close, WireGuard learns or forgets them, and
// this device's endpoint record is re-signed and pushed (each peer gets the form it may see).
// A new contact needs none of it: it got the right form when it was paired.
func (d *Daemon) privacyChanged() {
	d.privMu.Lock()
	defer d.privMu.Unlock()
	known, anon, shown := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var changed, gone []identity.Ref
	reshow := 0
	for _, id := range d.Contacts.List() {
		pub, err := identity.ParseID(id)
		if err != nil {
			continue
		}
		known[id] = true
		a, sh := d.Contacts.Anonymous(pub), d.Contacts.ShowsDevices(pub)
		anon[id], shown[id] = a, sh
		if d.known[id] && a != d.anon[id] {
			changed = append(changed, pub)
		}
		if d.known[id] && sh != d.shown[id] {
			reshow++
		}
	}
	for id := range d.known {
		if pub, err := identity.ParseID(id); err == nil && !known[id] {
			gone = append(gone, pub)
		}
	}
	d.known, d.anon, d.shown = known, anon, shown
	if d.ctx.Err() != nil {
		return
	}
	for _, p := range gone {
		d.forgetPerson(p)
	}
	if reshow > 0 {
		d.devicesShownChanged(reshow)
	}
	if len(changed) == 0 {
		return
	}
	for _, p := range changed {
		d.Sessions.ContactChanged(p)
	}
	d.netMu.Lock()
	_, err := d.Keyring.BumpEndpoints(time.Now())
	d.netMu.Unlock()
	if err != nil {
		d.log.Warn("could not re-sign the endpoint record", "err", err)
		return
	}
	d.log.Info("a contact's privacy changed; re-signed this device's endpoints", "contacts", len(changed))
	d.Sessions.BundleChanged()
}

// ShowDevicesNote is what the Sol app and the CLI say about showing my devices to a contact.
const ShowDevicesNote = "They see your device names and which of them are online. Turning it off stops that " +
	"from the next update on; what they have already seen can't be taken back."

// SetShowDevices shows my devices (names, and which are online) to a contact, or hides them
// again (PROTOCOL.md §Device privacy). The choice lives in my contacts feed, so every device
// of mine follows it; an admin device re-signs my device list so the contact gets the new form.
func (d *Daemon) SetShowDevices(id string, show bool) (PersonInfo, error) {
	pub, err := identity.ParseID(id)
	if err != nil || !d.Contacts.IsContact(pub) {
		return PersonInfo{}, sol.Errorf("not_found", "not a contact: "+id)
	}
	if err := d.Contacts.SetShowsDevices(pub, show); err != nil {
		return PersonInfo{}, err
	}
	d.privacyChanged()
	d.API.PersonChanged(id)
	p, _ := d.person(id)
	return p, nil
}

// devicesShownChanged re-signs my device list at a new seq, so a contact who holds one form of
// it (full or contact) gets the other: a contact keeps whichever form of a seq it got first.
// Only an admin device can; on any other the change waits for one (my admin devices see the
// same contacts feed and do it when they apply it).
func (d *Daemon) devicesShownChanged(n int) {
	if !d.Keyring.IsAdmin() {
		d.log.Info("who sees my devices changed; an admin device of mine will re-sign the device list", "contacts", n)
		return
	}
	if _, err := d.Keyring.ResignDevices(time.Now()); err != nil {
		d.log.Warn("could not re-sign the device list", "err", err)
		return
	}
	d.log.Info("who sees my devices changed; re-signed the device list", "contacts", n)
	d.Sessions.BundleChanged()
}

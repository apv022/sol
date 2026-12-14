package appapi

import (
	"cmp"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// online reports whether a session with the device is up.
func (s *Server) online(dev identity.Ref) bool {
	if s.n.Sessions == nil {
		return false
	}
	ss, ok := s.n.Sessions.Session(dev)
	return ok && ss.Alive()
}

// isContact reports whether id is a (not removed) contact.
func (s *Server) isContact(id string) bool {
	pub, err := identity.ParseID(id)
	return err == nil && s.n.Contacts != nil && s.n.Contacts.IsContact(pub)
}

// Contact returns a contact as GET /v1/people shows it.
func (s *Server) Contact(id string) (sol.Contact, bool) {
	pub, err := identity.ParseID(id)
	if err != nil || s.n.Contacts == nil || !s.n.Contacts.IsContact(pub) {
		return sol.Contact{}, false
	}
	name, _ := s.n.Contacts.Name(pub)
	pet := petname(name, id)
	if s.cfg.Petname != nil {
		if p := s.cfg.Petname(id); p != "" {
			pet = p
		}
	}
	c := sol.Contact{ID: id, Name: name, Petname: pet, Renamed: pet != petname(name, id), Devices: []sol.Device{},
		SharesWithMe: []string{}, IShare: []string{}}
	s.profileOf(id, &c)
	if s.n.Cache != nil {
		if _, dl, ok := s.n.Cache.Latest(pub); ok {
			// A contact who did not show me their devices sent the contact form of their list
			// (no names): then presence is the person's only, and devices are bare keys that
			// apps need for per-device crypto (PROTOCOL.md §Device privacy).
			c.DevicesShown = !dl.IsRedacted()
			for _, d := range dl.Devices {
				on := s.online(d.Ref())
				c.Online = c.Online || on
				dev := sol.Device{ID: identity.ID(d.Ref()), Anchor: d.Anchor()}
				if c.DevicesShown {
					dev.Name, dev.Online = d.Name, on
				}
				c.Devices = append(c.Devices, dev)
			}
		}
	}
	if s.n.Shares != nil {
		for k := range s.n.Shares.IncomingAll(id) {
			c.SharesWithMe = append(c.SharesWithMe, k)
		}
		for addr, why := range s.n.Shares.ReadableBy(id) {
			if why == feeds.ModeCoauthor {
				continue
			}
			if _, app, name, err := feeds.ParseAddress(addr); err == nil {
				c.IShare = append(c.IShare, app+"/"+name)
			}
		}
	}
	sort.Strings(c.SharesWithMe)
	sort.Strings(c.IShare)
	return c, true
}

// petname is the short handle of a contact: the lowercased first word of their name, or the
// start of their ID when they have no usable name.
func petname(name, id string) string {
	f := strings.Fields(strings.ToLower(name))
	if len(f) == 0 {
		return id[:8]
	}
	return f[0]
}

// contacts returns every contact, by name then ID.
func (s *Server) contacts() []sol.Contact {
	out := []sol.Contact{}
	if s.n.Contacts == nil {
		return out
	}
	for _, id := range s.n.Contacts.List() {
		if c, ok := s.Contact(id); ok {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b sol.Contact) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// people serves GET /v1/people.
func (s *Server) people(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	return s.contacts(), nil
}

// devices serves GET /v1/devices: my devices, this one always online.
func (s *Server) devices(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	out := []sol.Device{}
	b, err := s.n.Keyring.Bundle()
	if err != nil {
		return out, nil
	}
	mine := s.n.Keyring.DevicePublic()
	for _, d := range b.Devices.Devices {
		on := d.Ref().Equal(mine) || s.online(d.Ref())
		out = append(out, sol.Device{ID: identity.ID(d.Ref()), Name: d.Name, Online: on, Anchor: d.Anchor()})
	}
	return out, nil
}

// PersonChanged pushes a "person" event for a contact (online state, devices or shares changed).
func (s *Server) PersonChanged(id string) {
	if c, ok := s.Contact(id); ok {
		s.events.add(rec{kind: sol.EventPerson, person: &c})
	}
}

// profileOf fills the profile name and picture hash of person id into c.
func (s *Server) profileOf(id string, c *sol.Contact) {
	if s.cfg.Profile == nil {
		return
	}
	c.ProfileName, c.Avatar = s.cfg.Profile(id)
}

// MeChanged pushes a "person" event for me (my profile's name or picture changed). Its ID is
// mine, so an app that shows me can tell it from a contact's and use its names.
func (s *Server) MeChanged() {
	me, _ := s.me()
	if me == "" {
		return
	}
	c := sol.Contact{ID: me, Devices: []sol.Device{}, SharesWithMe: []string{}, IShare: []string{}}
	if b, err := s.n.Keyring.Bundle(); err == nil {
		c.Name = b.Person.Name
	}
	s.profileOf(me, &c)
	s.events.add(rec{kind: sol.EventPerson, person: &c})
}

// avatar serves GET /v1/avatars/{hash}: a picture this device holds (mine or a contact's),
// with its real type and nosniff, to apps with the people scope.
func (s *Server) avatar(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	h := r.PathValue("hash")
	if !strings.HasPrefix(h, "sha256:") {
		h = "sha256:" + h
	}
	var b []byte
	var t string
	ok := false
	if s.cfg.Avatar != nil {
		b, t, ok = s.cfg.Avatar(h)
	}
	if !ok {
		return nil, sol.Errorf("not_found", "no such picture")
	}
	w.Header().Set("Content-Type", t)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(b)
	return nil, done
}

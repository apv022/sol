package feeds

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/apv022/sol/internal/identity"
)

// Internal feed names (under InternalApp).
const (
	ContactsFeed = "contacts"
	SharesFeed   = "shares"
	IncomingFeed = "incoming" // what contacts share with me (incomingRecord)
	PinsFeed     = "pins"     // the blobs I pinned (pinRecord)
)

// Share modes (API.md §5).
const (
	ModeRead  = "read"
	ModeWrite = "write"
	// ModeCoauthor marks a feed of mine that I share with a person who
	// write-shared their same-named feed with me: my contributions to their
	// feed. A write share alone never makes a feed of mine readable; my app
	// consents by sharing its co-author feed back (security review F1).
	ModeCoauthor = "coauthor"
)

// stamp orders the writes of a last-writer-wins register across my
// devices: (unix_ms, device ID, seq), the order PROTOCOL.md gives for
// merging a person's device feeds.
type stamp struct {
	ms  int64
	dev string
	seq uint64
}

func (a stamp) after(b stamp) bool {
	if a.ms != b.ms {
		return a.ms > b.ms
	}
	if a.dev != b.dev {
		return a.dev > b.dev
	}
	return a.seq > b.seq
}

// lww folds one of my internal feeds into a map of last-writer-wins
// registers. It catches up lazily from the store on every read, so it
// needs no subscription and is current after replication stores entries.
type lww[V any] struct {
	s    *Store
	name string
	key  func(V) string

	mu    sync.Mutex
	owner string
	pos   uint64
	vals  map[string]V
	stamp map[string]stamp
}

func newLWW[V any](s *Store, name string, key func(V) string) *lww[V] {
	return &lww[V]{s: s, name: name, key: key}
}

// sync catches up with the store. l.mu is held. It returns false before
// this device has a person.
func (l *lww[V]) sync() bool {
	me := l.s.self.Person()
	if me == nil {
		return false
	}
	if id := identity.ID(me); id != l.owner {
		l.owner, l.pos, l.vals, l.stamp = id, 0, map[string]V{}, map[string]stamp{}
	}
	addr := Address(l.owner, InternalApp, l.name)
	for {
		es, err := l.s.Read(addr, l.pos+1, 1000)
		if err != nil || len(es) == 0 {
			return true
		}
		for _, e := range es {
			l.pos = e.Pos
			var v V
			if json.Unmarshal(e.Body, &v) != nil {
				continue
			}
			k := l.key(v)
			st := stamp{e.Time.UnixMilli(), e.Device, e.Seq}
			if old, ok := l.stamp[k]; !ok || st.after(old) {
				l.vals[k], l.stamp[k] = v, st
			}
		}
	}
}

// get returns the current value of key.
func (l *lww[V]) get(key string) (V, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var zero V
	if !l.sync() {
		return zero, false
	}
	v, ok := l.vals[key]
	return v, ok
}

// all returns a copy of every register.
func (l *lww[V]) all() map[string]V {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sync()
	return maps.Clone(l.vals)
}

// head is how many entries of my internal feed this device holds. Every device of mine ends up
// holding the same entries, so a device that is behind has a smaller head.
func (l *lww[V]) head() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sync()
	return l.pos
}

// put appends a new value to my internal feed.
func (l *lww[V]) put(v V) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = l.s.Append(InternalApp, l.name, b)
	return err
}

// contactRecord is the body of an entry in my contacts feed.
type contactRecord struct {
	Person  string `json:"person"`
	Name    string `json:"name"`
	Removed bool   `json:"removed,omitempty"`
	// Anonymous: Tor only, both ways (PROTOCOL.md §Anonymous contacts). Absent means a buddy.
	Anonymous bool `json:"anonymous,omitempty"`
	// ShowDevices: this contact gets my full device list (device names, and so which of my
	// devices are online). Absent means they see only me (PROTOCOL.md §Device privacy). A Sol
	// that does not know the field drops it when it rewrites the record: that hides again.
	ShowDevices bool `json:"show_devices,omitempty"`
}

// Contacts is my contacts list, kept in my internal contacts feed so every
// device of mine shares it (PROTOCOL.md §Settled in C3). It implements
// session.Contacts.
type Contacts struct {
	l *lww[contactRecord]
}

// NewContacts returns the contacts view over s.
func NewContacts(s *Store) *Contacts {
	return &Contacts{l: newLWW(s, ContactsFeed, func(r contactRecord) string { return r.Person })}
}

// IsContact reports whether person is a (not removed) contact.
func (c *Contacts) IsContact(person identity.Ref) bool {
	r, ok := c.l.get(identity.ID(person))
	return ok && !r.Removed
}

// AddContact adds or renames person, keeping whether they are anonymous.
func (c *Contacts) AddContact(person identity.Ref, name string) error {
	r, ok := c.l.get(identity.ID(person))
	if ok && !r.Removed && r.Name == name {
		return nil
	}
	keep := ok && !r.Removed
	return c.l.put(contactRecord{Person: identity.ID(person), Name: name, Anonymous: keep && r.Anonymous, ShowDevices: keep && r.ShowDevices})
}

// AddAnonymousContact adds person as an anonymous contact (an anonymous invite was redeemed).
func (c *Contacts) AddAnonymousContact(person identity.Ref, name string) error {
	return c.l.put(contactRecord{Person: identity.ID(person), Name: name, Anonymous: true})
}

// Anonymous reports whether person is a contact reached only over Tor.
func (c *Contacts) Anonymous(person identity.Ref) bool {
	r, ok := c.l.get(identity.ID(person))
	return ok && !r.Removed && r.Anonymous
}

// SetAnonymous makes a contact anonymous (Tor only) or a buddy (every transport).
func (c *Contacts) SetAnonymous(person identity.Ref, anonymous bool) error {
	r, ok := c.l.get(identity.ID(person))
	if !ok || r.Removed {
		return errors.New("feeds: not a contact")
	}
	if r.Anonymous == anonymous {
		return nil
	}
	r.Anonymous = anonymous
	return c.l.put(r)
}

// ShowsDevices reports whether I chose to show my devices to person.
func (c *Contacts) ShowsDevices(person identity.Ref) bool {
	r, ok := c.l.get(identity.ID(person))
	return ok && !r.Removed && r.ShowDevices
}

// SetShowsDevices shows my devices to a contact, or (false) hides them again.
func (c *Contacts) SetShowsDevices(person identity.Ref, show bool) error {
	r, ok := c.l.get(identity.ID(person))
	if !ok || r.Removed {
		return errors.New("feeds: not a contact")
	}
	if r.ShowDevices == show {
		return nil
	}
	r.ShowDevices = show
	return c.l.put(r)
}

// RemoveContact removes person from the list.
func (c *Contacts) RemoveContact(person identity.Ref) error {
	return c.l.put(contactRecord{Person: identity.ID(person), Removed: true})
}

// Name returns the stored name of a contact.
func (c *Contacts) Name(person identity.Ref) (string, bool) {
	r, ok := c.l.get(identity.ID(person))
	return r.Name, ok && !r.Removed
}

// List returns the IDs of every contact, sorted.
func (c *Contacts) List() []string {
	var out []string
	for id, r := range c.l.all() {
		if !r.Removed {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// shareRecord is the body of an entry in my shares feed. Mode "" unshares.
type shareRecord struct {
	Feed   string `json:"feed"` // <app>/<name>
	Person string `json:"person"`
	Mode   string `json:"mode"`
}

// Share is one row of a feed's sharing records: the feed name (within the
// app), a person ID and the mode. JSON shape of GET /v1/shares.
type Share struct {
	Feed   string `json:"feed"`
	Person string `json:"person"`
	Mode   string `json:"mode"`
}

// Shares is the permission source for replication and blobs: which of my
// feeds I share with whom, kept in my internal shares feed so all my
// devices agree, plus what contacts share with me, as they announced it over
// replication, kept in my internal incoming feed (so every device of mine
// knows it, even one that has not talked to that contact yet).
type Shares struct {
	s        *Store
	contacts *Contacts
	l        *lww[shareRecord]
	in       *lww[incomingRecord]

	setMu sync.Mutex // serializes SetIncoming's read-compare-append

	mu   sync.Mutex
	seen map[string]map[string]string // incoming as last announced on the bus
}

// incomingRecord is the body of an entry in my incoming feed: everything
// one contact announced as readable to me, "<app>/<name>" -> mode. It
// replaces the previous record for that person (last writer wins).
type incomingRecord struct {
	Person string            `json:"person"`
	Shares map[string]string `json:"shares"`
	// Ver is the sharer's Version when they announced Shares (0 from older builds). An
	// announcement with a lower Ver comes from one of their devices that is behind, and is
	// ignored.
	Ver uint64 `json:"ver,omitempty"`
}

// NewShares returns the sharing view over s. contacts, if not nil, limits
// sharing to contacts. An incoming.json left by an older build is folded
// into the incoming feed and removed.
func NewShares(s *Store, contacts *Contacts) (*Shares, error) {
	sh := &Shares{s: s, contacts: contacts,
		l:  newLWW(s, SharesFeed, func(r shareRecord) string { return r.Feed + "|" + r.Person }),
		in: newLWW(s, IncomingFeed, func(r incomingRecord) string { return r.Person })}
	raw, err := os.ReadFile(sh.incomingPath())
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	case s.self.Person() != nil:
		var old map[string]map[string]string
		if err := json.Unmarshal(raw, &old); err != nil {
			return nil, fmt.Errorf("feeds: %s: %w", sh.incomingPath(), err)
		}
		for p, m := range old {
			if err := sh.SetIncoming(p, m, 0); err != nil {
				return nil, err
			}
		}
		os.Remove(sh.incomingPath())
	}
	sh.seen = sh.incomingNow()
	s.onStored(func(e Entry) {
		if me := s.self.Person(); me != nil && e.Feed == Address(identity.ID(me), InternalApp, IncomingFeed) {
			sh.announceIncoming()
		}
	})
	return sh, nil
}

// incomingNow folds the incoming feed into person -> "<app>/<name>" -> mode.
func (sh *Shares) incomingNow() map[string]map[string]string {
	out := map[string]map[string]string{}
	for p, r := range sh.in.all() {
		if len(r.Shares) > 0 {
			out[p] = r.Shares
		}
	}
	return out
}

// announceIncoming publishes EventFeed for every feed that became readable
// or unreadable to me since the last announcement, whichever of my devices
// recorded the change.
func (sh *Shares) announceIncoming() {
	now := sh.incomingNow()
	sh.mu.Lock()
	defer sh.mu.Unlock() // publishing never blocks, so it may run under the lock
	for p, old := range sh.seen {
		for k := range old {
			if _, ok := now[p][k]; !ok {
				sh.s.bus.Publish(Event{Type: EventFeed, Feed: p + "/" + k, Readable: false})
			}
		}
	}
	for p, m := range now {
		for k := range m {
			if _, ok := sh.seen[p][k]; !ok {
				sh.s.bus.Publish(Event{Type: EventFeed, Feed: p + "/" + k, Readable: true})
			}
		}
	}
	sh.seen = now
}

func (sh *Shares) incomingPath() string { return filepath.Join(sh.s.Dir(), "incoming.json") }

// Share shares my feed app/name with people in mode (read or write).
func (sh *Shares) Share(app, name string, people []string, mode string) error {
	if mode != ModeRead && mode != ModeWrite {
		return fmt.Errorf("%w: mode must be read or write", ErrInvalid)
	}
	return sh.set(app, name, people, mode)
}

// Unshare stops sharing my feed app/name with people.
func (sh *Shares) Unshare(app, name string, people []string) error {
	return sh.set(app, name, people, "")
}

func (sh *Shares) set(app, name string, people []string, mode string) error {
	if !ValidApp(app) || app == InternalApp || !ValidName(name) {
		return fmt.Errorf("%w: bad app or feed name", ErrInvalid)
	}
	for _, p := range people {
		pub, err := identity.ParseID(p)
		if err != nil {
			return fmt.Errorf("%w: bad person", ErrInvalid)
		}
		if sh.contacts != nil && mode != "" && !sh.contacts.IsContact(pub) {
			return fmt.Errorf("%w: %s is not a contact", ErrInvalid, p)
		}
	}
	for _, p := range people {
		if sh.Mode(app, name, p) == mode {
			continue
		}
		if err := sh.l.put(shareRecord{Feed: app + "/" + name, Person: p, Mode: mode}); err != nil {
			return err
		}
	}
	return nil
}

// Drop ends all sharing with person, both ways: my feeds are no longer shared with them, and what
// they announced as readable to me is forgotten. A contact added again starts with nothing shared.
func (sh *Shares) Drop(person string) error {
	for _, r := range sh.l.all() {
		if r.Person != person || r.Mode == "" {
			continue
		}
		if err := sh.l.put(shareRecord{Feed: r.Feed, Person: person}); err != nil {
			return err
		}
	}
	sh.setMu.Lock()
	defer sh.setMu.Unlock()
	if r, ok := sh.in.get(person); ok && len(r.Shares) > 0 {
		return sh.in.put(incomingRecord{Person: person, Ver: r.Ver})
	}
	return nil
}

// Mode returns how my feed app/name is shared with person ("" if not).
func (sh *Shares) Mode(app, name, person string) string {
	r, _ := sh.l.get(app + "/" + name + "|" + person)
	return r.Mode
}

// List returns the sharing records of my feed app/name, by person.
func (sh *Shares) List(app, name string) []Share {
	out := []Share{}
	for _, r := range sh.l.all() {
		if r.Feed == app+"/"+name && r.Mode != "" {
			out = append(out, Share{Feed: name, Person: r.Person, Mode: r.Mode})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Person < out[j].Person })
	return out
}

// CanRead reports whether reader (a person ID) may read my feed at addr:
// it is mine and reader is me, or I share it with reader. Internal feeds are
// never readable by anyone else. Feeds I don't own are never mine to serve.
//
// A contact's write share is only their claim (they announce it over
// replication), so it never grants anything by itself: otherwise any contact
// could read any feed of mine by announcing a write share of a feed with the
// same name. The co-author feed is readable because my app shared it back.
func (sh *Shares) CanRead(reader, addr string) bool {
	return sh.ReadMode(reader, addr) != ""
}

// ReadMode is CanRead with the reason: "self", ModeRead, ModeWrite,
// ModeCoauthor, or "" when reader may not read addr.
func (sh *Shares) ReadMode(reader, addr string) string {
	owner, app, name, err := ParseAddress(addr)
	me := sh.s.self.Person()
	if err != nil || me == nil || owner != identity.ID(me) {
		return ""
	}
	if reader == owner {
		return "self"
	}
	if app == InternalApp {
		return ""
	}
	m := sh.Mode(app, name, reader)
	if m == ModeRead && sh.Incoming(reader, app, name) == ModeWrite {
		return ModeCoauthor
	}
	return m
}

// ReadableBy returns every feed of mine that person (a contact) may read,
// with the reason (ModeRead, ModeWrite or ModeCoauthor). It agrees with
// ReadMode and also names shared feeds that have no entries yet. Only my own
// sharing records grant anything (see CanRead).
func (sh *Shares) ReadableBy(person string) map[string]string {
	out := map[string]string{}
	me := sh.s.self.Person()
	if me == nil || person == identity.ID(me) {
		return out
	}
	in := sh.IncomingAll(person)
	for _, r := range sh.l.all() {
		if r.Person == person && r.Mode != "" {
			mode := r.Mode
			if mode == ModeRead && in[r.Feed] == ModeWrite {
				mode = ModeCoauthor
			}
			out[identity.ID(me)+"/"+r.Feed] = mode
		}
	}
	return out
}

// Incoming returns how person shares their feed app/name with me, as they
// last announced it ("" if not shared).
func (sh *Shares) Incoming(person, app, name string) string {
	r, _ := sh.in.get(person)
	return r.Shares[app+"/"+name]
}

// IncomingAll returns everything person announced as readable to me:
// "<app>/<name>" -> mode.
func (sh *Shares) IncomingAll(person string) map[string]string {
	r, _ := sh.in.get(person)
	return maps.Clone(r.Shares)
}

// Version is how far my sharing records go: the number of entries of my shares feed this device
// holds. It only grows, and a device of mine that has not caught up yet has a lower one, so a
// contact can tell a stale announcement of what I share from a current one.
func (sh *Shares) Version() uint64 { return sh.l.head() }

// SetIncoming replaces what person shares with me ("<app>/<name>" -> mode,
// as announced by one of their devices at their Version ver, 0 if unknown).
// An announcement from a device of theirs that is behind (a lower ver than
// the one recorded) is ignored: otherwise their phone reconnecting before it
// caught up would take back a share their laptop just made. A change is
// appended to my incoming feed, which replicates to my other devices; every
// device then publishes EventFeed for each feed that became readable or
// unreadable to me.
func (sh *Shares) SetIncoming(person string, m map[string]string, ver uint64) error {
	if _, err := identity.ParseID(person); err != nil {
		return fmt.Errorf("%w: bad person", ErrInvalid)
	}
	sh.setMu.Lock()
	defer sh.setMu.Unlock()
	r, _ := sh.in.get(person)
	if ver > 0 && ver < r.Ver {
		return nil
	}
	if maps.Equal(r.Shares, m) && ver <= r.Ver {
		return nil
	}
	return sh.in.put(incomingRecord{Person: person, Shares: maps.Clone(m), Ver: max(ver, r.Ver)})
}

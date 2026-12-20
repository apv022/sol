package session

import (
	"context"
	"sync"

	"github.com/apv022/sol/internal/identity"
)

// Relation is how a verified peer relates to this device's person.
type Relation string

// Relations.
const (
	Self    Relation = "self"    // another device of my own person
	Contact Relation = "contact" // a person I paired with
)

// Peer is the verified other side of a session. Every handler serving a
// peer request can read it with PeerFrom.
type Peer struct {
	Person   identity.Ref // R_pub
	Device   identity.Ref // D_pub, proven in the handshake
	Relation Relation
}

type peerKey struct{}

func (s *Session) requestContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, peerKey{}, s)
}

// Serves reports whether this exact session carries a peer request. A
// draining connection can have the same peer as its replacement.
func (s *Session) Serves(ctx context.Context) bool {
	return s != nil && ctx.Value(peerKey{}) == s
}

// PeerFrom returns the verified peer of a request served over a session.
func PeerFrom(ctx context.Context) (Peer, bool) {
	s, ok := ctx.Value(peerKey{}).(*Session)
	if !ok || s == nil {
		return Peer{}, false
	}
	return s.peer, true
}

// Contacts is the minimal view of the people this device has paired with.
// The full store (names, sharing, replication to my other devices) is a
// later ticket; the session layer only needs to ask and to add.
type Contacts interface {
	IsContact(person identity.Ref) bool
	// AddContact records a person after a successful pair handshake. name is
	// the name in their (verified) person certificate.
	AddContact(person identity.Ref, name string) error
}

// MemContacts is an in-memory Contacts, for tests and until the real store
// exists. Safe for concurrent use.
type MemContacts struct {
	mu sync.Mutex
	m  map[string]string
}

// NewMemContacts returns an empty store.
func NewMemContacts() *MemContacts { return &MemContacts{m: map[string]string{}} }

// IsContact reports whether person was added.
func (c *MemContacts) IsContact(person identity.Ref) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.m[string(person)]
	return ok
}

// AddContact adds or renames person.
func (c *MemContacts) AddContact(person identity.Ref, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[string(person)] = name
	return nil
}

// Name returns the stored name of person.
func (c *MemContacts) Name(person identity.Ref) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, ok := c.m[string(person)]
	return n, ok
}

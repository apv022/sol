package session

// Handing the person key P to another of my devices, so it can manage Sol too (sign the
// device list, the profile, approve new devices). Invariants:
//   - P only ever travels inside a session between two devices of the same person: mutually
//     authenticated by the handshake and end-to-end encrypted (hybrid X25519 + ML-KEM-768,
//     internal/wire), whatever the transport.
//   - The sender must be an admin (it holds P) and the request carries the device list it
//     signed that marks the receiver admin; the receiver adopts that list first and takes P
//     only if it is the current P and the list really names it admin.
//   - The seed is never logged and never answered back.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/apv022/sol/internal/identity"
)

// PersonKeyPath is where an admin device hands P to another of my devices.
const PersonKeyPath = "/p/person-key"

type personKeyGrant struct {
	Bundle []byte `json:"bundle"` // the sender's bundle, with the device list making me admin
	Seed   []byte `json:"seed"`   // P's seed
}

// GrantAdmin hands P to my device dev, which must already be marked admin in this device's
// current list. The device must be reachable now.
func (m *Manager) GrantAdmin(ctx context.Context, dev identity.Ref) error {
	me := m.kr.Person()
	if me == nil {
		return identity.ErrNoPerson
	}
	seed, err := m.kr.PersonSeed()
	if err != nil {
		return err
	}
	b, err := m.kr.Bundle()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(personKeyGrant{Bundle: b.Marshal(), Seed: seed})
	clear(seed)
	defer clear(body)
	s, err := m.Connect(ctx, me, dev)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://peer"+PersonKeyPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("session: the device refused the person key: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// servePersonKey takes P from another admin device of mine.
func (m *Manager) servePersonKey(w http.ResponseWriter, r *http.Request) {
	from, ok := PeerFrom(r.Context())
	if !ok || from.Relation != Self {
		http.Error(w, "my own devices only", http.StatusForbidden)
		return
	}
	var g personKeyGrant
	err := json.NewDecoder(io.LimitReader(r.Body, maxPushBody)).Decode(&g)
	defer clear(g.Seed)
	if err != nil {
		http.Error(w, "bad JSON", http.StatusBadRequest)
		return
	}
	b, err := identity.ParseBundle(g.Bundle)
	if err == nil && !b.Endpoints.Device.Ref().Equal(from.Device) {
		err = errors.New("the bundle is not the sender's")
	}
	if err == nil {
		_, err = identity.VerifyBundle(b, from.Device)
	}
	if err != nil {
		http.Error(w, "bad bundle", http.StatusBadRequest)
		return
	}
	// The sender must be an admin in the list it sent (which the person certificate's P signed).
	if d, ok := b.Devices.Find(from.Device); !ok || !d.Admin() {
		http.Error(w, "only an admin device can hand over the person key", http.StatusForbidden)
		return
	}
	switch err := m.kr.Adopt(b.Person, b.Devices); {
	case err == nil:
		m.prune(b.Person.Person)
	case !errors.Is(err, identity.ErrStale):
		http.Error(w, "device list: "+err.Error(), http.StatusConflict)
		return
	}
	if err := m.kr.TakePersonKey(g.Seed); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	m.log.Info("this device is now an admin: it holds the person key", "from", short(from.Device))
	m.BundleChanged()
	w.WriteHeader(http.StatusNoContent)
}

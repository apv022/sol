package session

// Device privacy (design/PROTOCOL.md §Device privacy). My own devices get my full device list;
// a contact gets its contact form (identity.Keyring.ContactBundle: keys and flags, no names or
// added times) unless I chose to show them my devices. A device without P cannot sign the
// contact form, so my devices hand it to each other: POST /p/devlist, accepted only from a
// device of mine, after a change and when a sibling comes up.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/wire"
)

// DevListPath is the sibling-only endpoint for the contact form of my device list.
const DevListPath = "/p/devlist"

// DeviceDisclosure is implemented by a Contacts store that records which contacts may see my
// devices (names and which are online). Without it, nobody may.
type DeviceDisclosure interface {
	// ShowsDevices reports whether I chose to show my devices to person.
	ShowsDevices(person identity.Ref) bool
}

// ShowsDevices reports whether person gets my full device list: always for my own person,
// for a contact only when I chose so.
func (m *Manager) ShowsDevices(person identity.Ref) bool {
	if me := m.kr.Person(); me != nil && bytes.Equal(person, me) {
		return true
	}
	dd, ok := m.cfg.Contacts.(DeviceDisclosure)
	return ok && len(person) > 0 && dd.ShowsDevices(person)
}

// bundleFor returns the wire form of this device's bundle as person may see it: the full
// bundle for my own devices; for anyone else the contact form of the device list (unless I
// show them my devices) and, for an anonymous contact, the onion-only endpoint record.
func (m *Manager) bundleFor(person identity.Ref) ([]byte, error) {
	if me := m.kr.Person(); me != nil && bytes.Equal(person, me) {
		return m.myBundle()
	}
	b, _, err := m.kr.ContactBundle(len(person) > 0 && m.Anonymous(person), m.ShowsDevices(person))
	if err != nil {
		return nil, err
	}
	return b.Marshal(), nil
}

// pushContactList hands the contact form of my device list to each sibling in ss (best
// effort: a sibling of an older Sol answers 404 and keeps sending its full list).
func (m *Manager) pushContactList(ss []*Session) {
	cl, ok := m.kr.ContactList()
	if !ok {
		return
	}
	body := cl.Marshal()
	for _, s := range ss {
		if s.peer.Relation != Self {
			continue
		}
		ctx, cancel := context.WithTimeout(m.ctx, PushTimeout)
		err := postDevList(ctx, s, body)
		cancel()
		if err != nil && m.ctx.Err() == nil {
			m.log.Debug("handing the contact device list to a sibling failed", "peer", short(s.peer.Device), "err", err)
		}
	}
}

func postDevList(ctx context.Context, s *Session, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://peer"+DevListPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("session: POST %s: %s", DevListPath, resp.Status)
	}
	return nil
}

// serveDevList handles POST /p/devlist from a device of mine.
func (m *Manager) serveDevList(w http.ResponseWriter, r *http.Request) {
	from, ok := PeerFrom(r.Context())
	if !ok || from.Relation != Self {
		http.Error(w, "not my device", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, wire.MaxBundleFrame+1))
	if err != nil {
		return
	}
	cl, err := identity.ParseDeviceList(body)
	if err != nil || len(body) > wire.MaxBundleFrame {
		http.Error(w, "malformed", http.StatusBadRequest)
		return
	}
	before, had := m.kr.ContactList()
	switch err := m.kr.AdoptContactList(cl); {
	case err == nil, errors.Is(err, identity.ErrStale):
	default:
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
	if now, ok := m.kr.ContactList(); ok && (!had || now.Seq != before.Seq) {
		m.BundleChanged() // contacts get the contact form from this device now
	}
}

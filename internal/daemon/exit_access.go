package daemon

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// A paired sibling can diagnose only its own access. This never authorizes
// a tunnel, enumerates other clients, or discloses the Anchor's subnets.
func (d *Daemon) exitAccess(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok {
		panic(http.ErrAbortHandler)
	}
	id := identity.ID(p.Device)
	if !(exitGrant{Enabled: true, ClientID: id}).permits(d.Keyring, p) {
		panic(http.ErrAbortHandler)
	}
	ss, ok := d.Sessions.Session(p.Device)
	if !ok || ss.Anonymous() || !ss.Peer().Device.Equal(p.Device) || ss.Peer().Relation != session.Self || !ss.Peer().Person.Equal(p.Person) {
		panic(http.ErrAbortHandler)
	}
	x := &d.exit
	_, aos := x.platforms()
	x.mu.Lock()
	offer := x.cfg.Offer
	_, granted := x.cfg.Clients[id]
	x.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case !offer:
		w.WriteHeader(http.StatusConflict)
	case !granted:
		w.WriteHeader(http.StatusForbidden)
	case aos == nil || aos.Available() != "":
		w.WriteHeader(http.StatusServiceUnavailable)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// Only include the local access diagnosis in the UI. A transport failure
// or a peer-supplied handshake error is not evidence of refused permission.
func exitRetryReason(err error) string {
	const retry = "Internet traffic is blocked. Sol will retry automatically. Choose Off to use this network directly."
	var e *sol.Error
	if errors.As(err, &e) && (e.Code == "forbidden" || e.Code == "unavailable") {
		return e.Message + " " + retry
	}
	return "The Anchor connection was interrupted. " + retry
}

// Diagnose a refused upgrade separately so refused streams remain silent.
// Older peers may not implement this optional, read-only endpoint.
func exitRefusal(ctx context.Context, ss *session.Session) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://peer"+exitPathHTTP+"/access", nil)
	client := *ss.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if resp, err := client.Do(req); err == nil {
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusConflict:
			return sol.Errorf("forbidden", "This Anchor is not offering internet. Ask its owner to enable the offer.")
		case http.StatusForbidden:
			return sol.Errorf("forbidden", "This device is not approved for internet. Ask the Anchor owner to authorize this device.")
		case http.StatusServiceUnavailable:
			return sol.Errorf("unavailable", "Anchor forwarding is unavailable. Ask its owner to check network setup.")
		}
	}
	return sol.Errorf("forbidden", "Ask the Anchor owner to check the internet offer and this device’s approval.")
}

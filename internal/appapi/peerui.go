package appapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// PeerUIPath prefixes the session endpoint that serves a contact my app's UI (API.md §10:
// http://<app>.<petname>.localhost:<port>/ on their device is proxied to /p/ui/<app>/<path>
// on mine).
const PeerUIPath = "/p/ui/"

// peerUI serves /p/ui/{app}/{path...} to a verified session peer: the request goes to my app's
// UI with the peer as the caller, if I share any of that app's feeds with them (my own devices
// require a separate host decision). /_sol/ is never passed through: the bridge belongs to the origin's own device.
func (s *Server) peerUI(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok {
		sol.WriteError(w, sol.Errorf("forbidden", "not a session peer"))
		return
	}
	appID := r.PathValue("app")
	if !feeds.ValidApp(appID) || p.Relation != session.Self && !s.sharesApp(identity.ID(p.Person), appID) {
		sol.WriteError(w, sol.Errorf("forbidden", "that app is not shared with you"))
		return
	}
	upath := "/" + r.PathValue("path")
	if Reserved(upath) || p.Relation == session.Self && (!SafeLanding(upath) || r.Header.Get("Upgrade") != "" || r.Method == http.MethodConnect) {
		sol.WriteError(w, sol.Errorf("not_found", "no such path"))
		return
	}
	a, ok := s.cfg.Apps.App(appID)
	if p.Relation == session.Self && (!ok || s.cfg.PairedUI == nil || !s.cfg.PairedUI(p, a.Manifest)) {
		sol.WriteError(w, sol.Errorf("forbidden", "app unavailable to this device"))
		return
	}
	if !ok || a.Manifest.UI == "" {
		sol.WriteError(w, sol.Errorf("not_found", "that app has no UI here"))
		return
	}
	if a.Addr == "" {
		sol.WriteError(w, sol.Errorf("unavailable", "app "+appID+" is not running"))
		return
	}
	who := peerCaller(p)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", "app"
			pr.Out.URL.Path, pr.Out.URL.RawPath = upath, ""
			for k := range pr.Out.Header {
				if strings.HasPrefix(http.CanonicalHeaderKey(k), "Sol-") {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			who.set(pr.Out.Header)
		},
		Transport: s.client(a.Addr).Transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			sol.WriteError(w, sol.Errorf("unavailable", "the app is not answering"))
		},
	}
	rp.ServeHTTP(w, r)
}

// Reserved reports whether a request path is under /_sol/, which belongs to the daemon, also
// once an app's router has cleaned it (/x/../_sol/actions, //_sol).
func Reserved(raw string) bool {
	clean := path.Clean("/" + raw)
	return clean == "/_sol" || strings.HasPrefix(clean, "/_sol/")
}

// SafeLanding limits paired navigation to canonical app paths.
func SafeLanding(raw string) bool {
	if !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\%?#\r\n") {
		return false
	}
	clean := path.Clean(raw)
	if clean != raw && clean+"/" != raw {
		return false
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(clean, "/"), "/")
	switch first {
	case "_sol", "admin", "agent", "p":
		return false
	}
	return true
}

// PairedRedirect permits relative links only within the same app origin.
func PairedRedirect(base *url.URL, loc string) bool {
	u, err := url.Parse(loc)
	return err == nil && strings.TrimSpace(loc) == loc && !u.IsAbs() && u.Host == "" && !strings.HasPrefix(loc, "//") && SafeLanding(base.ResolveReference(u).Path)
}

// HealthyUI probes an installed app socket without following redirects.
func (s *Server) HealthyUI(ctx context.Context, id, version string) bool {
	a, ok := s.cfg.Apps.App(id)
	if !ok || a.Addr == "" || a.Manifest.Version != version || !SafeLanding(a.Manifest.UI) {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://app"+a.Manifest.UI, nil)
	if err != nil {
		return false
	}
	s.localCaller().set(req.Header)
	resp, err := s.client(a.Addr).Transport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<20))
	return err == nil && n > 0 && n < 8<<20 && resp.StatusCode == 200
}

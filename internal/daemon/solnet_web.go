package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
)

func websiteDevice(id string) string {
	digest := sha256.Sum256([]byte("solnet-device/v1/" + id))
	return fmt.Sprintf("%x", digest[:8])
}

// Bind the entire origin to one device, service and port. Even after a
// rename, a different service cannot inherit browser storage from this one.
func websiteLabel(id string, s solnetService) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("solnet-web/v1/%s/%s/%d", id, s.Name, s.Port)))
	return websiteDevice(id) + fmt.Sprintf("%x", sum[:20])
}

// siblingWebsite runs behind the existing app origin, Host and CSRF gates.
// Only the daemon user's browser can open it. No arbitrary URL or port is
// accepted and no additional socket listens on the host.
func (d *Daemon) siblingWebsite(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || !siblingBrowserEnabled() || !d.sameUser(r) || port != strconv.Itoa(d.UIPort()) || r.Method == "CONNECT" || r.URL.IsAbs() || strings.HasPrefix(r.URL.Path, "/_sol/") {
		http.NotFound(w, r)
		return
	}
	label := strings.TrimSuffix(strings.TrimPrefix(host, "web."), ".solnet.localhost")
	if len(label) != 56 || host != "web."+label+".solnet.localhost" {
		http.NotFound(w, r)
		return
	}
	sn, _ := d.solnetNow()
	if sn == nil {
		http.NotFound(w, r)
		return
	}
	// Match only offers from a live sibling. Confirm the exact registration
	// with that peer before dialing over the already gated Solnet path.
	for addr, id := range *sn.routes.Load() {
		if !strings.HasPrefix(label, websiteDevice(id)) || !sn.stack.Reachable(id) {
			continue
		}
		ref, err := identity.ParseID(id)
		if err != nil {
			continue
		}
		ss, ok := d.Sessions.Session(ref)
		if !ok || ss.Peer().Relation != session.Self || !ss.Peer().Person.Equal(sn.person) {
			continue
		}
		for _, svc := range d.readDirectory(r.Context(), id).Services {
			if !svc.HTTP || svc.LocalSite != label {
				continue
			}
			sn.proxyWebsite(w, r, addr, id, svc, "")
			return
		}
	}
	http.NotFound(w, r)
}

// Resolve only the device part here. DNS never causes a peer request, and the
// host-only landing page rechecks the live service even after a cached lookup.
func (sn *solnetNet) serviceAlias(host string) (string, string, bool) {
	name, device, ok := strings.Cut(host, ".")
	m := sn.names.Load()
	if !ok || !serviceNameRe.MatchString(name) || strings.HasPrefix(name, "xn--") || m == nil || sn.routes.Load() == nil {
		return "", "", false
	}
	addr, ok := (*m)[device]
	if !ok {
		return "", "", false
	}
	id, ok := sn.route(addr)
	return name, id, ok
}

func (sn *solnetNet) proxyWebsite(w http.ResponseWriter, r *http.Request, addr netip.Addr, id string, svc solnetService, prefix string) {
	d := sn.d
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		if current, ok := sn.route(addr); !ok || current != id || !d.listedSibling(id) {
			return nil, net.ErrClosed
		}
		return sn.stack.Dial(ctx, netip.AddrPortFrom(addr, uint16(svc.Port)))
	}}
	r.Header.Del("Proxy-Authorization")
	if prefix != "" {
		// Do not forward parent-domain cookies, e.g. a session of the
		// device's direct-port UI, into a different registered service.
		cookies := r.Cookies()
		r.Header.Del("Cookie")
		for _, c := range cookies {
			if name, ok := siteCookieName(prefix, c.Name, r.URL.EscapedPath()); ok {
				c.Name = name
				r.AddCookie(c)
			}
		}
	}
	proxy := proxyTo(tr)
	proxy.ModifyResponse = func(resp *http.Response) error {
		cookies := resp.Cookies()
		resp.Header.Del("Set-Cookie")
		for _, c := range cookies {
			if privateCookie(c.Name) {
				continue
			}
			c.Domain = ""
			if prefix != "" {
				// Make sibling Domain cookies unforgeable by using the browser's
				// host-only prefix. Reapply the service path on the way back in.
				c.Name = siteCookieKey(prefix, c, r.URL.EscapedPath())
				c.Path = "/"
			}
			if r.TLS != nil {
				c.Secure = true
			}
			resp.Header.Add("Set-Cookie", c.String())
		}
		return nil
	}
	proxy.ServeHTTP(w, r)
}

func siteCookieKey(prefix string, c *http.Cookie, requestPath string) string {
	path := c.Path
	if !strings.HasPrefix(path, "/") {
		path = "/"
		if i := strings.LastIndexByte(requestPath, '/'); i > 0 {
			path = requestPath[:i]
		}
	}
	return prefix + base64.RawURLEncoding.EncodeToString([]byte(path)) + "." + c.Name
}

func siteCookieName(prefix, key, requestPath string) (string, bool) {
	rest, ok := strings.CutPrefix(key, prefix)
	if !ok {
		return "", false
	}
	enc, name, ok := strings.Cut(rest, ".")
	if !ok || name == "" || privateCookie(name) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	path := string(raw)
	if err != nil || !strings.HasPrefix(path, "/") {
		return "", false
	}
	return name, requestPath == path || strings.HasPrefix(requestPath, strings.TrimSuffix(path, "/")+"/")
}

func privateCookie(name string) bool {
	return name == SessionCookie || name == SignedOutCookie || name == AppCookie || strings.HasPrefix(name, "__Host-home_")
}

func (sn *solnetNet) namedWebsite(w http.ResponseWriter, r *http.Request) {
	name, id, ok := sn.serviceAlias(r.Host)
	addr, found := sn.addrOf(id)
	if !ok || !found || !sn.stack.Reachable(id) || strings.HasPrefix(r.URL.Path, "/_sol/") || r.Header.Get("Upgrade") != "" {
		http.NotFound(w, r)
		return
	}
	for _, svc := range sn.d.readDirectory(r.Context(), id).Services {
		if !svc.HTTP || svc.Name != name || svc.LocalSite != websiteLabel(id, svc) {
			continue
		}
		owner := siteOwner{Device: id, Name: name, Port: svc.Port}
		if !sn.d.reserveSite(r.Host, owner) {
			break
		}
		if !sn.web.covers(r.Host) {
			break
		}
		if r.TLS == nil {
			if r.RequestURI == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, "https://"+r.Host+"/", http.StatusFound)
				return
			}
			break
		}
		prefix := "__Host-sol_site_" + svc.LocalSite + "_"
		sn.proxyWebsite(w, r, addr, id, svc, prefix)
		return
	}
	http.NotFound(w, r)
}

package daemon

import (
	"context"
	"crypto/sha256"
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
			tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				if !d.listedSibling(id) {
					return nil, net.ErrClosed
				}
				return sn.stack.Dial(ctx, netip.AddrPortFrom(addr, uint16(svc.Port)))
			}}
			r.Header.Del("Proxy-Authorization")
			proxy := proxyTo(tr)
			proxy.ModifyResponse = func(resp *http.Response) error {
				cookies := resp.Cookies()
				resp.Header.Del("Set-Cookie")
				for _, c := range cookies {
					if c.Name == AppCookie || c.Name == SessionCookie {
						continue
					}
					c.Domain = ""
					resp.Header.Add("Set-Cookie", c.String())
				}
				return nil
			}
			proxy.ServeHTTP(w, r)
			return
		}
	}
	http.NotFound(w, r)
}

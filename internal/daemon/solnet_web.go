package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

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
		start := time.Now()
		directory := d.readDirectory(r.Context(), id)
		d.log.Debug("solnet website directory", "state", directory.State, "elapsed_ms", time.Since(start).Milliseconds())
		for _, svc := range directory.Services {
			if !svc.HTTP || svc.LocalSite != label {
				continue
			}
			tr := siblingWebsiteTransport(func(ctx context.Context) (net.Conn, error) {
				if !d.listedSibling(id) {
					return nil, net.ErrClosed
				}
				return sn.stack.Dial(ctx, netip.AddrPortFrom(addr, uint16(svc.Port)))
			}, func(elapsed time.Duration, ok bool) {
				d.log.Debug("solnet website dial", "connected", ok, "elapsed_ms", elapsed.Milliseconds())
			})
			r.Header.Del("Proxy-Authorization")
			privateSiteProxy(tr).ServeHTTP(w, r)
			return
		}
	}
	http.NotFound(w, r)
}

// privateSiteProxy forwards to one sibling's shared HTTP service: Sol's own headers and
// cookies never leave (proxyTo), response cookies are scoped to the exact site (a service
// cannot set a cookie for its device's other services), and a timeout says so.
func privateSiteProxy(tr http.RoundTripper) *httputil.ReverseProxy {
	proxy := proxyTo(tr)
	defaultError := proxy.ErrorHandler
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
			http.Error(w, "The private service did not respond in time. Try again from Devices.", http.StatusGatewayTimeout)
			return
		}
		defaultError(w, r, err)
	}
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
	proxy.FlushInterval = -1 // stream server-sent events and progressive pages as they come
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	return proxy
}

// Bound setup and time to the first response headers without limiting
// streamed response bodies or reusing a connection across registrations.
func siblingWebsiteTransport(dial func(context.Context) (net.Conn, error), observe func(time.Duration, bool)) *http.Transport {
	return &http.Transport{
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 15 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			start := time.Now()
			conn, err := dial(ctx)
			observe(time.Since(start), err == nil)
			return conn, err
		},
	}
}

// Resolve only the device part here. DNS never causes a peer request, and the
// host-only landing page rechecks the live service even after a cached lookup.
func (sn *solnetNet) serviceAlias(host string) (string, string, bool) {
	name, device, ok := strings.Cut(host, ".")
	m := sn.names.Load()
	if !ok || !serviceNameRe.MatchString(name) || m == nil || sn.routes.Load() == nil {
		return "", "", false
	}
	addr, ok := (*m)[device]
	if !ok {
		return "", "", false
	}
	id, ok := sn.route(addr)
	return name, id, ok
}

// The host-local front (system mode): port 80 of the resolver address, reachable only from
// this device's own programs through sol0 (solnet/home.go; devices' packets never reach it).
// The resolver answers home.sol and <service>.<device>.sol with that address, so a browser
// opens them without a port:
//   - home.sol redirects its root to the authenticated localhost UI (the admin UI is never
//     served on a .sol origin: see design/SOLNET.md "Home");
//   - <service>.<device>.sol is the sibling's shared HTTP service under its own origin, kept in
//     the address bar. The exact Host picks the service; a Host that is no shared service of a
//     listed device (a DNS rebinding attempt, say) is refused. The sibling's own service gate
//     still decides: its stack accepts only my listed devices, and only on a shared port.

// frontSiteTTL is how long a confirmed registration is reused before asking the sibling again
// (a page load is many requests). Removing a share takes effect at the sibling at once anyway:
// its stack stops forwarding the port.
const frontSiteTTL = 10 * time.Second

// frontSite is a confirmed HTTP registration of a sibling.
type frontSite struct {
	port    int
	expires time.Time
}

// frontSites caches confirmed registrations by device ID and service name.
type frontSites struct {
	mu sync.Mutex
	m  map[string]frontSite
}

// serveFront is solnet.Config.Home: it serves the front until the listener closes (system
// routing off), which also ends its connections.
func (sn *solnetNet) serveFront(ln net.Listener) {
	srv := &http.Server{Handler: http.HandlerFunc(sn.front), ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	_ = srv.Serve(ln)
}

func (sn *solnetNet) front(w http.ResponseWriter, r *http.Request) {
	host := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(r.Host), ":80"), ".")
	if r.Method == http.MethodConnect || r.URL.IsAbs() {
		http.Error(w, "Not a proxy.", http.StatusBadRequest)
		return
	}
	if host == solnetHomeHost {
		sn.frontHome(w, r)
		return
	}
	name, id, ok := sn.serviceAlias(host)
	if !ok || !siblingBrowserEnabled() {
		http.Error(w, "No shared Solnet site has this name.", http.StatusMisdirectedRequest)
		return
	}
	addr, ok := sn.addrOf(id)
	if !ok {
		http.Error(w, "No shared Solnet site has this name.", http.StatusMisdirectedRequest)
		return
	}
	port, state := sn.frontPort(r.Context(), id, name)
	if port == 0 {
		msg := "This device does not share an HTTP service named " + name + "."
		switch state {
		case "offline", "unavailable", "timeout":
			msg = "The device is not reachable over Solnet right now. Try again from Devices."
		}
		http.Error(w, msg, http.StatusNotFound)
		return
	}
	tr := siblingWebsiteTransport(func(ctx context.Context) (net.Conn, error) {
		if !sn.d.listedSibling(id) {
			return nil, net.ErrClosed
		}
		return sn.stack.Dial(ctx, netip.AddrPortFrom(addr, uint16(port)))
	}, func(elapsed time.Duration, ok bool) {
		sn.d.log.Debug("solnet named site dial", "connected", ok, "elapsed_ms", elapsed.Milliseconds())
	})
	privateSiteProxy(tr).ServeHTTP(w, r)
}

// frontHome redirects only a plain root GET or HEAD of http://home.sol/ to the local UI, with
// the same rules as the SOCKS proxy's shortcut (servePrivateLanding).
func (sn *solnetNet) frontHome(w http.ResponseWriter, r *http.Request) {
	o := r.Header.Get("Origin")
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.RequestURI != "/" || r.ContentLength > 0 ||
		len(r.TransferEncoding) != 0 || r.Header.Get("Upgrade") != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" ||
		(o != "" && o != "http://"+solnetHomeHost) || sn.d.UIPort() <= 0 {
		http.Error(w, "Open http://home.sol/ to reach Sol on this device.", http.StatusForbidden)
		return
	}
	w.Header().Set("Location", sn.d.UIURL())
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
}

// frontPort returns the port of the sibling's shared HTTP service called name (0: none), asking
// the sibling unless a recent answer confirmed it, and the directory state when it asked.
func (sn *solnetNet) frontPort(ctx context.Context, id, name string) (int, string) {
	key := id + "/" + name
	sn.sites.mu.Lock()
	if s, ok := sn.sites.m[key]; ok && time.Now().Before(s.expires) {
		sn.sites.mu.Unlock()
		return s.port, "ready"
	}
	sn.sites.mu.Unlock()
	start := time.Now()
	directory := sn.d.readDirectory(ctx, id)
	sn.d.log.Debug("solnet named site directory", "state", directory.State, "elapsed_ms", time.Since(start).Milliseconds())
	for _, svc := range directory.Services {
		if svc.HTTP && svc.Name == name && svc.Port > 0 && svc.Port <= 65535 {
			sn.sites.mu.Lock()
			if sn.sites.m == nil {
				sn.sites.m = map[string]frontSite{}
			}
			if len(sn.sites.m) > 256 {
				clear(sn.sites.m)
			}
			sn.sites.m[key] = frontSite{port: svc.Port, expires: time.Now().Add(frontSiteTTL)}
			sn.sites.mu.Unlock()
			return svc.Port, directory.State
		}
	}
	sn.sites.mu.Lock()
	delete(sn.sites.m, key)
	sn.sites.mu.Unlock()
	return 0, directory.State
}

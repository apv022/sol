package daemon

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/sol/internal/apphost"
	homeui "github.com/apv022/sol/ui/home"
)

const homeOrigin = "https://home.sol"
const homeProbe = "/_sol/home-probe"

type privateWeb struct {
	sn   *solnetNet
	cert *tls.Certificate
	// Public, non-authorizing identifier compared by the two browser requests.
	instance string
}
type homeRequest struct{}

func isHome(r *http.Request) bool { return r.Context().Value(homeRequest{}) == true }
func browserCookieName(r *http.Request, name string) string {
	if isHome(r) {
		return "__Host-home_" + name
	}
	return name
}

// Only an operator-provided TLS keypair may enable a secure Home origin.
// Trust stays with the browser. No CA, trust-store write or certificate exception.
func (sn *solnetNet) newPrivateWeb() *privateWeb {
	if !siblingBrowserEnabled() {
		return nil
	}
	web := &privateWeb{sn: sn, instance: randomHex(24)}
	key := filepath.Join(sn.d.dir, "solnet-web.key")
	st, err := os.Lstat(key)
	if os.IsNotExist(err) {
		return web
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		sn.d.log.Warn("Solnet web TLS requires a private regular key file")
		return web
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(sn.d.dir, "solnet-web.crt"), key)
	if err != nil || pair.Leaf == nil || pair.Leaf.IsCA {
		sn.d.log.Warn("Solnet web TLS key or certificate unavailable")
		return web
	}
	web.cert = &pair
	return web
}

func (web *privateWeb) covers(host string) bool {
	if web == nil || web.cert == nil {
		return false
	}
	leaf := web.cert.Leaf
	now := time.Now()
	return !now.Before(leaf.NotBefore) && now.Before(leaf.NotAfter) && leaf.VerifyHostname(host) == nil
}

func (web *privateWeb) owner(c net.Conn) bool {
	return sameHomeTUNUser(c, web.sn.addr, solnetDNS(web.sn.prefix))
}

// Check the actual accepted kernel tuple before reading any HTTP or TLS
// bytes, then again per request (including reused connections).
type webListener struct {
	net.Listener
	web   *privateWeb
	slots chan struct{}
}

func (ln webListener) Accept() (net.Conn, error) {
	for {
		c, err := ln.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if ln.web.owner(c) {
			select {
			case ln.slots <- struct{}{}:
				return c, nil
			default:
			}
		}
		c.Close()
	}
}
func (web *privateWeb) serve(l net.Listener) { web.listen(l, nil) }
func (web *privateWeb) serveTLS(l net.Listener) {
	web.listen(l, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*web.cert}})
}
func (web *privateWeb) listen(l net.Listener, config *tls.Config) {
	ln := webListener{l, web, make(chan struct{}, 64)}
	l = ln
	if config != nil {
		l = tls.NewListener(l, config)
	}
	srv := http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 32 << 10,
		ConnState: func(c net.Conn, s http.ConnState) {
			if s == http.StateClosed || s == http.StateHijacked {
				<-ln.slots
			}
		},
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, webConn{}, c) },
		Handler:     web}
	// Closing the host stack ends Accept. Do not wait for handlers here:
	// switching Solnet off from a handler may itself be waiting for this stack.
	defer srv.Close()
	_ = srv.Serve(l)
}

type webConn struct{}

func (web *privateWeb) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Context().Value(webConn{}).(net.Conn)
	if c == nil || !web.owner(c) {
		panic(http.ErrAbortHandler)
	}
	d := web.sn.d
	if cur, _ := d.solnetNow(); cur != web.sn || !web.sn.stack.HostAttached() || d.UIPort() < 1 {
		panic(http.ErrAbortHandler)
	}
	if r.Method == http.MethodConnect || r.URL.IsAbs() || !strings.HasPrefix(r.RequestURI, "/") || strings.HasPrefix(r.RequestURI, "//") ||
		len(r.Header.Values("Origin")) > 1 || len(r.Header.Values("Sec-Fetch-Site")) > 1 ||
		r.TLS != nil && (r.TLS.ServerName != r.Host || !web.covers(r.Host)) {
		http.Error(w, "invalid private request", http.StatusMisdirectedRequest)
		return
	}
	apphost.SecurityHeaders(w.Header())
	if r.Host != solnetHomeHost {
		// A cached worker must not answer after a grant or registration is gone.
		if r.Header.Get("Service-Worker") == "script" || r.Header.Get("Sec-Fetch-Dest") == "serviceworker" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", apphost.CSP+"; worker-src 'none'")
		w.Header().Set("Origin-Agent-Cluster", "?1")
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		origin := scheme + r.Host
		if !apphost.FetchAllowed(r, origin) || r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("Origin") != origin {
			http.Error(w, "cross-origin website request", http.StatusForbidden)
			return
		}
		if app, id, ok := web.sn.appAlias(r.Host); ok {
			if r.TLS == nil || !d.currentHostedSite(r.Context(), r.Host, id, app) {
				http.NotFound(w, r)
				return
			}
			d.pairedUIFor(w, r, app, id)
			return
		}
		web.sn.namedWebsite(w, r)
		return
	}
	if r.TLS == nil {
		if r.RequestURI != "/" || r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		if web.covers(solnetHomeHost) {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, homeOrigin+"/", http.StatusFound)
			return
		}
		homeRecovery(w, d.UIURL())
		return
	}
	web.home(w, r)
}

// No admin authority is derived from HTTP headers. This handler is reachable
// only after checking the TUN connection, TLS name and exact Host.
func (web *privateWeb) home(w http.ResponseWriter, r *http.Request) {
	d := web.sn.d
	if r.RequestURI == homeProbe && r.Method == http.MethodGet && r.Header.Get("Origin") == strings.TrimSuffix(d.UIURL(), "/") && r.Header.Get("Cookie") == "" && r.Header.Get("Authorization") == "" {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, web.instance)
		return
	}
	if r.URL.Path == "/login" || r.URL.Path == "/_sol/open" || r.URL.Path == homeProbe || r.URL.Path == "/admin/v1/reset" || r.Header.Get("Authorization") != "" || r.Header.Get("Upgrade") != "" {
		http.NotFound(w, r)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), homeRequest{}, true))
	if !sameUIOrigin(r) || !apphost.FetchAllowed(r, homeOrigin) {
		// A cross-site landing must not mint a new session or clear a Strict
		// signed-out marker omitted by the browser. Serve just the shell.
		if r.Method == http.MethodGet && r.RequestURI == "/" && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document" {
			serveHomeShell(w, "")
			return
		}
		http.Error(w, "cross-origin Home request", http.StatusForbidden)
		return
	}
	d.Host.ServeRoot(w, r)
}

func homeRecovery(w http.ResponseWriter, local string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	writeRecovery(w, local)
}
func writeRecovery(w io.Writer, local string) {
	fmt.Fprintf(w, `<!doctype html><title>Sol Home</title><h1>Sol Home</h1><p>Secure Home is unavailable here.</p><a href="%s?local=1">Open Sol on this computer</a>`, local)
}

// preferHome is only a hint on a direct human navigation. Never authorize
// using the hint, pass user URL state, or leave loopback based on OS DNS alone.
func (d *Daemon) preferHome(w http.ResponseWriter, r *http.Request) bool {
	if isHome(r) || r.Method != "GET" || r.Host != strings.TrimSuffix(strings.TrimPrefix(d.UIURL(), "http://"), "/") || r.RequestURI != "/" ||
		r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document" || r.Header.Get("Sec-Fetch-Site") != "none" ||
		r.Header.Get("Sec-Fetch-User") != "?1" || r.Header.Get("Origin") != "" || r.Header.Get("Purpose") != "" || r.Header.Get("Sec-Purpose") != "" || !d.sameUser(r) {
		return false
	}
	if _, err := r.Cookie(SignedOutCookie); err == nil {
		return false
	}
	sn, _ := d.solnetNow()
	if sn == nil || !sn.web.covers(solnetHomeHost) || !sn.stack.HostAttached() {
		return false
	}
	sn.mu.Lock()
	ready := sn.sys.resolver == "systemd-resolved"
	sn.mu.Unlock()
	if !ready {
		return false
	}
	w.Header().Set("Content-Security-Policy", apphost.CSP+"; connect-src 'self' "+homeOrigin)
	serveHomeShell(w, sn.web.instance)
	return true
}

func serveHomeShell(w http.ResponseWriter, instance string) {
	b, err := fs.ReadFile(homeui.FS, "index.html")
	if err != nil {
		http.Error(w, "missing shell", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if instance != "" {
		io.WriteString(w, strings.Replace(string(b), "<head>", `<head><meta name="sol-home" content="`+instance+`">`, 1))
		return
	}
	w.Write(b)
}

// Validate a direct bookmark as strictly as a launch from the directory.
// Recheck before serving even shared assets from the named app origin.
func (d *Daemon) currentHostedSite(ctx context.Context, host, id, app string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := d.queryPairedApps(ctx, id, nil, true)
	if err != nil {
		return false
	}
	rows, ok := result.([]hostedApp)
	if !ok {
		return false
	}
	for _, row := range rows {
		if row.ID == app && row.Running {
			return d.reserveSite(host, siteOwner{Device: id, Name: app})
		}
	}
	return false
}

// Package gateway confines public HTTPS and local overlay ingress to a single, explicitly
// granted HTTP service. The home device enforces the same policy as the edge.
package gateway

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Policy is a complete grant. Prefix covers a subtree on segment boundaries.
type Policy struct {
	Domain string `json:"domain"`
	Prefix string `json:"prefix"`
	Mode   string `json:"mode"`
}

var label = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var subtree = regexp.MustCompile("^/[-_a-zA-Z0-9./~]*$")

func domainOK(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	labels := strings.Split(name, ".")
	for _, l := range labels {
		if !label.MatchString(l) {
			return false
		}
	}
	last := labels[len(labels)-1]
	return last != "localhost" && last != "local" && last != "sol" && last != "onion" && strings.ContainsAny(last, "abcdefghijklmnopqrstuvwxyz")
}

// Validate rejects wildcards, ambiguous namespaces and implicit permissions.
func (p Policy) Validate() error {
	if !domainOK(p.Domain) {
		return errors.New("use one lowercase public DNS name")
	}
	return p.ValidateRoute()
}

// ValidateRoute checks the prefix and access mode only. Callers must validate
// the hostname against the rules of the selected transport separately.
func (p Policy) ValidateRoute() error {
	if len(p.Prefix) > 1024 || !subtree.MatchString(p.Prefix) || path.Clean(p.Prefix) != p.Prefix {
		return errors.New("use / or a path such as /team without a trailing slash")
	}
	if p.Mode != "read" && p.Mode != "full" {
		return errors.New("choose read or full access")
	}
	return nil
}

func (p Policy) target(u *url.URL) bool {
	s := u.Path
	if len(s) > 8192 || !utf8.ValidString(s) || !strings.HasPrefix(s, "/") || strings.ContainsAny(s, "%\\;#?") || strings.Contains(s, "//") {
		return false
	}
	for _, c := range s {
		if c < 32 || c == 127 {
			return false
		}
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	// Reject escaped separators and dots even if a second parser would
	// normalize them differently. Never rewrite a path to make it match.
	escaped := strings.ToLower(u.EscapedPath())
	if strings.Contains(escaped, "%2f") || strings.Contains(escaped, "%2e") {
		return false
	}
	return p.Prefix == "/" || s == p.Prefix || strings.HasPrefix(s, p.Prefix+"/")
}

func (p Policy) authority(r *http.Request, edge bool) bool {
	if r.Host != p.Domain {
		h, port, err := net.SplitHostPort(r.Host)
		n, e := strconv.Atoi(port)
		if err != nil || e != nil || h != p.Domain || n < 1 || n > 65535 || port != strconv.Itoa(n) {
			return false
		}
		if edge {
			if a, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && n != a.Port {
				return false
			}
		}
	}
	return !edge || r.TLS != nil && strings.EqualFold(r.TLS.ServerName, p.Domain)
}

func (p Policy) allowed(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" || r.Header.Get("Service-Worker") != "" || r.Header.Get("Sec-Fetch-Dest") == "serviceworker" {
		return false
	}
	u := r.URL
	switch r.Method {
	case "GET", "HEAD":
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			return false
		}
	case "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return false
	}
	if p.Mode == "full" {
		return true
	}
	if r.Method == "POST" {
		return strings.HasSuffix(u.Path, "/git-upload-pack") && u.RawQuery == "" && len(r.Header.Values("Content-Type")) == 1 && r.Header.Get("Content-Type") == "application/x-git-upload-pack-request"
	}
	if r.Method != "GET" && r.Method != "HEAD" || strings.HasSuffix(u.Path, "/git-receive-pack") {
		return false
	}
	if strings.HasSuffix(u.Path, "/info/refs") {
		return u.RawQuery == "" || u.RawQuery == "service=git-upload-pack"
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for k := range q {
		switch strings.ToLower(k) {
		case "_method", "method", "http_method_override", "x-http-method-override":
			return false
		}
	}
	return true
}

func copyFields(dst, src http.Header, fields string) {
	for _, name := range strings.Fields(fields) {
		if v := src.Values(name); len(v) > 0 {
			dst[http.CanonicalHeaderKey(name)] = append([]string(nil), v...)
		}
	}
}

func solCookie(name string) bool {
	name = strings.TrimPrefix(strings.ToLower(name), "__host-home_")
	return name == "sol_session" || name == "sol_app"
}

// Wrap checks every request, including those initiated by the gateway itself.
// The edge requires HTTPS with matching SNI. The origin expects authenticated
// transport and checks the actual request again without relying on edge trust.
func (p Policy) Wrap(next http.Handler, edge bool) http.Handler {
	valid := p.Validate() == nil
	forward := p.forward(next, "https")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !valid || !p.authority(r, edge) {
			http.Error(w, "unknown host", 421)
			return
		}
		forward.ServeHTTP(w, r)
	})
}

// forward runs only after checking the listener-specific authority. Never
// derive scheme from a client header, URL or an upstream response.
func (p Policy) forward(next http.Handler, scheme string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := r.URL
		if u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil || u.Fragment != "" || !p.target(u) || len(r.Trailer) != 0 || len(r.Header.Values("Authorization")) > 1 {
			http.Error(w, "invalid target", 400)
			return
		}
		if !p.allowed(r) {
			http.Error(w, "denied by route policy", 403)
			return
		}
		if r.ContentLength > maxBody {
			http.Error(w, "request too large", 413)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), maxStream)
		defer cancel()
		out := r.Clone(ctx)
		out.Header = make(http.Header)
		// An allowlist avoids trusting app-specific identity, proxy, routing and
		// method-override headers. The user agent keeps its own application login.
		copyFields(out.Header, r.Header, "Accept Accept-Encoding Accept-Language Authorization Cache-Control Content-Encoding Content-Language Content-Type Content-Range Git-Protocol If-Match If-Modified-Since If-None-Match If-Range If-Unmodified-Since Origin Pragma Range Referer Sec-Fetch-Dest Sec-Fetch-Mode Sec-Fetch-Site Sec-Fetch-User User-Agent X-Csrf-Token X-Xsrf-Token X-Requested-With")
		var cookies strings.Builder
		for _, cookie := range r.Cookies() {
			if solCookie(cookie.Name) || scheme == "http" && consoleReserved(cookie.Name) {
				continue
			}
			if cookies.Len() > 0 {
				cookies.WriteString("; ")
			}
			cookies.WriteString(cookie.String())
		}
		if cookies.Len() > 0 {
			out.Header.Set("Cookie", cookies.String())
		}
		if scheme == "http" {
			out.Header.Del("Referer")
		}
		out.Header.Set("X-Forwarded-Proto", scheme)
		out.Header.Set("X-Forwarded-Host", r.Host)
		out.RemoteAddr = ""
		out.Trailer = nil
		if r.Body != nil && r.Body != http.NoBody {
			out.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		safe := &response{dst: w, header: make(http.Header), request: out, policy: p, scheme: scheme}
		next.ServeHTTP(safe, out)
		if !safe.sent {
			safe.WriteHeader(200)
		}
	})
}

type response struct {
	dst           http.ResponseWriter
	header        http.Header
	request       *http.Request
	policy        Policy
	scheme        string
	sent, blocked bool
}

func (w *response) Header() http.Header { return w.header }

func (w *response) WriteHeader(status int) {
	if w.sent || status < 200 {
		return
	}
	w.sent = true
	h := w.dst.Header()
	h.Set("Referrer-Policy", "no-referrer")
	if loc := w.header.Get("Location"); loc != "" {
		r := w.request
		base := &url.URL{Scheme: w.scheme, Host: r.Host, Path: r.URL.Path}
		u, err := url.Parse(loc)
		if len(w.header.Values("Location")) != 1 || err != nil || strings.ContainsAny(loc, "\\\r\n\t") || strings.TrimSpace(loc) != loc || strings.HasPrefix(loc, "//") || !w.safeLocation(base, u) {
			w.blocked = true
			http.Error(w.dst, "invalid upstream redirect", 502)
			return
		}
		h.Set("Location", loc)
	}
	// Do not disclose the upstream address in routing, diagnostic, preconnect
	// or alternate-service headers. Bodies remain the application's responsibility.
	copyFields(h, w.header, "Accept-Ranges Allow Cache-Control Content-Disposition Content-Encoding Content-Language Content-Length Content-Range Content-Type ETag Expires Last-Modified Retry-After Vary WWW-Authenticate X-Content-Type-Options X-Frame-Options Content-Security-Policy Permissions-Policy Cross-Origin-Opener-Policy Cross-Origin-Resource-Policy Cross-Origin-Embedder-Policy")
	for _, v := range w.header.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(v)
		if err == nil && !solCookie(c.Name) && (c.Domain == "" || c.Domain == w.policy.Domain) {
			if w.scheme == "https" {
				c.Secure = true
			} else if consoleReserved(c.Name) {
				continue
			}
			c.Domain = ""
			http.SetCookie(w.dst, c)
		}
	}
	w.dst.WriteHeader(status)
}
func (w *response) safeLocation(base, u *url.URL) bool {
	if u.User != nil || u.Opaque != "" || u.Scheme != "" && u.Host == "" {
		return false
	}
	resolved := base.ResolveReference(u)
	return resolved.Scheme == base.Scheme && resolved.Host == base.Host && w.policy.target(resolved)
}
func (w *response) Write(b []byte) (int, error) {
	w.WriteHeader(200)
	if w.blocked {
		// Do not abort the caller's response after issuing a safe 502.
		return len(b), nil
	}
	return w.dst.Write(b)
}
func (w *response) Flush() {
	w.WriteHeader(200)
	_ = http.NewResponseController(w.dst).Flush()
}

// Origin forwards to exactly one registered loopback TCP port, never to a
// destination from the client or environment. The service retains its Host.
func Origin(port int) http.Handler {
	return origin(port, "https")
}

func origin(port int, scheme string) http.Handler {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	return &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = addr
			p.Out.Host = p.In.Host
			p.Out.Header.Set("X-Forwarded-Proto", scheme)
			p.Out.Header.Set("X-Forwarded-Host", p.In.Host)
		},
		Transport: &http.Transport{
			DialContext:       (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			DisableKeepAlives: true, DisableCompression: true,
			MaxResponseHeaderBytes: maxHeader, ResponseHeaderTimeout: 2 * time.Minute,
		},
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "service unavailable", 502)
		},
	}
}

package gateway

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// The hosting layer verifies the configured address and owns authentication,
// listener permissions and connection limits. Never perform a DNS lookup here.
var overlayHost = regexp.MustCompile(`^([a-z2-7]{56}\.onion|[a-z2-7]{52}\.b32\.i2p)$`)
var solBearer = regexp.MustCompile(`(?i)(^|,)[ \t]*bearer[ \t]+[a-f0-9]{64}([ \t,]|$)`)

func consoleReserved(name string) bool {
	name = strings.ToLower(name)
	return name == "sol_signed_out" || strings.HasPrefix(name, "__host-home_")
}

// ConsoleHandler serves HTTP from a trusted local overlay adapter's Unix
// socket. The caller must authorize access before serving a request. The
// upstream port is fixed at construction and never comes from the request.
func ConsoleHandler(p Policy, port int) http.Handler {
	if port < 1 || port > 65535 || !overlayHost.MatchString(p.Domain) || p.ValidateRoute() != nil {
		return http.NotFoundHandler()
	}
	forward := p.forward(origin(port, "http"), "http")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil || r.Host != p.Domain && r.Host != p.Domain+":80" {
			http.Error(w, "unknown host", http.StatusMisdirectedRequest)
			return
		}
		if !p.consoleRequest(r) {
			http.Error(w, "denied by route policy", http.StatusForbidden)
			return
		}
		forward.ServeHTTP(w, r)
	})
}

func (p Policy) consoleRequest(r *http.Request) bool {
	if r.URL == nil || r.RequestURI != "" && r.RequestURI != r.URL.RequestURI() || r.URL.RawPath != "" && r.URL.RawPath != r.URL.EscapedPath() {
		return false
	}
	h := r.Header
	for _, name := range []string{"Origin", "Sec-Fetch-Site", "Sec-Fetch-Dest", "Content-Type", "Content-Length", "Authorization"} {
		if len(h.Values(name)) > 1 {
			return false
		}
	}
	if len(h.Values("Origin")) != 0 && h.Get("Origin") != "http://"+p.Domain && h.Get("Origin") != "http://"+p.Domain+":80" {
		return false
	}
	switch h.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	// The console access credential is consumed by the caller. Reserve the
	// Sol API's 32-byte hex bearer format, even if supplied as an app login.
	auth := strings.TrimSpace(h.Get("Authorization"))
	if solBearer.MatchString(auth) || strings.HasPrefix(strings.ToLower(auth), "sol ") || strings.EqualFold(h.Get("Sec-Fetch-Dest"), "serviceworker") {
		return false
	}
	for _, name := range []string{"Upgrade", "Service-Worker", "Trailer", "Transfer-Encoding", "X-HTTP-Method-Override", "X-HTTP-Method", "X-Method-Override"} {
		if len(h.Values(name)) != 0 {
			return false
		}
	}
	if len(r.TransferEncoding) > 0 && (len(r.TransferEncoding) != 1 || r.TransferEncoding[0] != "chunked" || r.ContentLength != -1 || len(h.Values("Content-Length")) != 0) {
		return false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	for key := range q {
		name, _, _ := strings.Cut(strings.ToLower(key), "[")
		switch strings.ReplaceAll(name, "-", "_") {
		case "method", "_method", "http_method_override", "x_http_method_override", "x_method_override":
			return false
		}
	}
	return true
}

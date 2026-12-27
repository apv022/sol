package gateway

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var onion = strings.Repeat("a", 56) + ".onion"
var i2p = strings.Repeat("b", 51) + "a.b32.i2p"

func TestConsoleBoundary(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	port := backend.Listener.Addr().(*net.TCPAddr).Port
	p := Policy{onion, "/team", "read"}
	serve := func(h http.Handler, r *http.Request, ok bool) {
		t.Helper()
		w := httptest.NewRecorder()
		before := calls.Load()
		h.ServeHTTP(w, r)
		if ok && (w.Code != 204 || calls.Load() != before+1) || !ok && (w.Code < 400 || calls.Load() != before) {
			t.Errorf("unexpected status %d, forwarded=%t", w.Code, calls.Load() != before)
		}
	}
	for _, bad := range []Policy{{"code.example.test", "/team", "full"}, {"x.onion", "/team", "full"}, {i2p + ".example", "/team", "full"}, {onion + ":80", "/team", "full"}, {onion, "/team/..", "full"}, {onion, "/team/", "full"}, {onion, "/team", ""}} {
		r := httptest.NewRequest("GET", "/team", nil)
		r.Host = bad.Domain
		serve(ConsoleHandler(bad, port), r, false)
	}
	for _, n := range []int{-1, 0, 65536} {
		r := httptest.NewRequest("GET", "/team", nil)
		r.Host = onion
		serve(ConsoleHandler(p, n), r, false)
	}
	h := ConsoleHandler(p, port)
	for _, host := range []string{"", onion + ".", onion + ":443", onion + ":080", onion + ":8080", onion + "@localhost", strings.ToUpper(onion), i2p, "127.0.0.1"} {
		r := httptest.NewRequest("GET", "/team", nil)
		r.Host = host
		serve(h, r, false)
	}
	for _, s := range []string{"//localhost/team", "http://127.0.0.1/team", "/team2", "/team/..", "/team/%2e./private", "/team/.%252e/private", "/team/%2f", "/team/%5C", "/team/a?_method=DELETE", "/team?%4dethod%5b%5d=PUT", "/team?X-HTTP-Method-Override=DELETE", "/team/git-receive-pack", "/team/info/refs?service=git-receive-pack"} {
		r := httptest.NewRequest("GET", s, nil)
		r.Host = onion
		serve(h, r, false)
	}
	for _, method := range []string{"TRACE", "CONNECT", "post", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		r := httptest.NewRequest(method, "/team", nil)
		r.Host = onion
		serve(h, r, false)
	}
	for _, mode := range []string{"read", "full"} {
		handler := ConsoleHandler(Policy{onion, "/team", mode}, port)
		for name, mutate := range map[string]func(*http.Request){
			"tls":           func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
			"override":      func(r *http.Request) { r.Header.Set("X-HTTP-Method-Override", "DELETE") },
			"origin":        func(r *http.Request) { r.Header.Set("Origin", "http://"+i2p) },
			"mixed":         func(r *http.Request) { r.Header["Origin"] = []string{"http://" + onion, "null"} },
			"fetch":         func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
			"worker":        func(r *http.Request) { r.Header.Set("Service-Worker", "script") },
			"auth":          func(r *http.Request) { r.Header["Authorization"] = []string{"Basic a", "Basic b"} },
			"token":         func(r *http.Request) { r.Header.Set("Authorization", "bEaReR "+strings.Repeat("0a", 32)) },
			"combined auth": func(r *http.Request) { r.Header.Set("Authorization", "Basic x, Bearer "+strings.Repeat("a", 64)) },
			"ambiguous":     func(r *http.Request) { r.Header.Add("Content-Type", "text/plain") },
			"upgrade":       func(r *http.Request) { r.Header.Set("Upgrade", "websocket") },
			"trailer":       func(r *http.Request) { r.Trailer = http.Header{"Cookie": []string{"app=a"}} },
			"framing":       func(r *http.Request) { r.TransferEncoding = []string{"chunked"} },
			"size":          func(r *http.Request) { r.ContentLength = maxBody + 1 },
		} {
			t.Run(mode+"/"+name, func(t *testing.T) {
				r := httptest.NewRequest("POST", "/team/git-upload-pack", strings.NewReader("sample"))
				r.Host = onion
				r.Header.Set("Content-Type", "application/x-git-upload-pack-request")
				serve(handler, r, true)
				mutate(r)
				serve(handler, r, false)
			})
		}
	}
}

func TestConsoleHeaders(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("used proxy") }))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	for _, host := range []string{onion, i2p} {
		auth := "Bearer application-access"
		if host == onion {
			auth = "Basic dGVzdDp0ZXN0"
		}
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host+":80" || r.Header.Get("X-Forwarded-Proto") != "http" || r.Header.Get("X-Forwarded-Host") != r.Host || r.Header.Get("Authorization") != auth || r.Header.Get("Cookie") != "app=ok" || r.Header.Get("Origin") != "http://"+host || r.RequestURI != "/team/login?x=1" {
				t.Error("incorrect application request")
			}
			for _, values := range r.Header {
				if strings.Contains(strings.Join(values, " "), "forged") {
					t.Error("client credential or proxy metadata leaked")
				}
			}
			for _, k := range []string{"Server", "X-Sol-Access", "Forwarded", "Link", "Refresh", "Alt-Svc", "X-Accel-Redirect"} {
				w.Header().Set(k, "private")
			}
			for _, c := range []string{"app=session; HttpOnly; Path=/team", "strict=ok; Secure", "sol_app=private", "__Host-home_other=private", "sol_signed_out=private", "domain=private; Domain=localhost"} {
				w.Header().Add("Set-Cookie", c)
			}
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(401)
		}))
		defer backend.Close()
		h := ConsoleHandler(Policy{host, "/team", "full"}, backend.Listener.Addr().(*net.TCPAddr).Port)
		r := httptest.NewRequest("POST", "/team/login?x=1", strings.NewReader("sample"))
		r.Host = host + ":80"
		for _, k := range []string{"Proxy-Authorization", "X-Sol-Access", "Sol-Token", "X-Sol-User", "Referer", "Forwarded", "X-Forwarded-For", "X-Real-IP", "X-Remote-User", "X-Original-Url", "X-Forwarded-Host", "X-Forwarded-Proto"} {
			r.Header.Set(k, "forged")
		}
		r.Header.Set("Authorization", auth)
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("Cookie", "sol_session=forged; sol_app=forged; __Host-home_other=forged; sol_signed_out=forged; app=ok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		cookies := w.Result().Cookies()
		if w.Code != 401 || len(cookies) != 2 || cookies[0].Secure || !cookies[0].HttpOnly || !cookies[1].Secure || w.Header().Get("WWW-Authenticate") != "Basic" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("application response changed")
		}
		for _, v := range w.Header() {
			if strings.Contains(strings.Join(v, " "), "private") {
				t.Error("response leaked metadata")
			}
		}
	}
}

func TestConsoleRedirects(t *testing.T) {
	for loc, allowed := range map[string]bool{"child": true, "/team/path": true, "http://" + onion + "/team/": true, "//localhost/team": false, "http://127.0.0.1/team": false, "/admin": false, "/team/%2f": false, "/team/%2e%2e/admin": false, "https://" + onion + "/team": false, "http://" + onion + ":8080/team": false, "http://user@" + onion + "/team": false} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", loc)
			w.WriteHeader(302)
			io.WriteString(w, "private response body")
		}))
		h := ConsoleHandler(Policy{onion, "/team", "read"}, backend.Listener.Addr().(*net.TCPAddr).Port)
		r := httptest.NewRequest("GET", "/team/page", nil)
		r.Host = onion
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		backend.Close()
		if allowed && (w.Code != 302 || w.Header().Get("Location") != loc) || !allowed && (w.Code != 502 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "private response body")) {
			t.Errorf("unsafe redirect handling for %q", loc)
		}
	}
}

func TestConsoleUnixHTTP(t *testing.T) {
	if testing.Short() {
		t.Skip("local socket round trip")
	}
	// Use a real Unix HTTP adapter so Go performs the same Host and body
	// parsing as the caller's listener. Only the service uses TCP loopback.
	ln, err := net.Listen("unix", t.TempDir()+"/c")
	if err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != onion || r.Method != "POST" || r.Header.Get("X-Sol-Access") != "" || r.RequestURI != "/repo/git-upload-pack" {
			t.Error("incorrect Unix ingress request")
		}
		b, err := io.ReadAll(r.Body)
		if err != nil || string(b) != "0000" {
			t.Error("body not delivered")
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
		_, _ = io.WriteString(w, "0000")
	}))
	defer backend.Close()
	server := &http.Server{Handler: ConsoleHandler(Policy{onion, "/repo", "read"}, backend.Listener.Addr().(*net.TCPAddr).Port), DisableGeneralOptionsHandler: true}
	go server.Serve(ln)
	defer server.Close()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", ln.Addr().String())
	}}}
	r, _ := http.NewRequest("POST", "http://"+onion+"/repo/git-upload-pack", io.NopCloser(strings.NewReader("0000")))
	r.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	r.Header.Set("X-Sol-Access", "synthetic")
	res, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || string(data) != "0000" {
		t.Fatal("chunked HTTP failed")
	}
}

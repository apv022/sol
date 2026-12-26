package gateway

import (
	"bytes"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var read = Policy{"code.example.test", "/team", "read"}

func TestPolicy(t *testing.T) {
	for _, domain := range []string{"", "*", "localhost", "a.localhost", "foo.sol", "1.2.3.4", "invalid.", "*.example.org", "user@example.com", "host:443", "file:///etc/passwd", "bad..test", strings.Repeat("x", 64) + ".com"} {
		if (Policy{domain, "/", "read"}).Validate() == nil {
			t.Errorf("accepted domain %q", domain)
		}
	}
	for _, p := range []string{"", "..", "/../", "/x/", "/x/*", "/a//b", "/x/../y", "//example.com", "/a?b", "/a%2fb", "/a#b"} {
		if (Policy{read.Domain, p, "read"}).Validate() == nil {
			t.Errorf("accepted prefix %q", p)
		}
	}
	if (Policy{read.Domain, "/", ""}).Validate() == nil {
		t.Fatal("implicit mode")
	}
	for _, test := range []struct {
		method, path, header string
		ok                   bool
	}{
		{"GET", "/team", "", true}, {"HEAD", "/team/", "", true}, {"GET", "/team/sample%20repo", "", true},
		{"GET", "/team/private?a=b", "", true}, {"GET", "/teams", "", false}, {"GET", "/team/../admin", "", false},
		{"GET", "/team/%2E./admin", "", false}, {"GET", "/team/%252e%252e/admin", "", false},
		{"GET", "/team/%2fadmin", "", false}, {"GET", "/team/%5cadmin", "", false}, {"GET", "/team/%00admin", "", false},
		{"GET", "/team//x", "", false}, {"GET", "/team/..;/admin", "", false}, {"GET", "/team/a?_method=POST", "", false},
		{"GET", "http://169.254.169.254/team", "", false}, {"GET", "https://code.example.test/team", "", false},
		{"GET", "/team/a", "Upgrade", false}, {"GET", "/team/a", "Service-Worker", false},
		{"POST", "/team/action", "", false}, {"PUT", "/team/a", "", false}, {"DELETE", "/team/a", "", false},
		{"GET", "/team/repo/info/refs?service=git-upload-pack", "", true}, {"GET", "/team/repo/info/refs?service=git-receive-pack", "", false},
		{"POST", "/team/repo/git-upload-pack", "Content-Type", true}, {"POST", "/team/repo/git-upload-pack", "", false},
		{"POST", "/team/repo/git-receive-pack", "Content-Type", false},
		{"GET", "/team/repo/git-receive-pack", "", false},
	} {
		for _, edge := range []bool{true, false} {
			req := httptest.NewRequest(test.method, test.path, nil)
			req.Host = read.Domain
			req.TLS = &tls.ConnectionState{ServerName: read.Domain}
			if test.header != "" {
				req.Header.Set(test.header, "application/x-git-upload-pack-request")
			}
			w := httptest.NewRecorder()
			called := false
			read.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }), edge).ServeHTTP(w, req)
			if called != test.ok {
				t.Errorf("edge=%t %+v => %d", edge, test, w.Code)
			}
		}
	}
}

func TestFullBoundary(t *testing.T) {
	full := Policy{read.Domain, "/", "full"}
	for _, kind := range []string{"host", "port", "sni", "plain", "connect", "trace", "trailer", "upgrade", "length", "duplicate auth"} {
		req := httptest.NewRequest("POST", "/team", nil)
		req.Host = read.Domain
		req.TLS = &tls.ConnectionState{ServerName: read.Domain}
		switch kind {
		case "host":
			req.Host = "private.test"
		case "port":
			req.Host += ":password"
		case "sni":
			req.TLS.ServerName = "private.test"
		case "plain":
			req.TLS = nil
		case "connect":
			req.Method = "CONNECT"
		case "trace":
			req.Method = "TRACE"
		case "trailer":
			req.Trailer = http.Header{"Authorization": {"a"}}
		case "upgrade":
			req.Header.Set("Upgrade", "websocket")
		case "length":
			req.ContentLength = maxBody + 1
		case "duplicate auth":
			req.Header["Authorization"] = []string{"a", "b"}
		}
		w := httptest.NewRecorder()
		full.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatalf("accepted %s", kind) }), true).ServeHTTP(w, req)
		if w.Code < 400 {
			t.Fatalf("accepted %s", kind)
		}
	}
}

func TestHeaders(t *testing.T) {
	h := read.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic test" || r.Header.Get("Cookie") != "app=ok" || r.Header.Get("X-Forwarded-Host") != read.Domain || r.Header.Get("X-Forwarded-Proto") != "https" {
			t.Error("login or trusted host lost")
		}
		for _, v := range r.Header {
			if strings.Contains(strings.Join(v, " "), "spoof") {
				t.Fatal("spoofed request field")
			}
		}
		w.Header().Set("Server", "localhost:9000")
		w.Header().Set("X-Backend-IP", "127.0.0.1")
		w.Header().Set("Link", "<http://127.0.0.1>; rel=preconnect")
		w.Header().Set("WWW-Authenticate", "Basic")
		w.Header().Add("Set-Cookie", "app=ok; HttpOnly; Path=/")
		w.Header().Add("Set-Cookie", "sol_app=spoof")
		w.Header().Add("Set-Cookie", "other=bad; Domain=.example.test")
		w.WriteHeader(401)
	}), false)
	r := httptest.NewRequest("GET", "/team", nil)
	r.Host = read.Domain
	for _, name := range []string{"X-Remote-User", "X-HTTP-Method-Override", "X_Forwarded_For", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-IP", "Forwarded", "X-Original-URL", "Sol-Token", "X-Sol-User", "Proxy-Authorization", "Connection", "X-Auth-Request-User"} {
		r.Header.Set(name, "spoof")
	}
	r.Header.Set("Authorization", "Basic test")
	r.Header.Set("Cookie", "app=ok; sol_session=spoof; sol_app=spoof; __Host-home_sol_session=spoof; __Host-home_sol_app=spoof")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	res := w.Result()
	if res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") != "Basic" || res.Header.Get("Link") != "" || res.Header.Get("Server") != "" || res.Header.Get("X-Backend-IP") != "" || len(res.Cookies()) != 1 || !res.Cookies()[0].Secure || !res.Cookies()[0].HttpOnly {
		t.Fatal("response headers")
	}
}

func TestRedirect(t *testing.T) {
	for loc, ok := range map[string]bool{"/team/next": true, "child": true, "https://code.example.test/team/path": true, "//192.0.2.1/path": false, "http://localhost:8080": false, "https://10.0.0.3/team": false, "/team/../../admin": false, "/team/\\evil": false, " https://user@host": false, "/team/%2f": false, "/other": false} {
		h := read.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", loc)
			w.WriteHeader(302)
			_, _ = io.WriteString(w, "content")
		}), false)
		r := httptest.NewRequest("GET", "/team/page", nil)
		r.Host = read.Domain
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if ok && (w.Code != 302 || w.Header().Get("Location") != loc) || !ok && (w.Code != 502 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "content")) {
			t.Errorf("location %q => %d", loc, w.Code)
		}
	}
}

func TestStream(t *testing.T) {
	resume := make(chan struct{})
	data := bytes.Repeat([]byte("streaming"), 1<<19)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != read.Domain || r.Header.Get("X-Forwarded-Proto") != "https" || r.Header.Get("X-Forwarded-For") != "" {
			t.Error("wrong host or proxy headers")
		}
		b, _ := io.ReadAll(r.Body)
		if !bytes.Equal(b, data) {
			t.Error("short request")
		}
		_, _ = w.Write(data[:7])
		w.(http.Flusher).Flush()
		select {
		case <-resume:
		case <-time.After(10 * time.Second):
			t.Error("response buffered")
		}
		_, _ = w.Write(data[7:])
	}))
	defer backend.Close()
	p := Policy{read.Domain, "/team", "full"}
	client, base := edgeServer(t, p, backend)
	req, _ := http.NewRequest("POST", base+"/team/upload", bytes.NewReader(data))
	req.Host = read.Domain
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var first [7]byte
	_, err = io.ReadFull(res.Body, first[:])
	close(resume)
	if err != nil || !bytes.Equal(first[:], data[:7]) {
		t.Fatal("first chunk")
	}
	rest, err := io.ReadAll(res.Body)
	if err != nil || !bytes.Equal(rest, data[7:]) {
		t.Fatal("last chunk")
	}
}

func TestRedirectOverTLS(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://192.168.1.1/private", 302)
	}))
	defer backend.Close()
	client, base := edgeServer(t, read, backend)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		t.Fatal("followed unsafe location")
		return http.ErrUseLastResponse
	}
	res, err := client.Get(base + "/team")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 502 || res.Header.Get("Location") != "" || bytes.Contains(b, []byte("192.168.")) {
		t.Fatal("unsafe redirect")
	}
}

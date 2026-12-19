package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// hostHTTP sends one request from the host (the system-mode interface) to addr:80 with the given
// Host, without following redirects, and returns status, body and the response.
func hostHTTP(t *testing.T, h *netstack.Net, addr netip.Addr, method, host, path string) (int, string, *http.Response) {
	t.Helper()
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return h.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(addr, 80))
	}}
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequest(method, "http://"+host+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s http://%s%s: %v", method, host, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp
}

// TestSolnetNamedSiteKeepsItsName: with system routing on, http://<service>.<device>.sol/
// serves the sibling's shared HTTP service under that origin (no redirect to a localhost
// origin), any path included; the Host header names the site exactly; a Host that is no shared
// HTTP service of a listed device is refused; cookies stay host-only; removing the share cuts
// it.
func TestSolnetNamedSiteKeepsItsName(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	b, c := joinNode(t, a, nil), joinNode(t, a, nil)
	eventually(t, "every signed list has three devices", func() bool {
		return len(a.Devices()) == 3 && len(b.Devices()) == 3 && len(c.Devices()) == 3
	})
	site := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "k", Value: "v", Path: "/", Domain: r.Host[strings.IndexByte(r.Host, '.')+1:]})
		fmt.Fprintf(w, "SITE host=%s path=%s", r.Host, r.URL.Path)
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go site.Serve(ln)
	t.Cleanup(func() { site.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	raw := echoServer(t)
	solnetCall(t, c, "sol.solnet.set", map[string]any{"state": "on"})
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "git", Port: port, HTTP: true}, nil); err != nil {
		t.Fatal(err)
	}
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "raw", Port: raw}, nil); err != nil {
		t.Fatal(err)
	}
	r := &fakeRouter{}
	b.SetSolnetRouter(r)
	st := sysCall(t, b, map[string]any{"state": "on", "system": "on"})
	if st.Routing != "system" {
		t.Fatalf("status after system on: %+v", st)
	}
	solnetCall(t, a, "sol.solnet.set", map[string]any{"state": "on"})
	cHost, _ := self(t, c)
	eventually(t, "B reaches C over Solnet", func() bool { return reachable(t, b, c.DeviceID()) })
	h := r.net()
	name := "git." + cHost
	got, rcode := resolveVia(t, h, st.DNS, name)
	if rcode != 0 || got.String() != st.DNS {
		t.Fatalf("resolve %s: %v rcode %d, want the front at %s", name, got, rcode, st.DNS)
	}
	front := got

	for _, path := range []string{"/", "/deep/page?x=1"} {
		code, body, resp := hostHTTP(t, h, front, "GET", name, path)
		if code != 200 || body != "SITE host="+name+" path="+strings.Split(path, "?")[0] {
			t.Fatalf("GET http://%s%s: %d %q (Location %q); want the site itself under its own name", name, path, code, body, resp.Header.Get("Location"))
		}
		if sc := resp.Header.Get("Set-Cookie"); !strings.HasPrefix(sc, "k=v") || strings.Contains(strings.ToLower(sc), "domain") {
			t.Fatalf("cookie not kept to the exact site: %q", sc)
		}
	}
	// A rebinding attempt (another Host), a name that is no shared HTTP service, a TCP-only
	// service, an unknown device: all refused, nothing forwarded.
	for _, host := range []string{"evil.example", "nope." + cHost, "raw." + cHost, "git.nobody-0000000000000000.sol"} {
		if code, body, _ := hostHTTP(t, h, front, "GET", host, "/"); code == 200 || strings.Contains(body, "SITE") {
			t.Fatalf("Host %s: %d %q, want a refusal", host, code, body)
		}
	}
	// home.sol keeps its local redirect; nothing else is served there.
	if code, _, resp := hostHTTP(t, h, front, "GET", "home.sol", "/"); code != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "http://localhost:") {
		t.Fatalf("home.sol: %d %q", code, resp.Header.Get("Location"))
	}
	if code, _, _ := hostHTTP(t, h, front, "GET", "home.sol", "/admin/v1/status"); code == http.StatusFound || code == 200 {
		t.Fatalf("home.sol served a non-root path: %d", code)
	}
	// (That no device reaches B's front is solnet.TestHomeOnlyOnHostTunnel.)
	// Removing the share cuts the site (C's stack stops forwarding the port at once).
	if err := admin(t, c)("DELETE", "/admin/v1/services/git", nil, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the removed share is refused", func() bool {
		code, body, _ := hostHTTP(t, h, front, "GET", name, "/")
		return code != 200 && !strings.Contains(body, "SITE")
	})
}

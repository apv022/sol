package daemon

import (
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSolnetHomeHTTPGuard(t *testing.T) {
	for _, tc := range []struct {
		name, req string
		allowed   bool
	}{
		{"home", "GET / HTTP/1.1\r\nHost: home.sol\r\n\r\n", true},
		{"head", "HEAD / HTTP/1.1\r\nHost: Home.Sol:80\r\n\r\n", true},
		{"other-host", "GET / HTTP/1.1\r\nHost: other.sol\r\n\r\n", false},
		{"cross-site", "GET / HTTP/1.1\r\nHost: home.sol\r\nSec-Fetch-Site: cross-site\r\n\r\n", false},
		{"other-origin", "GET / HTTP/1.1\r\nHost: home.sol\r\nOrigin: https://example.net\r\n\r\n", false},
		{"admin", "GET /admin/v1/status HTTP/1.1\r\nHost: home.sol\r\n\r\n", false},
		{"post", "POST / HTTP/1.1\r\nHost: home.sol\r\n\r\n", false},
		{"absolute", "GET http://home.sol/ HTTP/1.1\r\nHost: home.sol\r\n\r\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(time.Second))
			go func() { defer server.Close(); serveSolnetHome(server, "http://localhost:34997/") }()
			if _, err := io.WriteString(client, tc.req); err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(client)
			if err != nil {
				t.Fatal(err)
			}
			if tc.allowed && (strings.Contains(string(b), "Location:") || !strings.HasPrefix(string(b), "HTTP/1.1 200") || !strings.Contains(string(b), "Cache-Control: no-store")) {
				t.Fatalf("wrong landing: %q", b)
			}
			if !tc.allowed && len(b) != 0 {
				t.Fatalf("rejected request received %q", b)
			}
		})
	}
	if alias := shortHost("home-0123456789abcdef.sol"); alias != "" {
		t.Fatalf("reserved alias assigned: %q", alias)
	}
}

func TestSolnetHomeProxy(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl not installed")
	}
	dir := t.TempDir()
	cfg := Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "files"), Transports: []TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}
	if err := Init(dir, InitOptions{Name: "Alice", Device: "laptop", Config: cfg}); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{Dir: dir, InProcessApps: true, Log: slog.New(slog.DiscardHandler), SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	sn := &solnetNet{d: d}
	sn.wg.Add(1)
	go sn.serveProxy(ln)
	defer func() { ln.Close(); sn.wg.Wait() }()
	cmd := exec.Command(curl, "-q", "--noproxy", "localhost", "--socks5-hostname", ln.Addr().String(), "--max-time", "4", "-fsSL", "http://home.sol")
	b, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(b), d.UIURL()+"?local=1") || len(d.browser.list("")) != 0 {
		t.Fatalf("invalid recovery page: %v", err)
	}
}

func TestPrivateServiceDNS(t *testing.T) {
	if !siblingBrowserEnabled() {
		t.Skip("no Linux web bridge")
	}
	sn := &solnetNet{}
	addr := netip.MustParseAddr("fd01::1")
	names := map[string]netip.Addr{"homelab.sol": addr}
	routes := map[netip.Addr]string{addr: "peer"}
	sn.names.Store(&names)
	sn.routes.Store(&routes)
	if a, ok := sn.lookup("homelab.sol"); !ok || a != addr {
		t.Fatal(a)
	}
	if a, ok := sn.lookup("git.homelab.sol"); !ok || a != solnetDNS(sn.prefix) {
		t.Fatal(a)
	}
	for _, name := range []string{"git.home.sol", "git.other.sol", "git.foo.homelab.sol", "-a.homelab.sol", "git.homelab.sol:80"} {
		if _, ok := sn.lookup(name); ok {
			t.Fatal(name)
		}
	}
	sn.routes.Store(&map[netip.Addr]string{})
	if _, ok := sn.lookup("git.homelab.sol"); ok {
		t.Fatal("retired peer")
	}
}

package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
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
			if tc.allowed && (!strings.Contains(string(b), "Location: http://localhost:34997/\r\n") || !strings.Contains(string(b), "Cache-Control: no-store")) {
				t.Fatalf("wrong redirect: %q", b)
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
	if err != nil || !strings.Contains(string(b), "<title>Sol</title>") || len(d.browser.list("")) != 1 {
		t.Fatalf("curl did not reach authenticated Home: %v", err)
	}
	// Optional explicit browser binary for a fresh local-only profile; no host or
	// system DNS configuration is modified.
	if browser := os.Getenv("SOL_TEST_HOME_FIREFOX"); browser != "" {
		dir := t.TempDir()
		prefs := fmt.Sprintf(`user_pref("network.proxy.type", 1);
user_pref("network.proxy.socks", "127.0.0.1");
user_pref("network.proxy.socks_port", %d);
user_pref("network.proxy.socks_version", 5);
user_pref("network.proxy.socks_remote_dns", true);
user_pref("network.proxy.no_proxies_on", "localhost, 127.0.0.1");
user_pref("dom.security.https_first", false);
user_pref("network.trr.mode", 5);
user_pref("app.update.enabled", false);
user_pref("extensions.update.enabled", false);
`, ln.Addr().(*net.TCPAddr).Port)
		if err := os.WriteFile(filepath.Join(dir, "user.js"), []byte(prefs), 0600); err != nil {
			t.Fatal(err)
		}
		before := len(d.browser.list(""))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, browser, "--no-remote", "--profile", dir, "--headless", "--screenshot", filepath.Join(dir, "proof.png"), "http://home.sol")
		if out, err := cmd.CombinedOutput(); err != nil || len(d.browser.list("")) <= before {
			t.Fatalf("Firefox did not reach Sol UI: %v: %s", err, out)
		}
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

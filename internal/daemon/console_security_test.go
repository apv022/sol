//go:build linux || darwin

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

const reviewHost = "aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dyp3kead.onion"
const reviewSet = `{"id":"docs","confirm":"docs","service":"manual","access":"private","mode":"read","network":"onion","prefix":"/docs","address":"` + reviewHost + `"}`
const reviewID = `{"id":"docs","confirm":"docs"}`

type consoleFixture struct {
	t           *testing.T
	d           *Daemon
	client      *Client
	dir, socket string
	svc         Service
}

func newConsoleFixture(t *testing.T, h http.Handler) *consoleFixture {
	t.Helper()
	// Keep the socket short even on macOS builders with long TMPDIRs.
	dir, err := os.MkdirTemp("/tmp", "console-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cfg := Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "files"), Transports: []TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}
	if err := Init(dir, InitOptions{Name: "Owner", Device: "Test", Config: cfg}); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(h)
	t.Cleanup(upstream.Close)
	f := &consoleFixture{t: t, dir: dir, svc: Service{Name: "manual", HTTP: true, Port: upstream.Listener.Addr().(*net.TCPAddr).Port}}
	f.restart()
	t.Cleanup(func() {
		if f.d != nil {
			f.d.Close()
		}
	})
	if _, err := f.d.ports.AddService(f.svc); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *consoleFixture) restart() {
	f.t.Helper()
	if f.d != nil {
		f.d.Close()
	}
	var err error
	f.d, err = Start(Options{Dir: f.dir, SameUser: func(_, _ netip.AddrPort) (bool, error) { return false, nil }, InProcessApps: true, APIOverTCP: true, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		f.t.Fatal(err)
	}
	f.client = adminClient(f.t, f.d)
}

func (f *consoleFixture) action(op, args string, allowed bool) map[string]any {
	f.t.Helper()
	out := map[string]any{}
	err := f.client.Do(f.t.Context(), "POST", "/admin/v1/actions/call", sol.ActionCall{Action: "sol.console." + op, Args: json.RawMessage(args)}, &out)
	if (err == nil) != allowed {
		f.t.Fatalf("console %s: want allowed %t, error %v", op, allowed, err)
	}
	return out
}

func (f *consoleFixture) enable() string {
	f.t.Helper()
	view := f.action("set", reviewSet, true)
	f.socket = view["socket"].(string)
	key := f.read(view["token_file"].(string))
	f.action("resume", reviewID, true)
	return string(key)
}

func (f *consoleFixture) read(path string) []byte {
	f.t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		f.t.Fatal(e)
	}
	return b
}

func (f *consoleFixture) get(host, path string, h http.Header, want int) *http.Response {
	f.t.Helper()
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", f.socket)
	}}}
	req, e := http.NewRequestWithContext(f.t.Context(), "GET", "http://"+host+path, nil)
	if e != nil {
		f.t.Fatal(e)
	}
	req.Header = h.Clone()
	resp, e := c.Do(req)
	if e != nil {
		f.t.Fatal(e)
	}
	f.t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != want {
		f.t.Fatalf("want %d, got %d", want, resp.StatusCode)
	}
	return resp
}

func TestConsoleGrantBoundary(t *testing.T) {
	var hits atomic.Int32
	f := newConsoleFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Host != reviewHost || r.URL.Path != "/docs" || r.Header.Get("X-Sol-Access") != "" || r.Header.Get("X-Sol-User") != "" {
			t.Error("unexpected target or credential leak")
		}
		w.WriteHeader(204)
	}))
	for _, extra := range []string{`"url":"http://example.invalid"`, `"port":80`, `"access":"public"`, `"\u006dode":"full"`, `"enabled":true`, `"limit":0`, `"rate":601`} {
		f.action("set", strings.TrimSuffix(reviewSet, "}")+","+extra+"}", false)
	}
	f.action("set", strings.Replace(reviewSet, "/docs", "/docs/../admin", 1), false)
	if _, err := os.Stat(f.d.consoleFile()); !os.IsNotExist(err) {
		t.Fatal("rejected action wrote a grant")
	}
	key := f.enable()
	access := http.Header{"X-Sol-Access": {key}}
	f.get(reviewHost, "/docs", http.Header{}, 403)
	f.get(reviewHost, "/docs", http.Header{"X-Sol-Access": {key, key}}, 403)
	f.get("localhost", "/docs", access, 421)
	f.get(reviewHost, "/docs/%2e%2e/admin", access, 400)
	f.get(reviewHost, "/docs?_method=POST", access, 403)
	upgrade := access.Clone()
	upgrade.Set("Connection", "Upgrade")
	upgrade.Set("Upgrade", "websocket")
	upgrade.Set("Sec-WebSocket-Version", "13")
	upgrade.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	f.get(reviewHost, "/docs", upgrade, 403)
	access.Set("X-Sol-User", "forged")
	f.get(reviewHost, "/docs?private-marker", access, 204)
	if hits.Load() != 1 {
		t.Fatal("forbidden request reached upstream")
	}
	diagnostics, _ := json.Marshal(f.action("status", "{}", true))
	for _, b := range [][]byte{diagnostics, f.read(f.d.consoleFile())} {
		if bytes.Contains(b, []byte(key)) || bytes.Contains(b, []byte("private-marker")) {
			t.Fatal("credential or query leaked")
		}
	}
	f.action("rotate", reviewID, false)
	f.action("pause", `{"id":"docs"}`, true)
	next := f.action("rotate", reviewID, true)
	f.action("resume", reviewID, true)
	f.get(reviewHost, "/docs", access, 403)
	access.Set("X-Sol-Access", string(f.read(next["token_file"].(string))))
	f.get(reviewHost, "/docs", access, 204)
}

func TestConsoleRevokeActive(t *testing.T) {
	for _, op := range []string{"pause", "remove", "unregister"} {
		t.Run(op, func(t *testing.T) {
			canceled := make(chan struct{})
			f := newConsoleFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(canceled)
				case <-time.After(10 * time.Second):
					t.Error("upstream remained active")
				}
			}))
			key := f.enable()
			resp := f.get(reviewHost, "/docs", http.Header{"X-Sol-Access": {key}}, 200)
			switch op {
			case "pause":
				f.action("pause", `{"id":"docs"}`, true)
			case "remove":
				f.action("remove", reviewID, true)
			case "unregister":
				if err := f.d.ports.RemoveService(f.svc.Name); err != nil {
					t.Fatal(err)
				}
				if _, err := f.d.ports.AddService(f.svc); err != nil {
					t.Fatal(err)
				}
				f.action("resume", reviewID, false)
			}
			select {
			case <-canceled:
			case <-time.After(3 * time.Second):
				t.Fatal("revocation did not cancel the upstream request")
			}
			if b, err := io.ReadAll(resp.Body); len(b) != 0 || err == nil {
				t.Fatal("expected interrupted response")
			}
			f.restart()
			f.noSocket()
			if op != "pause" {
				f.action("resume", reviewID, false)
			}
		})
	}
}

func (f *consoleFixture) noSocket() {
	f.t.Helper()
	if _, err := os.Lstat(f.socket); !os.IsNotExist(err) {
		f.t.Fatal("listener still present")
	}
}

func TestConsoleRestoreRequiresReview(t *testing.T) {
	f := newConsoleFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	key := f.enable()
	path := f.d.consoleFile()
	grant := f.read(path)
	f.restart()
	f.get(reviewHost, "/docs", http.Header{"X-Sol-Access": {key}}, 204)
	view := f.action("check", `{"id":"docs"}`, true)
	token := view["token_file"].(string)
	if err := os.Chmod(token, 0644); err != nil {
		t.Fatal(err)
	}
	f.get(reviewHost, "/docs", http.Header{"X-Sol-Access": {key}}, 503)
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	f.restart()
	f.noSocket()
	f.action("resume", reviewID, false)
	if _, err := os.Stat(token); !os.IsNotExist(err) {
		t.Fatal("missing identity was silently recreated")
	}
	// Challenge persisted decoding with duplicate, case-folded, and unknown policy keys.
	for _, extra := range []string{`"access":"public",`, `"ACCESS":"private",`, `"wildcard":true,`} {
		altered := bytes.Replace(grant, []byte("{"), []byte("{"+extra), 1)
		if err := os.WriteFile(path, altered, 0600); err != nil {
			t.Fatal(err)
		}
		f.restart()
		f.noSocket()
		if status := f.action("status", "{}", true); status["supported"] != false || status["issue"] == "" {
			t.Fatal("ambiguous stored policy loaded")
		}
		f.action("set", reviewSet, false)
		if !bytes.Equal(f.read(path), altered) {
			t.Fatal("invalid grant was overwritten")
		}
	}
}

func TestConsoleLocalOnly(t *testing.T) {
	f := newConsoleFixture(t, http.NotFoundHandler())
	// A browser login alone is insufficient. The request also needs the
	// authenticated local socket owner, even if the origin matches.
	host := "localhost:" + strconv.Itoa(f.d.UIPort())
	cookie := login(t, f.d)
	resp := uiReq(t, f.d, "POST", host, "/admin/v1/actions/call", "http://"+host, cookie, `{"action":"sol.console.set","args":`+reviewSet+`}`, map[string]string{"Sec-Fetch-Site": "same-origin"})
	defer resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("unverified browser got %d", resp.StatusCode)
	}
	if _, err := os.Stat(f.d.consoleFile()); !os.IsNotExist(err) {
		t.Fatal("unverified browser modified a route")
	}
}

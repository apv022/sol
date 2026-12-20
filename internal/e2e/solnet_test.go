package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// netStatus is the part of sol.solnet.status these tests read.
type netStatus struct {
	Enabled  bool   `json:"enabled"`
	Routing  string `json:"routing"`
	Address  string `json:"address"`
	Proxy    string `json:"proxy"`
	Services []struct {
		Name string `json:"name"`
		Port int    `json:"port"`
	} `json:"services"`
	Devices []struct {
		ID        string `json:"id"`
		Host      string `json:"host"`
		Address   string `json:"address"`
		This      bool   `json:"this"`
		Reachable bool   `json:"reachable"`
	} `json:"devices"`
}

// replyAfterEOF listens on 127.0.0.1 and answers what it read only after the client's end of
// input, as an HTTP/1.0 server does for `printf ... | sol nc`.
func replyAfterEOF(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if b, err := io.ReadAll(c); err == nil {
					_, _ = c.Write(b)
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// solnetCall runs a sol.solnet.* action on d through the admin API.
func solnetCall(t *testing.T, d *sold.Daemon, action string, args map[string]any) netStatus {
	t.Helper()
	var st netStatus
	if err := admin(t, d)("POST", "/admin/v1/actions/call", map[string]any{"action": action, "args": args}, &st); err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return st
}

// self returns d's own row: its .sol host and address.
func self(t *testing.T, d *sold.Daemon) (host, addr string) {
	t.Helper()
	for _, dv := range solnetCall(t, d, "sol.solnet.status", map[string]any{}).Devices {
		if dv.This {
			return dv.Host, dv.Address
		}
	}
	t.Fatal("no row for this device")
	return "", ""
}

// reachable reports whether from's status shows the device id reachable over Solnet.
func reachable(t *testing.T, from *sold.Daemon, id string) bool {
	for _, dv := range solnetCall(t, from, "sol.solnet.status", map[string]any{}).Devices {
		if dv.ID == id {
			return dv.Reachable
		}
	}
	return false
}

// freePort returns a loopback port that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// socksDial connects through a SOCKS5 proxy, sending host as a name (ATYP 3), and returns the
// connection or the proxy's reply code.
func socksDial(t *testing.T, proxy, host string, port int) (net.Conn, byte) {
	t.Helper()
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	req := []byte{5, 1, 0}
	req = append(req, 5, 1, 0, 3, byte(len(host)))
	req = append(req, host...)
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		t.Fatal(err)
	}
	var rep [2 + 4 + 16 + 2]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		t.Fatalf("socks reply: %v", err)
	}
	if rep[0] != 5 || rep[1] != 0 || rep[2] != 5 {
		t.Fatalf("socks reply %x", rep)
	}
	if rep[3] != 0 {
		c.Close()
		return nil, rep[3]
	}
	_ = c.SetDeadline(time.Time{})
	return c, 0
}

// ncDial connects the way `sol nc` does: the admin API's Solnet connect stream.
func ncDial(d *sold.Daemon, host string, port int) (net.Conn, error) {
	c, err := sold.Connect(d.Dir())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Stream(ctx, sold.SolnetConnectPath, map[string]any{"host": host, "port": port})
}

// echoCheck sends n random bytes through an echo connection and compares the SHA-256 of what
// was sent with what came back.
func echoCheck(t *testing.T, c net.Conn, n int) {
	t.Helper()
	data := make([]byte, n)
	r := rand.New(rand.NewPCG(uint64(n), 7))
	for i := range data {
		data[i] = byte(r.Uint32())
	}
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	defer c.SetDeadline(time.Time{})
	errc := make(chan error, 1)
	go func() { _, err := c.Write(data); errc <- err }()
	h := sha256.New()
	if _, err := io.CopyN(h, c, int64(n)); err != nil {
		t.Fatalf("reading the echo: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if want := sha256.Sum256(data); !bytes.Equal(h.Sum(nil), want[:]) {
		t.Fatal("the echo differs from what was sent")
	}
}

// cut reports that c was closed by the far side (within a few seconds, not by a timeout).
func cut(c net.Conn) bool {
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = c.Write([]byte("x\n"))
	buf := make([]byte, 64)
	for {
		_, err := c.Read(buf)
		if err == nil {
			continue // the echo of what was in flight
		}
		var ne net.Error
		return !(errors.As(err, &ne) && ne.Timeout())
	}
}

// TestSolnetUserMode: three devices of one person (a manager and two others), Solnet on
// everywhere, an echo server on C shared as a service. B reaches C by name and by address
// through the SOCKS proxy and through `sol nc`'s path, with the manager stopped; a port that
// is not a service is refused, non-Solnet destinations are refused, removing the service cuts
// an open connection, and Solnet off on C cuts and refuses.
func TestSolnetUserMode(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	b, c := joinNode(t, a, nil), joinNode(t, a, nil)
	eventually(t, "every signed list has three devices", func() bool {
		return len(a.Devices()) == 3 && len(b.Devices()) == 3 && len(c.Devices()) == 3
	})
	proxyPort := freePort(t)
	solnetCall(t, a, "sol.solnet.set", map[string]any{"state": "on"})
	solnetCall(t, c, "sol.solnet.set", map[string]any{"state": "on"})
	st := solnetCall(t, b, "sol.solnet.set", map[string]any{"state": "on", "proxy": proxyPort})
	if st.Routing != "user" || st.Proxy != "127.0.0.1:"+strconv.Itoa(proxyPort) {
		t.Fatalf("status %+v", st)
	}
	echoPort, otherPort, laterPort := echoServer(t), echoServer(t), replyAfterEOF(t)
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "echo", Port: echoPort}, nil); err != nil {
		t.Fatal(err)
	}
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "later", Port: laterPort}, nil); err != nil {
		t.Fatal(err)
	}
	if svcs := solnetCall(t, c, "sol.solnet.status", map[string]any{}).Services; len(svcs) != 2 || svcs[0].Port != echoPort {
		t.Fatalf("services reachable over Solnet: %+v", svcs)
	}
	host, addr := self(t, c)
	eventually(t, "B and C reach each other over Solnet", func() bool {
		return reachable(t, b, c.DeviceID()) && reachable(t, c, b.DeviceID())
	})
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}

	// The SOCKS proxy, by name and by address; the `sol nc` path, by name and by address.
	for _, h := range []string{host, addr} {
		conn, code := socksDial(t, st.Proxy, h, echoPort)
		if code != 0 {
			t.Fatalf("socks to %s: reply %d", h, code)
		}
		echoCheck(t, conn, 1<<20)
		conn.Close()
		nc, err := ncDial(b, h, echoPort)
		if err != nil {
			t.Fatalf("nc to %s: %v", h, err)
		}
		echoCheck(t, nc, 256<<10)
		nc.Close()
	}

	// End of input is passed on as a half-close: the answer still comes back whole (an HTTP/1.0
	// client, or `printf ... | sol nc`).
	for _, viaSocks := range []bool{true, false} {
		var hc net.Conn
		var err error
		if viaSocks {
			hc, _ = socksDial(t, st.Proxy, host, laterPort)
		} else if hc, err = ncDial(b, host, laterPort); err != nil {
			t.Fatal(err)
		}
		if hc == nil {
			t.Fatal("no connection")
		}
		msg := bytes.Repeat([]byte("half-close "), 1000)
		_ = hc.SetDeadline(time.Now().Add(30 * time.Second))
		if _, err := hc.Write(msg); err != nil {
			t.Fatal(err)
		}
		if err := sold.CloseWrite(hc); err != nil {
			t.Fatalf("half-close: %v", err)
		}
		if got, err := io.ReadAll(hc); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("after a half-close (socks %v): %d of %d bytes, %v", viaSocks, len(got), len(msg), err)
		}
		hc.Close()
	}

	// A port that is not a service: refused. Non-Solnet destinations: refused, never dialed.
	if _, code := socksDial(t, st.Proxy, host, otherPort); code != 5 {
		t.Fatalf("socks to a port that is not a service: reply %d, want 5 (refused)", code)
	}
	if _, err := ncDial(b, host, otherPort); !errors.Is(err, sol.ErrUnavailable) {
		t.Fatalf("nc to a port that is not a service: %v", err)
	}
	for _, h := range []string{"127.0.0.1", "example.com", "localhost", "fd00::1"} {
		if _, code := socksDial(t, st.Proxy, h, echoPort); code != 2 {
			t.Fatalf("socks to %s: reply %d, want 2 (not allowed)", h, code)
		}
		if _, err := ncDial(b, h, echoPort); !errors.Is(err, sol.ErrBadRequest) {
			t.Fatalf("nc to %s: %v", h, err)
		}
	}

	// Removing the service cuts the open connection and refuses new ones.
	open, err := ncDial(b, host, echoPort)
	if err != nil {
		t.Fatal(err)
	}
	echoCheck(t, open, 1000)
	if err := admin(t, c)("DELETE", "/admin/v1/services/echo", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !cut(open) {
		t.Fatal("the connection survived removing the service")
	}
	open.Close()
	if gone, err := ncDial(b, host, echoPort); err == nil {
		// The port's listener outlives the service (gVisor cannot rebind it while the cut
		// connections linger), so a new connection is accepted and closed unanswered.
		if !cut(gone) {
			t.Fatal("a removed service still answered")
		}
		gone.Close()
	}
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "echo", Port: echoPort}, nil); err != nil {
		t.Fatal(err)
	}

	// Solnet off on C cuts the open connection and refuses new ones.
	open, err = ncDial(b, host, echoPort)
	if err != nil {
		t.Fatal(err)
	}
	echoCheck(t, open, 1000)
	solnetCall(t, c, "sol.solnet.set", map[string]any{"state": "off"})
	if !cut(open) {
		t.Fatal("the connection survived Solnet off on C")
	}
	open.Close()
	if _, err := ncDial(b, host, echoPort); !errors.Is(err, sol.ErrUnavailable) {
		t.Fatalf("nc with Solnet off on C: %v", err)
	}
	if _, code := socksDial(t, st.Proxy, host, echoPort); code != 4 {
		t.Fatalf("socks with Solnet off on C: reply %d, want 4 (unreachable)", code)
	}
	eventually(t, "B shows C unreachable", func() bool { return !reachable(t, b, c.DeviceID()) })

	// On again: reachable again.
	solnetCall(t, c, "sol.solnet.set", map[string]any{"state": "on"})
	eventually(t, "B reaches C again", func() bool { return reachable(t, b, c.DeviceID()) })
	again, err := ncDial(b, host, echoPort)
	if err != nil {
		t.Fatal(err)
	}
	echoCheck(t, again, 1000)
	again.Close()
}

// TestSolnetRemovedDevice: removing C from the signed list cuts B's open connection to it.
func TestSolnetRemovedDevice(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	b, c := joinNode(t, a, nil), joinNode(t, a, nil)
	eventually(t, "every signed list has three devices", func() bool {
		return len(b.Devices()) == 3 && len(c.Devices()) == 3
	})
	for _, d := range []*sold.Daemon{a, b, c} {
		solnetCall(t, d, "sol.solnet.set", map[string]any{"state": "on"})
	}
	echoPort := echoServer(t)
	if err := admin(t, c)("POST", "/admin/v1/services", sold.Service{Name: "echo", Port: echoPort}, nil); err != nil {
		t.Fatal(err)
	}
	host, _ := self(t, c)
	eventually(t, "B reaches C", func() bool { return reachable(t, b, c.DeviceID()) })
	open, err := ncDial(b, host, echoPort)
	if err != nil {
		t.Fatal(err)
	}
	echoCheck(t, open, 4096)
	if err := admin(t, a)("DELETE", "/admin/v1/devices/"+c.DeviceID(), nil, nil); err != nil {
		t.Fatal(err)
	}
	if !cut(open) {
		t.Fatal("the connection survived removing C from the list")
	}
	open.Close()
	eventually(t, "B's list drops C", func() bool { return len(b.Devices()) == 2 })
	if _, err := ncDial(b, host, echoPort); err == nil {
		t.Fatal("connected to a removed device")
	}
}

// TestSolnetContactRefused: a contact whose session with me is live, and with whom I share
// the very service, cannot open the Solnet stream: it is closed without a byte.
func TestSolnetContactRefused(t *testing.T) {
	alice := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	bob := startNode(t, sold.InitOptions{Name: "Bob", Device: "desktop"}, nil)
	pairNodes(t, alice, bob)
	waitSession(t, bob, alice)
	for _, d := range []*sold.Daemon{alice, bob} {
		solnetCall(t, d, "sol.solnet.set", map[string]any{"state": "on"})
	}
	echoPort := echoServer(t)
	if err := admin(t, alice)("POST", "/admin/v1/services", sold.Service{Name: "echo", Port: echoPort, People: []string{bob.PersonID()}}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Bob learns of the service", func() bool { return offered(t, bob, alice.PersonID(), "echo") })
	dev, _ := identity.ParseID(alice.DeviceID())
	ss, ok := bob.Sessions.Session(dev)
	if !ok {
		t.Fatal("no session")
	}
	if resp, err := ss.HTTPClient().Get("http://peer" + sold.SolnetPath + "/services"); err == nil {
		resp.Body.Close()
		t.Fatal("contact received a response from sibling directory")
	}
	if resp, err := ss.HTTPClient().Post("http://peer"+sold.SolnetPath+"/services", "application/json", strings.NewReader("{}")); err == nil {
		resp.Body.Close()
		t.Fatal("contact received an edit response")
	}
	conn, err := ss.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req, _ := http.NewRequest(http.MethodGet, "http://peer"+sold.SolnetPath, nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "sol-stream")
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	if n, err := bufio.NewReader(conn).Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatalf("the contact's Solnet stream got %d bytes (%v), want it closed unanswered", n, err)
	}
	// Bob's own Solnet has no route to Alice's device: she is not on his list.
	_, aliceAddr := self(t, alice)
	if _, err := ncDial(bob, aliceAddr, echoPort); err == nil {
		t.Fatal("Bob reached Alice's device over Solnet")
	}
	if p := netip.MustParseAddr(aliceAddr); !p.Is6() {
		t.Fatal("not IPv6")
	}
}

// statusEvents follows d's admin event stream and sends on ch each status event's Solnet
// devices, until the test ends. It is what the Devices page sees without asking.
func statusEvents(t *testing.T, d *sold.Daemon) <-chan netStatus {
	t.Helper()
	u, err1 := os.ReadFile(filepath.Join(d.Dir(), "api.url"))
	tok, err2 := os.ReadFile(filepath.Join(d.Dir(), "admin.token"))
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	base, hc := strings.TrimSpace(string(u)), http.DefaultClient
	if sock, ok := strings.CutPrefix(base, "unix://"); ok { // the admin API on its unix socket
		hc = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}}
		base = "http://sol"
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/admin/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tok)))
	resp, err := hc.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("events: %v %v", resp, err)
	}
	ch := make(chan netStatus, 256)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		kind := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				kind = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && kind == "status":
				var st struct {
					Solnet netStatus `json:"solnet"`
				}
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &st) == nil {
					select {
					case ch <- st.Solnet:
					default:
					}
				}
			}
		}
	}()
	return ch
}

// TestSolnetDevicesStatusIsPushed: while a Devices page is open (the admin event stream), a
// sibling turning Solnet on, off and on again shows up as pushed status events, with no
// refresh: the last pushed status always agrees with sol.solnet.status.
func TestSolnetDevicesStatusIsPushed(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	b := joinNode(t, a, nil)
	eventually(t, "both lists have two devices", func() bool { return len(a.Devices()) == 2 && len(b.Devices()) == 2 })
	solnetCall(t, a, "sol.solnet.set", map[string]any{"state": "on"})
	ch := statusEvents(t, a)
	pushed := func(what string, want bool) {
		t.Helper()
		deadline := time.After(15 * time.Second)
		for {
			select {
			case st := <-ch:
				for _, d := range st.Devices {
					if d.ID == b.DeviceID() && d.Reachable == want {
						if got := reachable(t, a, b.DeviceID()); got != want {
							t.Fatalf("%s: pushed %v but sol.solnet.status says %v", what, want, got)
						}
						return
					}
				}
			case <-deadline:
				t.Fatalf("%s: no pushed status with reachable=%v", what, want)
			}
		}
	}
	solnetCall(t, b, "sol.solnet.set", map[string]any{"state": "on"})
	pushed("sibling turned Solnet on", true)
	solnetCall(t, b, "sol.solnet.set", map[string]any{"state": "off"})
	pushed("sibling turned Solnet off", false)
	solnetCall(t, b, "sol.solnet.set", map[string]any{"state": "on"})
	pushed("sibling turned Solnet on again", true)
}

// Discover and open an explicitly registered website without contact grants.
func TestSolnetSiblingServices(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "Homelab"}, nil)
	b := joinNode(t, a, nil)
	waitSession(t, b, a)
	router := &fakeRouter{}
	b.SetSolnetRouter(router)
	sysCall(t, b, map[string]any{"state": "on", "system": "on"})
	read := func() (string, []sold.Service) {
		var result struct {
			State    string
			Services []sold.Service
		}
		if err := admin(t, b)("POST", "/admin/v1/actions/call", map[string]any{"action": "sol.solnet.services", "args": map[string]string{"device": a.DeviceID()}}, &result); err != nil {
			t.Fatal(err)
		}
		return result.State, result.Services
	}
	eventually(t, "remote Solnet off", func() bool { x, _ := read(); return x == "off" })
	solnetCall(t, a, "sol.solnet.set", map[string]any{"state": "on"})
	eventually(t, "paired route", func() bool { return reachable(t, b, a.DeviceID()) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/studio/", http.StatusFound)
			return
		}
		io.WriteString(w, "fixture")
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	if x, s := read(); x != "ready" || len(s) != 0 {
		t.Fatal(x, s)
	}
	if err := admin(t, a)("POST", "/admin/v1/services", sold.Service{Name: "studio", Port: port, HTTP: true}, nil); err != nil {
		t.Fatal(err)
	}
	x, s := read()
	if x != "ready" || len(s) != 1 || s[0].Port != port || !s[0].HTTP || s[0].Name != "studio" {
		t.Fatal(x, s)
	}
	// An independent site still controls authentication. Pairing authorizes
	// transport only and must not turn either service into a native app.
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sol-Self") != "" || r.Header.Get("Sol-Device") != "" || r.Header.Get("Sol-Person") != "" {
			http.Error(w, "unexpected identity", 400)
			return
		}
		if r.Header.Get("Authorization") != "Bearer disposable" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, "editor")
	}))
	defer private.Close()
	editorPort := private.Listener.Addr().(*net.TCPAddr).Port
	if err := admin(t, a)("POST", "/admin/v1/services", sold.Service{Name: "editor", Port: editorPort, HTTP: true}, nil); err != nil {
		t.Fatal(err)
	}
	if state, rows := read(); state != "ready" || len(rows) != 2 {
		t.Fatal(state, rows)
	}
	if raw, err := act(b, "sol.apps.hosted", map[string]string{"device": a.DeviceID()}); err != nil || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("ordinary services entered Apps: %s %v", raw, err)
	}
	if _, err := act(b, "sol.apps.update-hosted", map[string]string{"device": a.DeviceID(), "id": "editor", "channel": "dummy", "seq": "1", "from": "1.0.0", "to": "1.1.0"}); err == nil {
		t.Fatal("service accepted a native update")
	}
	// Simulate system routing without split DNS. Exercise ordinary browser
	// redirect handling with a literal IP and only the isolated TUN as dialer.
	_, addr := self(t, a)
	target := net.JoinHostPort(addr, strconv.Itoa(s[0].Port))
	editorTarget := net.JoinHostPort(addr, strconv.Itoa(editorPort))
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, dest string) (net.Conn, error) {
		if dest != target && dest != editorTarget {
			return nil, errors.New("unexpected redirect destination")
		}
		return router.net().DialContextTCPAddrPort(ctx, netip.MustParseAddrPort(dest))
	}}}
	resp, err := client.Get("http://" + target + "/")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(data) != "fixture" || resp.Request.URL.String() != "http://"+target+"/studio/" {
		t.Fatal(err, resp.Request.URL)
	}
	for _, want := range []int{401, 200} {
		req, err := http.NewRequest("GET", "http://"+editorTarget+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if want == 200 {
			req.Header.Set("Authorization", "Bearer disposable")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != want || want == 200 && string(body) != "editor" {
			t.Fatalf("site auth: %v %d", err, res.StatusCode)
		}
	}
	if err := admin(t, a)("DELETE", "/admin/v1/services/editor", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := admin(t, a)("DELETE", "/admin/v1/services/studio", nil, nil); err != nil {
		t.Fatal(err)
	}
	if x, s := read(); x != "ready" || len(s) != 0 {
		t.Fatal(x, s)
	}
}

func TestSolnetPrivateManagement(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "Admin"}, nil)
	b := joinNode(t, a, nil)
	waitSession(t, b, a)
	name := "Homelab"
	if _, err := a.UpdateDevice(context.Background(), b.DeviceID(), sold.DevicePatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*sold.Daemon{a, b} {
		solnetCall(t, d, "sol.solnet.set", map[string]any{"state": "on"})
	}
	eventually(t, "paired", func() bool { return reachable(t, a, b.DeviceID()) })
	change := func(from, to *sold.Daemon, op string, port int) error {
		return admin(t, from)("POST", "/admin/v1/actions/call", map[string]any{"action": "sol.solnet.share", "args": map[string]any{"device": to.DeviceID(), "operation": op, "protocol": "http", "name": "site", "port": port}}, nil)
	}
	browserHit := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sol-Self") != "" || r.Header.Get("Cookie") != "" {
			http.Error(w, "credential leak", 400)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://example.invalid/next", http.StatusFound)
			return
		}
		if r.URL.Path == "/" && strings.Contains(r.UserAgent(), "Firefox/") {
			select {
			case browserHit <- struct{}{}:
			default:
			}
		}
		io.WriteString(w, "private")
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	if change(b, a, "add", port) == nil {
		t.Fatal("non-admin could edit")
	}
	if change(a, b, "add", b.UIPort()) == nil {
		t.Fatal("UI port accepted")
	}
	if err := change(a, b, "add", port); err != nil {
		t.Fatal(err)
	}
	var svcs []sold.Service
	if err := admin(t, b)("GET", "/admin/v1/services", nil, &svcs); err != nil || len(svcs) != 1 || len(svcs[0].People) != 0 || !svcs[0].HTTP {
		t.Fatal(err, svcs)
	}
	if change(a, b, "remove", port-1) == nil {
		t.Fatal("stale removal")
	}
	c, err := ncDial(a, "homelab.sol", port)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(c, "GET / HTTP/1.0\r\nHost: homelab.sol\r\n\r\n")
	data, err := io.ReadAll(c)
	if err != nil || !bytes.HasSuffix(data, []byte("private")) {
		t.Fatal(err)
	}
	var sites struct {
		Services []struct {
			Local string `json:"local_site"`
		}
	}
	if err := admin(t, a)("POST", "/admin/v1/actions/call", map[string]any{"action": "sol.solnet.services", "args": map[string]string{"device": b.DeviceID()}}, &sites); err != nil || len(sites.Services) != 1 {
		t.Fatal(err)
	}
	visit := func(label, origin string) int {
		req, _ := http.NewRequest("GET", a.UIURL(), nil)
		req.Host = "web." + label + ".solnet.localhost:" + strconv.Itoa(a.UIPort())
		req.Header.Set("Sol-Self", "1")
		req.Header.Set("Cookie", sold.SessionCookie+"=fixture; "+sold.AppCookie+"=fixture")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == 200 && string(data) != "private" {
			t.Fatal("wrong origin")
		}
		return resp.StatusCode
	}
	label := sites.Services[0].Local
	if runtime.GOOS == "linux" {
		if len(label) != 56 || visit(label, "") != 200 || visit(label, "https://untrusted.invalid") == 200 || visit(strings.Repeat("0", 56), "") == 200 {
			t.Fatal("website gate")
		}
		// Exercise the actual isolated origin, including browser localhost
		// resolution. No .sol route, synthetic Host or trust exception.
		if os.Getenv("SOL_TEST_FIREFOX") != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			dir := t.TempDir()
			url := "http://web." + label + ".solnet.localhost:" + strconv.Itoa(a.UIPort()) + "/"
			cmd := exec.CommandContext(ctx, "../../scripts/test-firefox.sh", "--headless", "--no-remote", "--profile", dir, "--screenshot", filepath.Join(dir, "service.png"), url)
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-browserHit:
				t.Log("Firefox reached the registered service in user mode")
			default:
				t.Fatal("Open without DNS did not reach the registered service")
			}
		}
		// A second, absolute redirect belongs to the registered app.
		// Never follow it or send credentials outside the test.
		req, _ := http.NewRequest("GET", strings.TrimSuffix(a.UIURL(), "/")+"/redirect", nil)
		req.Host = "web." + label + ".solnet.localhost:" + strconv.Itoa(a.UIPort())
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusFound || response.Header.Get("Location") != "https://example.invalid/next" {
			t.Fatal("upstream absolute redirect changed")
		}
	}
	if err := change(a, b, "remove", port); err != nil {
		t.Fatal(err)
	}
	if label != "" && visit(label, "") == 200 {
		t.Fatal("revoked website still available")
	}
	if len(solnetCall(t, b, "sol.solnet.status", map[string]any{}).Services) != 0 {
		t.Fatal("still shared")
	}
}

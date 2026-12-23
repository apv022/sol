package transport

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// --- SOCKS5 -----------------------------------------------------------------

// fakeSOCKS accepts one CONNECT, records the requested host:port, replies
// success, then echoes bytes.
func fakeSOCKS(t *testing.T) (addr string, got <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 3)
		io.ReadFull(c, buf) // 5 1 0
		c.Write([]byte{5, 0})
		hdr := make([]byte, 5)
		io.ReadFull(c, hdr) // 5 1 0 3 len
		host := make([]byte, hdr[4])
		io.ReadFull(c, host)
		var port [2]byte
		io.ReadFull(c, port[:])
		ch <- net.JoinHostPort(string(host), strconv.Itoa(int(binary.BigEndian.Uint16(port[:]))))
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		io.Copy(c, c)
	}()
	return ln.Addr().String(), ch
}

func TestSOCKS5SendsHostname(t *testing.T) {
	proxyAddr, got := fakeSOCKS(t)
	target := strings.Repeat("a", 56) + ".onion:80"
	conn, err := dialSOCKS5(context.Background(), proxyAddr, target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if g := <-got; g != target {
		t.Fatalf("proxy saw %q, want %q", g, target)
	}
	conn.Write([]byte("ping"))
	buf := make([]byte, 4)
	io.ReadFull(conn, buf)
	if string(buf) != "ping" {
		t.Fatalf("echo = %q", buf)
	}
}

// --- Tor control port ---------------------------------------------------------

// fakeTorControl answers a scripted set of commands and records them.
type fakeTorControl struct {
	mu   sync.Mutex
	cmds []string
}

func (f *fakeTorControl) serve(t *testing.T, c net.Conn) {
	defer c.Close()
	tp := textproto.NewConn(c)
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.cmds = append(f.cmds, line)
		f.mu.Unlock()
		// Mirror real tor: client auth keys without Flags=V3Auth are refused.
		if strings.HasPrefix(line, "ADD_ONION") && strings.Contains(line, "ClientAuthV3=") && !strings.Contains(line, "Flags=V3Auth") {
			tp.PrintfLine("512 No auth type specified")
			continue
		}
		if strings.Contains(line, "ClientAuthV3=REJECTME") {
			tp.PrintfLine("512 Failed to decode v3 client authorization")
			continue
		}
		switch {
		case line == "SETEVENTS HS_DESC":
			tp.PrintfLine("250 OK")
			// What real tor sends: our own lookup of a peer, an upload that
			// is only started, then one a directory accepted.
			tp.PrintfLine("650 HS_DESC REQUESTED %s NO_AUTH $AAAA descid", strings.Repeat("p", 56))
			tp.PrintfLine("650 HS_DESC UPLOAD %s UNKNOWN $BBBB descid", strings.Repeat("x", 56))
			tp.PrintfLine("650 HS_DESC UPLOADED %s UNKNOWN $BBBB", strings.Repeat("x", 56))
		case strings.HasPrefix(line, "AUTHENTICATE"), line == "TAKEOWNERSHIP",
			strings.HasPrefix(line, "DEL_ONION"), strings.HasPrefix(line, "ONION_CLIENT_AUTH_ADD"):
			tp.PrintfLine("250 OK")
		case line == "GETINFO status/bootstrap-phase":
			tp.PrintfLine(`250-status/bootstrap-phase=NOTICE BOOTSTRAP PROGRESS=100 TAG=done SUMMARY="Done"`)
			tp.PrintfLine("250 OK")
		case line == "GETINFO multi":
			tp.PrintfLine("250+multi=")
			tp.PrintfLine("line one")
			tp.PrintfLine("line two")
			tp.PrintfLine(".")
			tp.PrintfLine("250 OK")
		case strings.HasPrefix(line, "ADD_ONION NEW:"):
			tp.PrintfLine("250-ServiceID=%s", strings.Repeat("x", 56))
			tp.PrintfLine("250-PrivateKey=ED25519-V3:secretkeyblob")
			tp.PrintfLine("250 OK")
		case strings.HasPrefix(line, "ADD_ONION ED25519-V3:"):
			tp.PrintfLine("250-ServiceID=%s", strings.Repeat("x", 56))
			tp.PrintfLine("250 OK")
		default:
			tp.PrintfLine("510 Unrecognized command")
		}
	}
}

func startFakeControl(t *testing.T) (*torControl, *fakeTorControl) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeTorControl{}
	go func() {
		c, err := ln.Accept()
		if err == nil {
			f.serve(t, c)
		}
	}()
	cookie := filepath.Join(t.TempDir(), "cookie")
	os.WriteFile(cookie, []byte{0xde, 0xad, 0xbe, 0xef}, 0o600)
	ctrl, err := dialTorControl(context.Background(), ln.Addr().String(), cookie)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctrl.close() })
	return ctrl, f
}

func TestTorControlReplies(t *testing.T) {
	ctrl, f := startFakeControl(t)
	if f.cmds[0] != "AUTHENTICATE deadbeef" {
		t.Fatalf("auth command = %q", f.cmds[0])
	}
	v, err := ctrl.getInfo("multi")
	if err != nil || v != "line one\nline two" {
		t.Fatalf("multi-line GETINFO = %q, %v", v, err)
	}
	if _, err := ctrl.do("BOGUS"); err == nil || !strings.Contains(err.Error(), "510") {
		t.Fatalf("error reply not surfaced: %v", err)
	}
}

func TestTorPublishPersistsKeyAndClientAuth(t *testing.T) {
	ctrl, f := startFakeControl(t)
	tor := NewTor(t.TempDir(), nil)
	tor.ctrl = ctrl

	addr, err := tor.Publish(context.Background(), Publication{ID: "node", Target: "127.0.0.1:8081", ClientAuth: []string{"KEYA", "KEYB"}})
	if err != nil {
		t.Fatal(err)
	}
	if addr != strings.Repeat("x", 56)+".onion" {
		t.Fatalf("addr = %q", addr)
	}
	key, err := os.ReadFile(tor.keyPath("node"))
	if err != nil || strings.TrimSpace(string(key)) != "ED25519-V3:secretkeyblob" {
		t.Fatalf("key not persisted: %q %v", key, err)
	}
	last := lastCmd(f, "ADD_ONION")
	if strings.Count(last, "ClientAuthV3=") != 3 {
		t.Fatalf("self-check key not added: %q", last)
	}
	if !strings.Contains(last, "Flags=V3Auth") || !strings.Contains(last, "Port=80,127.0.0.1:8081") || !strings.Contains(last, "ClientAuthV3=KEYA") || !strings.Contains(last, "ClientAuthV3=KEYB") {
		t.Fatalf("ADD_ONION = %q", last)
	}

	// Re-publishing reuses the stored key and removes the old onion first.
	if _, err := tor.Publish(context.Background(), Publication{ID: "node", Target: "127.0.0.1:8081"}); err != nil {
		t.Fatal(err)
	}
	n := len(f.cmds)
	if !strings.HasPrefix(f.cmds[n-2], "DEL_ONION") || !strings.HasPrefix(f.cmds[n-1], "ADD_ONION ED25519-V3:secretkeyblob") {
		t.Fatalf("republish commands = %q", f.cmds[n-2:])
	}

	// A failed update must not take the onion offline: the old one is restored.
	if _, err := tor.Publish(context.Background(), Publication{ID: "node", Target: "127.0.0.1:8081", ClientAuth: []string{"REJECTME"}}); err == nil {
		t.Fatal("expected tor to reject the bad key")
	}
	if last := lastCmd(f, "ADD_ONION"); !strings.HasPrefix(last, "ADD_ONION ED25519-V3:") || strings.Contains(last, "REJECTME") {
		t.Fatalf("previous onion not restored, last command %q", last)
	}
	if _, ok := tor.Status().Addresses["node"]; !ok {
		t.Fatal("node onion dropped from status after failed update")
	}

	if err := tor.AuthorizeClient(strings.Repeat("y", 56)+".onion:80", "PRIV"); err != nil {
		t.Fatal(err)
	}
	if got := f.cmds[len(f.cmds)-1]; got != "ONION_CLIENT_AUTH_ADD "+strings.Repeat("y", 56)+" x25519:PRIV" {
		t.Fatalf("client auth = %q", got)
	}
	if _, err := tor.Publish(context.Background(), Publication{ID: "../evil", Target: "x"}); err == nil {
		t.Fatal("path traversal in publication id accepted")
	}
}

func lastCmd(f *fakeTorControl, prefix string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.cmds) - 1; i >= 0; i-- {
		if strings.HasPrefix(f.cmds[i], prefix) {
			return f.cmds[i]
		}
	}
	return ""
}

func TestStatusMeansReachable(t *testing.T) {
	tor := NewTor(t.TempDir(), nil)
	tor.state = StateReady
	if tor.Status().State != StateReady {
		t.Fatal("bootstrapped client with no onions should be ready")
	}
	tor.onions["node"] = &onion{serviceID: "x"}
	if st := tor.Status(); st.State != StateStarting || st.Detail == "" {
		t.Fatalf("unverified onion reported as %+v", st)
	}
	tor.reachable = true
	if st := tor.Status(); st.State != StateReady || st.Detail != "online and reachable" {
		t.Fatalf("verified onion reported as %+v", st)
	}
}

// A node counts as reachable once tor says a directory accepted its
// descriptor. One failed self-check (a single slow directory can stall it
// for two minutes) must not take that away; two in a row do.
func TestReachableFromUploadNotOneCheck(t *testing.T) {
	sid := strings.Repeat("x", 56)
	tor := NewTor(t.TempDir(), nil)
	tor.state = StateReady
	tor.onions["node"] = &onion{serviceID: sid}

	for _, line := range []string{
		"650 HS_DESC UPLOAD " + sid + " UNKNOWN $BBBB descid",                 // only started
		"650 HS_DESC UPLOADED " + strings.Repeat("p", 56) + " UNKNOWN $BBBB",  // someone else's onion
		"650 HS_DESC FAILED " + sid + " UNKNOWN $BBBB REASON=UPLOAD_REJECTED", // refused
		"650 HS_DESC", // truncated
	} {
		tor.noteDescEvent(line)
		if st := tor.Status(); st.State != StateStarting {
			t.Fatalf("%q made the node reachable: %+v", line, st)
		}
	}
	tor.noteDescEvent("650 HS_DESC UPLOADED " + sid + " UNKNOWN $BBBB")
	if st := tor.Status(); st.State != StateReady || st.Detail != "online and reachable" {
		t.Fatalf("after an accepted upload: %+v", st)
	}

	if !stillReachable(true, 1) {
		t.Error("one failed check took a published node offline")
	}
	if stillReachable(true, failsBeforeUnreachable) {
		t.Error("repeated failed checks left the node marked reachable")
	}
	if stillReachable(false, 1) {
		t.Error("a failed check made an unpublished node reachable")
	}
}

// The event watcher uses its own control connection, without taking
// ownership (closing it must never stop tor), and passes on event lines.
func TestWatchTorEvents(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f := &fakeTorControl{}
	go func() {
		c, err := ln.Accept()
		if err == nil {
			f.serve(t, c)
		}
	}()
	cookie := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(cookie, []byte{0xde, 0xad}, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 8)
	done := make(chan error, 1)
	go func() {
		done <- watchTorEvents(ctx, ln.Addr().String(), cookie, "HS_DESC", func(l string) { got <- l })
	}()
	var lines []string
	for len(lines) < 3 {
		select {
		case l := <-got:
			lines = append(lines, l)
		case <-time.After(5 * time.Second):
			t.Fatalf("events so far: %q", lines)
		}
	}
	if !strings.HasPrefix(lines[2], "650 HS_DESC UPLOADED "+strings.Repeat("x", 56)) {
		t.Fatalf("events: %q", lines)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not stop when its context ended")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if slices.Contains(f.cmds, "TAKEOWNERSHIP") {
		t.Fatalf("the event connection took ownership of tor: %q", f.cmds)
	}
}

func TestNetSignatureIgnoresVirtual(t *testing.T) {
	for _, n := range []string{"lo", "docker0", "veth12ab", "virbr0"} {
		if !ignoredInterface(n) {
			t.Errorf("%s should be ignored", n)
		}
	}
	for _, n := range []string{"wlan0", "enp1s0", "proton0", "tun0", "wg0"} {
		if ignoredInterface(n) {
			t.Errorf("%s should be watched", n)
		}
	}
	first := netSignature()
	if second := netSignature(); first != second {
		t.Fatalf("signature not stable: %q vs %q", first, second)
	}
}

// TestWatchNetworkForbidden: where reading the interfaces is refused (Android), the Tor
// transport's own address watch stops at once instead of being refused every poll.
func TestWatchNetworkForbidden(t *testing.T) {
	var calls atomic.Int32
	old, oldEvery := netInterfaces, netPollEvery
	t.Cleanup(func() { netInterfaces, netPollEvery = old, oldEvery })
	netPollEvery = time.Millisecond
	netInterfaces = func() ([]net.Interface, error) {
		calls.Add(1)
		return nil, os.NewSyscallError("netlinkrib", syscall.EACCES)
	}
	done := make(chan struct{})
	go func() {
		(&Tor{}).watchNetwork(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the watch kept polling")
	}
	if calls.Load() != 1 {
		t.Fatalf("read the interfaces %d times", calls.Load())
	}
}

func TestFieldValue(t *testing.T) {
	line := `NOTICE BOOTSTRAP PROGRESS=45 TAG=loading SUMMARY="Loading relay descriptors"`
	if fieldValue(line, "PROGRESS") != "45" || fieldValue(line, "SUMMARY") != `"Loading relay descriptors"` {
		t.Fatal("fieldValue parse failed")
	}
}

// --- Clearnet + Registry --------------------------------------------------------

func TestClearnetForwards(t *testing.T) {
	echo, _ := net.Listen("tcp", "127.0.0.1:0")
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	cn := NewClearnet("127.0.0.1:0", "")
	cn.Start(context.Background())
	defer cn.Stop()
	addr, err := cn.Publish(context.Background(), Publication{ID: "node", Target: echo.Addr().String()})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := cn.Dial(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	conn.Write([]byte("hi\n"))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	if line != "hi\n" {
		t.Fatalf("echo = %q", line)
	}
	cn.Unpublish("node")
	if _, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		t.Fatal("unpublished listener still accepting")
	}
}

func TestRegistryRouting(t *testing.T) {
	r := NewRegistry()
	r.Add(NewClearnet("127.0.0.1:0", ""))
	r.Add(NewTor(t.TempDir(), nil))
	r.Add(NewI2P("", nil))
	cases := map[string]string{
		strings.Repeat("a", 56) + ".onion": "tor",
		"abc.b32.i2p:80":                   "i2p",
		"192.168.1.2:7700":                 "clearnet",
	}
	for addr, want := range cases {
		tr, err := r.For(addr)
		if err != nil || tr.Name() != want {
			t.Errorf("For(%q) = %v, %v; want %s", addr, tr, err, want)
		}
	}
	if names := len(r.Statuses()); names != 3 {
		t.Fatalf("Statuses = %d", names)
	}
}

// Addresses and keys come from peers: only a v3 onion and a base64 key become a control
// command, and a command is always one line.
func TestTorClientAuthArguments(t *testing.T) {
	ctrl, f := startFakeControl(t)
	tor := NewTor(t.TempDir(), nil)
	tor.ctrl = ctrl
	count := func() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.cmds) }
	n := count()
	good := strings.Repeat("y", 56) + ".onion:80"
	for _, bad := range []string{
		"x x25519:AAAA\r\nGETINFO version\r\nx.onion",
		strings.Repeat("y", 55) + "\n.onion", strings.Repeat("y", 55) + " .onion", strings.Repeat("1", 56) + ".onion", "y.onion", "",
	} {
		if err := tor.AuthorizeClient(bad, "PRIV"); err == nil {
			t.Errorf("AuthorizeClient(%q) accepted", bad)
		}
		if err := tor.DeauthorizeClient(bad); err == nil {
			t.Errorf("DeauthorizeClient(%q) accepted", bad)
		}
	}
	for _, key := range []string{"", "PRIV Flags=Permanent", "PRIV\r\nGETINFO version"} {
		if err := tor.AuthorizeClient(good, key); err == nil {
			t.Errorf("key %q accepted", key)
		}
	}
	if _, err := ctrl.do("GETINFO version\r\nGETINFO config-file"); err == nil {
		t.Error("a two-line command was sent")
	}
	if got := count(); got != n {
		t.Fatalf("%d commands reached tor: %q", got-n, f.cmds[n:])
	}
	if len(tor.clientKeys) != 0 {
		t.Fatalf("remembered %v", tor.clientKeys)
	}
}

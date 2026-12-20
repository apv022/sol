package daemon

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/internal/sysdns"
)

// fakeResolver answers every query on ip:port (UDP and TCP) with one A record, mark. With tc set,
// UDP answers are truncated (TC, no records) and only TCP carries the record, as a public
// resolver does for an answer too big for the client's buffer.
type fakeResolver struct {
	udp  *net.UDPConn
	tcp  *net.TCPListener
	hits atomic.Int32
}

func startFakeResolver(t *testing.T, ip string, port int, mark [4]byte, tc bool) *fakeResolver {
	t.Helper()
	u, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(ip), Port: port})
	if err != nil {
		t.Skipf("cannot listen on %s:%d: %v", ip, port, err)
	}
	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP(ip), Port: port})
	if err != nil {
		u.Close()
		t.Skipf("cannot listen on tcp %s:%d: %v", ip, port, err)
	}
	f := &fakeResolver{udp: u, tcp: l}
	answer := func(q []byte, full bool) []byte {
		a := append([]byte(nil), q...)
		a[2] |= 0x80
		a[3] = 0x80
		if !full {
			a[2] |= 0x02
			return a
		}
		binary.BigEndian.PutUint16(a[6:8], 1)
		return append(a, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, mark[0], mark[1], mark[2], mark[3])
	}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := u.ReadFromUDP(buf)
			if err != nil {
				return
			}
			f.hits.Add(1)
			_, _ = u.WriteToUDP(answer(buf[:n], !tc), from)
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			var h [2]byte
			if _, err := c.Read(h[:]); err == nil {
				q := make([]byte, binary.BigEndian.Uint16(h[:]))
				if _, err := c.Read(q); err == nil {
					a := answer(q, true)
					_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
				}
			}
			c.Close()
		}
	}()
	t.Cleanup(func() { u.Close(); l.Close() })
	return f
}

func dnsQuery(id uint16) []byte {
	q := []byte{byte(id >> 8), byte(id), 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	q = append(q, 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 4, 't', 'e', 's', 't', 0, 0, 1, 0, 1)
	return q
}

func answerMark(t *testing.T, a []byte) [4]byte {
	t.Helper()
	if len(a) < 4 || a[2]&0x02 != 0 {
		t.Fatalf("answer truncated or short: % x", a)
	}
	return [4]byte(a[len(a)-4:])
}

// TestVPNDNSFollowsNetworkChange: Android's VPN resolver forwards other names to the resolvers
// the shell writes for the current network (the dns-servers file it rewrites on every change),
// not to the ones captured when the VPN was handed over. Wi-Fi to cellular must not leave every
// public lookup going to a resolver that is no longer reachable.
func TestVPNDNSFollowsNetworkChange(t *testing.T) {
	port := 20000 + int(time.Now().UnixNano()%20000)
	old := vpnDNSPort
	vpnDNSPort = uint16(port)
	t.Cleanup(func() { vpnDNSPort = old })
	wifi := startFakeResolver(t, "127.0.0.2", port, [4]byte{192, 0, 2, 1}, false)
	startFakeResolver(t, "127.0.0.3", port, [4]byte{192, 0, 2, 2}, false)
	file := filepath.Join(t.TempDir(), "dns-servers")
	if err := os.WriteFile(file, []byte("127.0.0.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(sysdns.FileEnv, file)
	sn := &solnetNet{}
	handed := []netip.AddrPort{netip.AddrPortFrom(netip.MustParseAddr("127.0.0.2"), uint16(port))}
	sn.upstream.Store(&handed)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := sn.forwardDNS(ctx, dnsQuery(1))
	if err != nil || answerMark(t, a) != [4]byte{192, 0, 2, 1} {
		t.Fatalf("on wifi: % x %v", a, err)
	}
	// The network changes: the shell rewrites the file; the Wi-Fi resolver is gone.
	wifi.udp.Close()
	wifi.tcp.Close()
	if err := os.WriteFile(file, []byte("127.0.0.3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err = sn.forwardDNS(ctx, dnsQuery(2))
	if err != nil || answerMark(t, a) != [4]byte{192, 0, 2, 2} {
		t.Fatalf("after the change: % x %v (still asking the old network's resolver?)", a, err)
	}
	// No network: an empty file means no resolver at all, not the stale handed-over one.
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if a, err := sn.forwardDNS(ctx, dnsQuery(3)); err == nil {
		t.Fatalf("answered with no network: % x", a)
	}
}

// TestVPNDNSTruncatedRetriesTCP: an upstream that truncates over UDP is asked again over TCP,
// so the stub gets the whole answer from the resolver.
func TestVPNDNSTruncatedRetriesTCP(t *testing.T) {
	port := 20000 + int(time.Now().UnixNano()%20000) + 1
	old := vpnDNSPort
	vpnDNSPort = uint16(port)
	t.Cleanup(func() { vpnDNSPort = old })
	startFakeResolver(t, "127.0.0.4", port, [4]byte{192, 0, 2, 4}, true)
	file := filepath.Join(t.TempDir(), "dns-servers")
	_ = os.WriteFile(file, []byte("127.0.0.4\n"), 0o600)
	t.Setenv(sysdns.FileEnv, file)
	sn := &solnetNet{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := sn.forwardDNS(ctx, dnsQuery(9))
	if err != nil || answerMark(t, a) != [4]byte{192, 0, 2, 4} {
		t.Fatalf("truncated answer not completed over TCP: % x %v", a, err)
	}
}

// TestVPNDNSDeadFirstServer: a first resolver that never answers does not hold every lookup
// for its whole timeout; the next one is asked shortly after.
func TestVPNDNSDeadFirstServer(t *testing.T) {
	port := 20000 + int(time.Now().UnixNano()%20000) + 2
	old := vpnDNSPort
	vpnDNSPort = uint16(port)
	t.Cleanup(func() { vpnDNSPort = old })
	dead, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.5"), Port: port}) // reads nothing
	if err != nil {
		t.Skip(err)
	}
	defer dead.Close()
	startFakeResolver(t, "127.0.0.6", port, [4]byte{192, 0, 2, 6}, false)
	file := filepath.Join(t.TempDir(), "dns-servers")
	_ = os.WriteFile(file, []byte("127.0.0.5\n127.0.0.6\n"), 0o600)
	t.Setenv(sysdns.FileEnv, file)
	sn := &solnetNet{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	a, err := sn.forwardDNS(ctx, dnsQuery(5))
	if err != nil || answerMark(t, a) != [4]byte{192, 0, 2, 6} {
		t.Fatalf("% x %v", a, err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("a dead first resolver held the lookup for %v", took)
	}
}

func TestVPNReconcileOnSolnetToggle(t *testing.T) {
	t.Setenv("SOL_ANDROID_SHELL", "1")
	d := testDaemon(t)
	on, off := true, false
	for i, step := range []struct {
		enabled, system *bool
		want            bool
	}{
		{&on, &on, true}, {&off, nil, false}, {&on, nil, true}, {nil, &off, false},
	} {
		cursor, err := d.events.cursor("")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.setSolnet(step.enabled, nil, step.system, false); err != nil {
			t.Fatal(err)
		}
		events, _, _ := d.events.since(cursor)
		var got []string
		for _, ev := range events {
			if ev.kind == "solnet_vpn" {
				got = append(got, string(ev.data))
			}
		}
		// Only Linux (including the Android shell) implements the handoff.
		if runtime.GOOS != "linux" && runtime.GOOS != "android" {
			if len(got) != 0 || d.solnetVPNStatus() != nil || d.vpnExitWanted() {
				t.Fatalf("unexpected VPN on %s: %v", runtime.GOOS, got)
			}
			continue
		}
		want := "off"
		if step.want {
			want = "private"
		}
		var wish solnetVPN
		if len(got) != 1 || json.Unmarshal([]byte(got[0]), &wish) != nil || wish.Want != want {
			t.Fatalf("step %d got %v want %s", i, got, want)
		}
	}
}

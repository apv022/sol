package sysdns

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServersParsesAndSkips(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dns")
	os.WriteFile(p, []byte("192.0.2.53\n\nnot-an-ip\n0.0.0.0\nfe80::1%wlan0\n 2001:db8::53 \n"), 0o600)
	got, err := Servers(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"192.0.2.53", "fe80::1%wlan0", "2001:db8::53"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestServersMissingOrEmpty(t *testing.T) {
	dir := t.TempDir()
	if _, err := Servers(filepath.Join(dir, "absent")); !errors.Is(err, ErrNoServers) {
		t.Fatalf("missing file: %v", err)
	}
	p := filepath.Join(dir, "empty")
	os.WriteFile(p, []byte("junk\n"), 0o600)
	if _, err := Servers(p); !errors.Is(err, ErrNoServers) {
		t.Fatalf("empty file: %v", err)
	}
}

func TestInstallWithoutEnvLeavesResolver(t *testing.T) {
	t.Setenv(FileEnv, "")
	before := net.DefaultResolver
	if Install() || net.DefaultResolver != before {
		t.Fatal("Install changed the resolver without " + FileEnv)
	}
}

// A fake DNS server on loopback answers A queries; the resolver must find it only through the
// file, never through /etc/resolv.conf, and follow the file when it changes.
func TestResolverUsesFileServers(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback UDP:", err)
	}
	defer pc.Close()
	go serveA(pc, [4]byte{198, 51, 100, 7})
	// Port 53 is privileged, so the test dials the fake server's real port via a wrapping dialer.
	_, port, _ := net.SplitHostPort(pc.LocalAddr().String())
	p := filepath.Join(t.TempDir(), "dns")
	r := Resolver(p)
	inner := r.Dial
	r.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := inner(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		c.Close()
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(host, port))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := r.LookupHost(ctx, "github.com"); err == nil || !errors.Is(err, ErrNoServers) && !isNoServers(err) {
		t.Fatalf("lookup before the platform named servers: %v", err)
	}
	os.WriteFile(p, []byte("127.0.0.1\n"), 0o600)
	addrs, err := r.LookupHost(ctx, "github.com")
	if err != nil || len(addrs) != 1 || addrs[0] != "198.51.100.7" {
		t.Fatalf("lookup through the file's server: %v %v", addrs, err)
	}
}

func isNoServers(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.Err == ErrNoServers.Error()
}

// serveA answers every A query with ip and every other query with no records. It parses only
// what a stub resolver sends: a 12-byte header and one question.
func serveA(pc net.PacketConn, ip [4]byte) {
	buf := make([]byte, 1500)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		q := buf[:n]
		if n < 17 {
			continue
		}
		end := 12
		for end < n && q[end] != 0 {
			end += int(q[end]) + 1
		}
		end += 5 // the root label, then type and class
		if end > n {
			continue
		}
		isA := q[end-4] == 0 && q[end-3] == 1
		out := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, q[12:end]...)
		if isA {
			out[7] = 1
			out = append(out, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, ip[0], ip[1], ip[2], ip[3])
		}
		pc.WriteTo(out, from)
	}
}

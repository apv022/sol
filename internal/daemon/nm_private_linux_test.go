package daemon

import (
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

func TestNMActivationDenial(t *testing.T) {
	for _, msg := range []string{"permission", "uplink", "resolver", "conflict", "1", "timeout"} {
		t.Run(msg, func(t *testing.T) {
			pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET, 0)
			if err != nil {
				t.Fatal(err)
			}
			in, out := os.NewFile(uintptr(pair[0]), "test"), os.NewFile(uintptr(pair[1]), "test")
			defer out.Close()
			c, err := net.FileConn(in)
			in.Close()
			if err != nil {
				t.Fatal(err)
			}
			r := nmRouter{control: c.(*net.UnixConn), done: make(chan struct{})}
			close(r.done)
			if msg != "timeout" {
				if _, err := out.Write([]byte(msg)); err != nil {
					t.Fatal(err)
				}
			}
			c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			dev, _, _, err := r.receive(netip.MustParseAddr("fd01::123"))
			if dev != nil || err == nil || r.control != nil {
				t.Fatal("failed activation retained a session")
			}
			if msg == "permission" && !strings.Contains(err.Error(), "denied") {
				t.Fatal(err)
			}
		})
	}
}

func TestNMTimeoutStopsAdapter(t *testing.T) {
	if os.Getenv("SOL_TEST_LATE_ADAPTER") == "1" {
		time.Sleep(10 * time.Second)
		return
	}
	pair, e := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET, 0)
	if e != nil {
		t.Fatal(e)
	}
	f := os.NewFile(uintptr(pair[0]), "control")
	defer syscall.Close(pair[1])
	conn, e := net.FileConn(f)
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestNMTimeoutStopsAdapter$")
	cmd.Env = append(os.Environ(), "SOL_TEST_LATE_ADAPTER=1")
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	r := nmRouter{control: conn.(*net.UnixConn), adapter: cmd.Process, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(r.done) }()
	conn.SetReadDeadline(time.Now().Add(-time.Second))
	if _, _, _, e := r.receive(netip.MustParseAddr("fd01::123")); e == nil {
		t.Fatal("expected timeout")
	}
	select {
	case <-r.done:
		if r.control != nil || r.adapter != nil || cmd.ProcessState.Success() {
			t.Fatal("late activation still possible")
		}
	default:
		t.Fatal("timed out without reaping adapter")
	}
}

type testNMDevice struct {
	tun.Device
	closed chan struct{}
}

func (d *testNMDevice) Close() error { close(d.closed); return nil }
func TestNMDeviceTracksScope(t *testing.T) {
	raw := &testNMDevice{closed: make(chan struct{})}
	done := make(chan struct{})
	d := trackNMDevice(raw, done)
	close(done)
	select {
	case <-raw.closed:
	case <-time.After(time.Second):
		t.Fatal("adapter exit left the host attached")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNMLostScopeStatus(t *testing.T) {
	d := testDaemon(t)
	on := true
	if _, err := d.setSolnet(&on, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	sn, _ := d.solnetNow()
	if sn == nil {
		t.Fatal("missing network")
	}
	// Simulate loss without creating a real host interface.
	d.SetSolnetRouter(&unavailableNM{})
	d.trMu.Lock()
	d.cfg.SolnetSystem = true
	d.trMu.Unlock()
	sn.setSys(sysState{name: "sol0", native: true, resolver: "systemd-resolved"})
	st := d.solnetStatus()
	if st.Routing != "user" || st.Authorization != "" || st.DNSAction != "" || !strings.Contains(st.SystemError, "NetworkManager") {
		t.Fatalf("unexpected recovery advice %+v", st)
	}
}

type unavailableNM struct{}

func (*unavailableNM) Up(netip.Addr, netip.Prefix, netip.Addr) (tun.Device, string, string, error) {
	return nil, "", "", os.ErrPermission
}
func (*unavailableNM) Down(string) {}

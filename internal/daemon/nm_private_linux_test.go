package daemon

import (
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNMActivationDenial(t *testing.T) {
	for _, msg := range []string{"permission", "resolver", "conflict", "1", "timeout"} {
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

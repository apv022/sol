package netstack

import (
	"errors"
	"net/netip"
	"os"
	"testing"
	"time"
)

// Close while there is outbound traffic and no reader, as during VPN replacement.
func TestCloseWhileSending(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.1")
	dev, n, err := CreateNetTUN([]netip.Addr{ip}, 1280)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	sock, err := n.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("192.0.2.2:53"))
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	wrote := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 100 {
			_, err := sock.Write([]byte("packet"))
			if i == 0 {
				close(wrote)
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-wrote:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked producer")
	}
	dev.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("writer did not stop")
	}
	if _, err := dev.Read([][]byte{make([]byte, 1280)}, []int{0}, 0); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}

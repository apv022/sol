//go:build linux && !android

package daemon

import (
	"net/netip"
	"strings"
	"testing"
)

func TestHomeTUNTuple(t *testing.T) {
	host := netip.MustParseAddr("fd12:3456:789a::1234")
	resolver := netip.MustParseAddr("fd12:3456:789a::53")
	for _, tc := range []struct {
		name, remote, local string
		want                bool
	}{
		{"configured endpoints", "[fd12:3456:789a::1234]:50000", "[fd12:3456:789a::53]:80", true},
		{"different local interface", "[fd12:3456:789a::1234]:50000", "[fd12:3456:789a::54]:80", false},
		{"different client", "[fd12:3456:789a::1235]:50000", "[fd12:3456:789a::53]:80", false},
		{"loopback proxy", "[::1]:50000", "[::1]:80", false},
		{"resolver port", "[fd12:3456:789a::1234]:50000", "[fd12:3456:789a::53]:53", false},
		{"missing source port", "[fd12:3456:789a::1234]:0", "[fd12:3456:789a::53]:80", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := homeTUNTuple(netip.MustParseAddrPort(tc.remote), netip.MustParseAddrPort(tc.local), host, resolver); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

func TestHomeSocketMatchesUID(t *testing.T) {
	const header = "sl local_address rem_address st tx_queue tr retrnsmt uid timeout inode\n"
	const row = "0: 563412FD00009A780000000034120000:C350 563412FD00009A780000000053000000:0050 "
	var addr = func(s string) netip.AddrPort {
		a, ok := parseProcAddr(s)
		if !ok {
			t.Fatalf("invalid fixture address %s", s)
		}
		return a
	}
	remote := addr("563412FD00009A780000000034120000:C350")
	local := addr("563412FD00009A780000000053000000:0050")
	for _, tc := range []struct {
		name, contents string
		want           bool
	}{
		{"own live socket", row + "01 0 0 0 1000 0 10\n", true},
		{"different user", row + "01 0 0 0 1001 0 10\n", false},
		{"closed row", row + "06 0 0 0 1000 0 10\n", false},
		{"missing or unreadable row", "", false},
		{"unknown owner", row + "01 0 0 0 unknown 0 10\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := homeSocketMatchesUID(strings.NewReader(header+tc.contents), remote, local, 1000); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

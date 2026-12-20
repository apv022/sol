//go:build linux && !android

package daemon

import (
	"io"
	"net"
	"net/netip"
	"os"
)

// sameHomeTUNUser checks the original kernel client of a connection accepted by
// the host-only Solnet TUN Home listener. Call this only on the actual accepted
// connection from that listener, never on proxy traffic or on address data from
// an HTTP header. This is a separate proof from loopback same-user detection.
func sameHomeTUNUser(c net.Conn, host, resolver netip.Addr) bool {
	remote, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return false
	}
	local, err := netip.ParseAddrPort(c.LocalAddr().String())
	if err != nil || !homeTUNTuple(remote, local, host, resolver) {
		return false
	}
	f, err := os.Open("/proc/net/tcp6")
	if err != nil {
		return false
	}
	defer f.Close()
	return homeSocketMatchesUID(f, remote, local, uint32(os.Getuid()))
}

func homeTUNTuple(remote, local netip.AddrPort, host, resolver netip.Addr) bool {
	p := netip.PrefixFrom(host, 48)
	return host.Is6() && host.Zone() == "" && netip.MustParsePrefix("fd00::/8").Contains(host) &&
		host != resolver && p.Contains(resolver) &&
		remote.Addr() == host && remote.Port() != 0 &&
		local.Addr() == resolver && (local.Port() == 80 || local.Port() == 443)
}

func homeSocketMatchesUID(table io.Reader, remote, local netip.AddrPort, uid uint32) bool {
	owner, found := parseProcNetUID(table, remote, local)
	return found && owner == uid
}

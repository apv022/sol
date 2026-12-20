//go:build !linux || android

package daemon

import (
	"net"
	"net/netip"
)

func sameHomeTUNUser(net.Conn, netip.Addr, netip.Addr) bool { return false }

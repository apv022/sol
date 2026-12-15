// Package sysdns gives the node the platform's DNS servers where Go cannot find them itself.
//
// Sol's Android node is built with CGO_ENABLED=0, so Go's own resolver is the only one. It reads
// /etc/resolv.conf, which Android does not have, and falls back to 127.0.0.1:53 and [::1]:53,
// where nothing listens: every clearnet name lookup fails (update checks, APK downloads). The
// Android shell knows the default network's DNS servers (LinkProperties) and writes them, one
// address per line, to the file named by FileEnv whenever they change. Install points Go's
// default resolver at that file. The file is read on each lookup, so a network change needs no
// restart and nothing polls it.
//
// Invariants: with FileEnv unset, Install changes nothing (desktop keeps its system resolver).
// Only addresses from the file are dialled, always on port 53; the query and its answer are
// Go's own, so a lookup never goes anywhere the platform did not name.
package sysdns

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
)

// FileEnv names the environment variable that holds the path of the DNS servers file.
const FileEnv = "SOL_DNS_SERVERS_FILE"

// maxServers bounds what is read from the file; a network seldom has more than four.
const maxServers = 8

// ErrNoServers is returned for a lookup while the platform has reported no DNS servers.
var ErrNoServers = errors.New("no DNS servers from the platform (is there a network?)")

// Install points net.DefaultResolver at the servers in the file named by FileEnv. It reports
// whether it did; without FileEnv it leaves the resolver alone.
func Install() bool {
	path := os.Getenv(FileEnv)
	if path == "" {
		return false
	}
	net.DefaultResolver = Resolver(path)
	return true
}

// Resolver returns a pure-Go resolver whose queries go to the servers listed in path.
// Successive dials rotate through the servers, so Go's retry after a timeout tries the next one.
func Resolver(path string) *net.Resolver {
	var next atomic.Uint32
	var d net.Dialer
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			servers, err := Servers(path)
			if err != nil {
				return nil, err
			}
			i := int(next.Add(1)-1) % len(servers)
			return d.DialContext(ctx, network, net.JoinHostPort(servers[i], "53"))
		},
	}
}

// Servers reads the server addresses in path: one IP per line, an IPv6 zone allowed, anything
// else skipped. It returns ErrNoServers when none are left.
func Servers(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoServers
		}
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() && len(out) < maxServers {
		s := strings.TrimSpace(sc.Text())
		if a, err := netip.ParseAddr(s); err == nil && !a.IsUnspecified() {
			out = append(out, a.String())
		}
	}
	if len(out) == 0 {
		return nil, ErrNoServers
	}
	return out, nil
}

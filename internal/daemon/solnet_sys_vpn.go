//go:build linux

package daemon

// On Android (the Sol app's shell: SOL_ANDROID_SHELL=1, whichever GOOS built the node; the
// emulator's x86_64 node is a linux/amd64 binary) an app can create an interface only through
// VpnService, which needs the user's
// consent in an activity. The Sol app (android/ SolnetVpn) asks, establishes the VPN with only
// my /48 routed and the resolver address as its DNS, and hands the interface's file descriptor
// to the node over a Unix socket in the node's private data dir (solnet-vpn.sock). The node
// accepts it only from its own OS user (the app's uid), attaches it (attachVPN) and answers.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"

	"golang.zx2c4.com/wireguard/tun"
)

// androidRouter waits for the VPN service: Up is pending until it hands the interface over.
type androidRouter struct{}

// Up is pending: the interface comes from the VPN service (attachVPN).
func (androidRouter) Up(netip.Addr, netip.Prefix, netip.Addr) (tun.Device, string, string, error) {
	return nil, "", "", errSolnetPending
}

// Down: closing the device ends the VPN's interface; the app stops its service.
func (androidRouter) Down(string) {}

// SolnetVPNSocket is the socket the Sol app hands the VPN interface to, in the data dir.
const SolnetVPNSocket = "solnet-vpn.sock"

// startSolnetVPN listens for the VPN service's interface until the daemon stops.
func (d *Daemon) startSolnetVPN() {
	if !androidShell() {
		d.listenSetup()
		return
	}
	path := filepath.Join(d.dir, SolnetVPNSocket)
	_ = os.Remove(path)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		d.log.Warn("solnet: no VPN socket", "err", err)
		return
	}
	_ = os.Chmod(path, 0o600)
	go func() { <-d.ctx.Done(); ln.Close() }()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			c, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			d.vpnHandoff(c)
		}
	}()
}

// vpnHandoff takes one interface: a JSON line {"dns": ["1.1.1.1", ...]} with the fd attached.
func (d *Daemon) vpnHandoff(c *net.UnixConn) {
	defer c.Close()
	answer := func(err error) {
		out := map[string]any{"ok": err == nil}
		if err != nil {
			out["error"] = err.Error()
		}
		_ = json.NewEncoder(c).Encode(out)
	}
	if !sameUID(c) {
		d.log.Info("solnet: refused a VPN handoff from another user")
		return // rule 7: nothing to a refused connection
	}
	buf, oob := make([]byte, 4096), make([]byte, syscall.CmsgSpace(4))
	n, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		return
	}
	fd := -1
	if msgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
		for _, m := range msgs {
			if fds, err := syscall.ParseUnixRights(&m); err == nil && len(fds) > 0 {
				fd = fds[0]
				for _, extra := range fds[1:] {
					syscall.Close(extra)
				}
			}
		}
	}
	if fd < 0 {
		answer(errors.New("no interface was attached"))
		return
	}
	var in struct {
		DNS []string `json:"dns"`
	}
	line, _ := bufio.NewReader(bytes.NewReader(buf[:n])).ReadBytes('\n')
	_ = json.Unmarshal(line, &in)
	var ups []netip.AddrPort
	for _, s := range in.DNS {
		if a, err := netip.ParseAddr(s); err == nil {
			ups = append(ups, netip.AddrPortFrom(a.Unmap(), vpnDNSPort))
		}
	}
	dev, _, err := tun.CreateUnmonitoredTUNFromFD(fd)
	if err != nil {
		syscall.Close(fd)
		answer(err)
		return
	}
	answer(d.attachVPN(dev, ups))
}

// androidShell reports whether the node runs under the Sol Android app.
func androidShell() bool { return os.Getenv("SOL_ANDROID_SHELL") == "1" || isAndroid() }

// sameUID reports whether the peer of c runs as this process's user (the Sol app's uid).
func sameUID(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	_ = raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		ok = err == nil && int(cred.Uid) == os.Getuid()
	})
	return ok
}

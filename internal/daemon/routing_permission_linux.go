//go:build linux

package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// NetworkSetupSocket accepts only a local root helper. It cannot request
// elevation, run commands on behalf of the sender, or change Sol settings.
const NetworkSetupSocket = "network-setup.sock"

// UsesResolvedStub restricts the legacy terminal handoff to installations
// already wired to resolved. It must never start an unrelated resolver.
func UsesResolvedStub() bool {
	path, err := filepath.EvalSymlinks("/etc/resolv.conf")
	return err == nil && (path == "/run/systemd/resolve/stub-resolv.conf" || path == "/usr/lib/systemd/resolv.conf")
}

func routingBroker() string {
	if androidShell() || managedNetwork() != nil || !UsesResolvedStub() {
		return ""
	}
	return "sudo"
}

func splitAction() string { return routingBroker() }

func (d *Daemon) listenSetup() {
	// A managed instance already has an exclusive, role-scoped channel.
	// Do not expose a competing legacy root handoff.
	if os.Geteuid() == 0 || managedNetwork() != nil {
		return
	}
	path := filepath.Join(d.dir, NetworkSetupSocket)
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(path)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		d.log.Warn("private routing setup socket unavailable", "err", err)
		return
	}
	if err = os.Chmod(path, 0600); err != nil {
		ln.Close()
		return
	}
	go func() { <-d.ctx.Done(); ln.Close() }()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			c, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			d.receiveSetup(c)
			c.Close()
		}
	}()
}

func (d *Daemon) receiveSetup(c *net.UnixConn) {
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	root := false
	if err = raw.Control(func(fd uintptr) {
		cred, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		root = e == nil && cred.Uid == 0
	}); err != nil || !root {
		return
	}
	st := d.solnetStatus()
	sn, _ := d.solnetNow()
	if sn == nil || !st.Enabled || !st.System || st.Address != sn.addr.String() {
		return
	}
	op := "create"
	if st.Routing == "system" && st.Interface == solnetIfName && st.DNSAction == "sudo" {
		op = "repair"
	} else if st.Authorization != "sudo" {
		return
	}
	c.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err = fmt.Fprintln(c, op, st.Address); err != nil {
		return
	}
	buf, oob := make([]byte, 1), make([]byte, syscall.CmsgSpace(4))
	n, on, flags, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		return
	}
	var fds []int
	msgs, err := syscall.ParseSocketControlMessage(oob[:on])
	for _, m := range msgs {
		rights, e := syscall.ParseUnixRights(&m)
		if e == nil {
			fds = append(fds, rights...)
		}
	}
	defer func() {
		for _, fd := range fds {
			syscall.Close(fd)
		}
	}()
	if err != nil || n != 1 || flags&syscall.MSG_CTRUNC != 0 {
		return
	}
	defer d.emitStatus()
	d.snMu.Lock()
	defer d.snMu.Unlock()
	d.trMu.Lock()
	wanted := d.cfg.Solnet && d.cfg.SolnetSystem
	d.trMu.Unlock()
	if d.sn != sn || !wanted {
		return
	}
	switch op {
	case "create":
		if buf[0] != 'C' || len(fds) != 1 || sn.stack.HostAttached() {
			return
		}
		syscall.CloseOnExec(fds[0])
		dev, name, e := tun.CreateUnmonitoredTUNFromFD(fds[0])
		if e != nil {
			return
		}
		fds = nil
		if name != solnetIfName {
			dev.Close()
			return
		}
		if sn.stack.AttachHost(dev) != nil {
			return
		}
	case "repair":
		if buf[0] != 'R' || len(fds) != 0 || !sn.stack.HostAttached() {
			return
		}
	}
	result := checkLinuxRoute(d.ctx, st.DNS, false)
	sn.setSys(sysState{name: solnetIfName, resolver: result})
	if result == "systemd-resolved" {
		fmt.Fprintln(c, "verified")
	}
}

func checkLinuxRoute(parent context.Context, dns string, dnsmasq bool) string {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	run := func(tool string, args ...string) (string, error) {
		path, err := lookTool(tool)
		if err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
		out, err := cmd.Output()
		return string(out), err
	}
	out, err := run("ip", "-6", "route", "get", dns)
	if err != nil || !strings.Contains(" "+strings.Join(strings.Fields(out), " ")+" ", " dev sol0 ") {
		return "Private route through sol0 was not confirmed"
	}
	if dnsmasq {
		cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", nmPrivate, "--check-dnsmasq", dns)
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
		if cmd.Run() != nil {
			return "NetworkManager dnsmasq scope changed. Use Open without DNS and reconnect private routing"
		}
		return verifySystemLookup(dns, "dnsmasq", run)
	}
	if !UsesResolvedStub() {
		return privateDNSHelp
	}
	for key, want := range map[string]string{"domain": "~sol", "default-route": "no", "dns": dns} {
		out, err := run("resolvectl", key, solnetIfName)
		_, value, ok := strings.Cut(strings.TrimSpace(out), ": ")
		if err != nil || !ok || value != want {
			return "Private DNS settings are missing or changed. Review the active resolver and reconnect private routing"
		}
	}
	return verifySplit(dns, run)
}

func (d *Daemon) checkPrivateRoute(r *http.Request) (any, error) {
	st := d.solnetStatus()
	if st.Interface != solnetIfName || st.Routing != "system" {
		return nil, errors.New("System routing is off. Check the resolver in Devices or choose Services → Open without DNS")
	}
	sn, _ := d.solnetNow()
	result := checkLinuxRoute(r.Context(), st.DNS, st.Resolver == "dnsmasq")
	d.snMu.Lock()
	if sn == nil || sn != d.sn || !sn.stack.HostAttached() || st.Address != sn.addr.String() {
		d.snMu.Unlock()
		return nil, errors.New("Private interface changed during check")
	}
	sn.mu.Lock()
	sn.sys.resolver = result
	sn.mu.Unlock()
	d.snMu.Unlock()
	d.emitStatus()
	st.Resolver = result
	if !privateNamesReady(result) {
		return nil, errors.New(result)
	}
	return st, nil
}

func verifySplit(dns string, run func(string, ...string) (string, error)) string {
	out, err := run("resolvectl", "query", "--interface=sol0", "--type=AAAA", "home.sol.")
	if err != nil || !hasWord(out, dns) {
		return "split DNS applied but resolved did not confirm home.sol on sol0"
	}
	return verifySystemLookup(dns, "systemd-resolved", run)
}

func verifySystemLookup(dns, resolver string, run func(string, ...string) (string, error)) string {
	out, err := run("getent", "ahostsv6", "home.sol.")
	if err != nil || len(strings.Fields(out)) == 0 {
		return "The system lookup failed. Check NSS integration or use Open without DNS"
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != dns {
			return "system lookup returned an unexpected home.sol address"
		}
	}
	return resolver
}

func hasWord(output, expected string) bool {
	for _, v := range strings.Fields(output) {
		if v == expected {
			return true
		}
	}
	return false
}

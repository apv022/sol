//go:build linux

package daemon

// On Android (the Sol app's shell: SOL_ANDROID_SHELL=1, whichever GOOS built the node; the
// emulator's x86_64 node is a linux/amd64 binary) an app can create an interface only through
// VpnService, which needs the user's consent in an activity. The Sol app (android/ SolnetVpn)
// asks, establishes the VPN the node wants (solnet_vpn.go: private or exit mode) and hands the
// interface's file descriptor to the node over a Unix socket in the node's private data dir
// (solnet-vpn.sock). The node accepts it only from its own OS user (the app's uid), attaches it
// and answers.
//
// The handoff (design/SOLNET.md "Android VPN handoff"): one JSON line with the descriptor
// attached by SCM_RIGHTS, then one JSON line back.
//
//	v1 (shells before exit mode): {"dns":["192.0.2.53", ...]}                  -> a private-mode VPN
//	v2:                            {"v":2,"mode":"private"|"exit","dns":[...]}
//	answer:                        {"ok":true,"mode":"private"} or {"ok":false,"error":"..."}
//
// "dns" lists the phone's resolvers at handoff; new shells use platform DNS, older ones
// prefer the current dns-servers file (solnet_vpn_dns.go). An unknown version or mode is refused, and the descriptor
// is closed.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/solnet"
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

// VPN modes of the handoff and of solnetVPN.
const (
	vpnPrivate = "private"
	vpnExit    = "exit"
)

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
	d.vpn.mu.Lock()
	d.vpn.listen = true
	d.vpn.mu.Unlock()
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
	d.solnetVPNSync()
}

// vpnHello is the handoff's JSON line.
type vpnHello struct {
	V    int      `json:"v"`
	Mode string   `json:"mode"`
	DNS  []string `json:"dns"`
}

// parseVPNHello reads the handoff line: a v1 line is a private-mode VPN.
func parseVPNHello(line []byte) (vpnHello, error) {
	var h vpnHello
	if err := json.Unmarshal(line, &h); err != nil {
		return h, errors.New("the VPN handoff is not JSON")
	}
	switch h.V {
	case 0, 1:
		h.Mode = vpnPrivate
	case 2:
		if h.Mode != vpnPrivate && h.Mode != vpnExit {
			return h, errors.New("unknown VPN mode")
		}
	default:
		return h, errors.New("unsupported VPN handoff version")
	}
	return h, nil
}

// vpnHandoff takes one interface: a JSON line (vpnHello) with the fd attached.
func (d *Daemon) vpnHandoff(c *net.UnixConn) {
	defer c.Close()
	answer := func(mode string, err error) {
		out := map[string]any{"ok": err == nil}
		if err != nil {
			out["error"] = err.Error()
		} else {
			out["mode"] = mode
		}
		_ = json.NewEncoder(c).Encode(out)
	}
	if !sameUID(c) {
		d.log.Info("solnet: refused a VPN handoff from another user")
		return // rule 7: nothing to a refused connection
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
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
		answer("", errors.New("no interface was attached"))
		return
	}
	line, _ := bufio.NewReader(bytes.NewReader(buf[:n])).ReadBytes('\n')
	hello, err := parseVPNHello(bytes.TrimSpace(line))
	if err != nil {
		syscall.Close(fd)
		answer("", err)
		return
	}
	var ups []netip.AddrPort
	for _, s := range hello.DNS {
		if a, err := netip.ParseAddr(s); err == nil {
			ups = append(ups, netip.AddrPortFrom(a.Unmap(), vpnDNSPort))
		}
	}
	dev, _, err := tun.CreateUnmonitoredTUNFromFD(fd)
	if err != nil {
		syscall.Close(fd)
		answer("", err)
		return
	}
	answer(hello.Mode, d.attachVPN(dev, ups, hello.Mode))
}

// vpnDevice is an attached VPN interface: its Close (by the stack when it detaches, or after the
// OS took the interface away) tells the node it no longer holds that mode.
type vpnDevice struct {
	tun.Device
	once    sync.Once
	onClose func()
}

// Close closes the interface once and reports it gone.
func (v *vpnDevice) Close() error {
	var err error
	v.once.Do(func() {
		err = v.Device.Close()
		v.onClose()
	})
	return err
}

// attachVPN takes the interface Android's VPN service handed over, built for mode, with the
// phone's resolvers at that moment for names that are not .sol.
func (d *Daemon) attachVPN(dev tun.Device, upstream []netip.AddrPort, mode string) error {
	d.snMu.Lock()
	sn := d.sn
	if sn == nil {
		d.snMu.Unlock()
		dev.Close()
		return errors.New("Solnet is off on this device")
	}
	// A stale descriptor must never reverse Off or replace a full capture with a private one.
	wish := d.solnetVPNStatus()
	if wish == nil || wish.Want != mode || !wish.Solnet {
		d.snMu.Unlock()
		dev.Close()
		return errors.New("VPN mode no longer requested")
	}
	var err error
	vd := &vpnDevice{Device: dev}
	vd.onClose = func() { d.vpnDetached(vd) }
	sn.upstream.Store(&upstream)
	sn.stack.DetachHost()
	if err = sn.stack.AttachHost(vd); err == nil {
		sn.setSys(sysState{name: "vpn", resolver: "vpn"})
		d.vpnSetAttached(vd, mode)
		// Consent can arrive after startup recovery timed out.
		if mode == vpnExit {
			d.kickExit()
		}
		d.log.Info("solnet: system routing up (VPN)", "mode", mode)
	}
	d.snMu.Unlock()
	d.emitStatus()
	d.solnetVPNSync()
	return err
}

// --- the node's side of the VPN (solnet_vpn.go) ---

// vpnLoadLocked reads the persisted exit wish once. Called with v.mu held.
func (d *Daemon) vpnLoadLocked() {
	v := &d.vpn
	if v.wake == nil {
		v.wake = make(chan struct{})
	}
	if v.loaded {
		return
	}
	v.loaded = true
	_, err := os.Stat(filepath.Join(d.dir, vpnExitFile))
	v.exit = err == nil
}

func (d *Daemon) vpnSetAttached(vd *vpnDevice, mode string) {
	v := &d.vpn
	v.mu.Lock()
	d.vpnLoadLocked()
	v.dev, v.attached = vd, mode
	v.changedLocked()
	v.mu.Unlock()
}

func (d *Daemon) vpnDetached(vd *vpnDevice) {
	v := &d.vpn
	v.mu.Lock()
	d.vpnLoadLocked()
	gone := v.dev == vd
	if gone {
		v.dev, v.attached = nil, ""
		v.changedLocked()
	}
	v.mu.Unlock()
	if gone {
		d.solnetVPNSync()
	}
}

// vpnAttachedMode is the mode of the interface the node holds now ("" for none).
func (d *Daemon) vpnAttachedMode() string {
	v := &d.vpn
	v.mu.Lock()
	defer v.mu.Unlock()
	d.vpnLoadLocked()
	return v.attached
}

// vpnExitWanted reports whether the exit capture is wanted.
func (d *Daemon) vpnExitWanted() bool {
	v := &d.vpn
	v.mu.Lock()
	defer v.mu.Unlock()
	d.vpnLoadLocked()
	return v.exit
}

// vpnSetExit persists the exit wish and tells the shell.
func (d *Daemon) vpnSetExit(on bool) error {
	v := &d.vpn
	v.mu.Lock()
	d.vpnLoadLocked()
	path := filepath.Join(d.dir, vpnExitFile)
	var err error
	if on {
		err = fsutil.WriteFileAtomic(path, []byte("exit\n"), 0o600)
	} else if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil && v.exit != on {
		v.exit = on
		v.changedLocked()
	}
	v.mu.Unlock()
	d.solnetVPNSync()
	return err
}

// vpnListening reports whether the shell can hand an interface over yet.
func (d *Daemon) vpnListening() bool {
	d.vpn.mu.Lock()
	defer d.vpn.mu.Unlock()
	return d.vpn.listen
}

// vpnWait waits until ok holds for the attached mode, or timeout.
func (d *Daemon) vpnWait(ok func(attached string) bool, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		v := &d.vpn
		v.mu.Lock()
		d.vpnLoadLocked()
		done, wake := ok(v.attached), v.wake
		v.mu.Unlock()
		if done {
			return true
		}
		select {
		case <-wake:
		case <-deadline.C:
			return false
		case <-d.ctx.Done():
			return false
		}
	}
}

// solnetVPNStatus is the node's VPN wish (nil when not under the Android shell).
func (d *Daemon) solnetVPNStatus() *solnetVPN {
	if !androidShell() {
		return nil
	}
	d.trMu.Lock()
	solnetOn := d.cfg.Solnet
	private := solnetOn && d.cfg.SolnetSystem
	d.trMu.Unlock()
	v := &d.vpn
	v.mu.Lock()
	d.vpnLoadLocked()
	w := solnetVPN{Want: "off", Attached: v.attached, Solnet: solnetOn}
	exit := v.exit
	v.mu.Unlock()
	if w.Attached == "" {
		w.Attached = "none"
	}
	switch {
	case exit:
		w.Want, w.Local4 = vpnExit, solnet.ExitLocal4.String()
	case private:
		w.Want = vpnPrivate
	}
	return &w
}

// solnetVPNSync emits the VPN wish when it changed. It takes no Solnet lock (solnetApply calls it
// with snMu held).
func (d *Daemon) solnetVPNSync() {
	w := d.solnetVPNStatus()
	if w == nil {
		return
	}
	v := &d.vpn
	v.mu.Lock()
	same := v.last == *w
	v.last = *w
	v.mu.Unlock()
	if !same {
		d.emit(EvSolnetVPN, w)
	}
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

// platformDNS asks only the shell that owns this node. A missing endpoint
// represents a failed shell listener and must never select the legacy path.
func platformDNS(ctx context.Context, name string, q []byte) ([]byte, error) {
	if name == "" || len(q) > 65535 {
		return nil, errNoUpstream
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var dialer net.Dialer
	c, err := dialer.DialContext(ctx, "unix", "@"+name)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if !sameUID(c.(*net.UnixConn)) {
		return nil, errNoUpstream
	}
	deadline, _ := ctx.Deadline()
	return exchangeDNSStream(ctx, c, q, deadline)
}

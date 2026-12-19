//go:build linux && sol_android_exit

package daemon

// Internet via Anchor in the Sol Android app's shell: the client OS layer (ExitClientOS) on top
// of the shell's VpnService (solnet_vpn.go) and the Solnet stack's exit demux
// (solnet/exit_demux.go).
//
// Gate: this file is built only with -tags sol_android_exit. Without it androidExitClient stays
// nil and the exit controller reports the exit unavailable on Android, so a normal build never
// offers a mode it cannot forward. It is not verified on a phone (see android/TASKS.md). It
// needs the exit controller (exit_core.go, ExitClientOS) from the Anchor work to compile.
//
// Mapping onto ExitClientOS:
//   - Guard: ask the shell for the exit-mode VPN (everything routed into Sol, persisted wish) and
//     wait until the node holds it. While it is held and no exit port is set, the node drops every
//     public packet and answers public names with SERVFAIL: that is the block. The shell keeps its
//     own copy of the descriptor, so the block outlives the node; Android's own Always-on with
//     "Block connections without VPN" extends it to the app being killed.
//   - Open/Switch: an exit port for the Anchor's assignment, then set it on the stack.
//   - Close: unset and close the port; the capture (block) stays.
//   - Unguard: drop the wish; the shell rebuilds the private VPN (System routing on) or stops it,
//     and Android's normal routing and DNS return.

import (
	"errors"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/apv022/sol/internal/solnet"
	"github.com/apv022/sol/internal/transport"
	"golang.zx2c4.com/wireguard/tun"
)

func init() {
	androidExitClient = func(d *Daemon) ExitClientOS { return &androidExitOS{d: d} }
}

// How long Guard and Unguard wait for the shell to rebuild the VPN.
var (
	androidGuardWait   = 20 * time.Second
	androidUnguardWait = 10 * time.Second
)

// androidExitOS is the Android client layer.
type androidExitOS struct {
	d        *Daemon
	mu       sync.Mutex
	port     *solnet.ExitPort // from Open
	switched bool
}

// Available needs a shell that can build an exit-mode VPN (handoff version 2).
func (x *androidExitOS) Available() string {
	if os.Getenv("SOL_ANDROID_VPN") != "2" {
		return "this Sol app cannot route all traffic through its VPN yet (update it)"
	}
	return ""
}

// Guard asks for the exit-mode VPN and waits until the node holds it.
func (x *androidExitOS) Guard(netip.Prefix) error {
	restoring := x.d.vpnExitWanted()
	if err := x.d.vpnSetExit(true); err != nil {
		return err
	}
	if x.d.vpnAttachedMode() == vpnExit {
		return nil
	}
	if restoring && !x.d.vpnListening() {
		// A restart: the shell kept the exit-mode VPN and hands it over once the node listens.
		// Guarded stays false (and the status says so) until it has.
		return nil
	}
	if !x.d.vpnWait(func(a string) bool { return a == vpnExit }, androidGuardWait) {
		return errors.New("Android did not switch Sol's VPN to route all traffic: allow Sol's VPN (Solnet, System routing) and make sure no other VPN is active")
	}
	return nil
}

// Guarded: the exit-mode VPN is wanted and held.
func (x *androidExitOS) Guarded() (bool, error) {
	return x.d.vpnExitWanted() && x.d.vpnAttachedMode() == vpnExit, nil
}

// Open makes the exit port for a; nothing goes through it until Switch.
func (x *androidExitOS) Open(a transport.ExitAssignment) (tun.Device, error) {
	sn, _ := x.d.solnetNow()
	if sn == nil {
		return nil, errors.New("Solnet is off on this device")
	}
	p, err := sn.stack.NewExitPort(solnet.ExitAddrs{Client4: a.Client4.Addr(), Client6: a.Client6.Addr(), Anchor4: a.Anchor4})
	if err != nil {
		return nil, err
	}
	x.mu.Lock()
	old := x.port
	x.port, x.switched = p, false
	x.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return p, nil
}

// Switch sends the host's public traffic into the port from Open.
func (x *androidExitOS) Switch(transport.ExitAssignment) error {
	sn, _ := x.d.solnetNow()
	x.mu.Lock()
	p := x.port
	x.mu.Unlock()
	if sn == nil || p == nil {
		return errors.New("no exit port to switch to")
	}
	if old := sn.stack.SetExit(p); old != nil && old != p {
		old.Close()
	}
	x.mu.Lock()
	x.switched = true
	x.mu.Unlock()
	return nil
}

// Health says what broke, if anything.
func (x *androidExitOS) Health() string {
	if !x.d.vpnExitWanted() {
		return "the exit capture is not requested"
	}
	if x.d.vpnAttachedMode() != vpnExit {
		return "Android's VPN is not routing all traffic through Sol"
	}
	x.mu.Lock()
	p, sw := x.port, x.switched
	x.mu.Unlock()
	if sw {
		if sn, _ := x.d.solnetNow(); sn == nil || sn.stack.Exit() != p {
			return "the exit is no longer attached to Solnet (Solnet restarted)"
		}
	}
	return ""
}

// Close unsets and closes the port; the capture stays, so public traffic stays blocked.
func (x *androidExitOS) Close() error {
	x.mu.Lock()
	p := x.port
	x.port, x.switched = nil, false
	x.mu.Unlock()
	if sn, _ := x.d.solnetNow(); sn != nil && p != nil && sn.stack.Exit() == p {
		sn.stack.SetExit(nil)
	}
	if p != nil {
		p.Close()
	}
	return nil
}

// Unguard drops the exit wish and waits for the shell to leave exit mode.
func (x *androidExitOS) Unguard() error {
	if err := x.d.vpnSetExit(false); err != nil {
		return err
	}
	w := x.d.solnetVPNStatus()
	if w != nil && w.Want == vpnPrivate {
		if x.d.vpnWait(func(a string) bool { return a != vpnExit }, androidUnguardWait) {
			return nil
		}
	}
	// No VPN wanted (or the shell did not answer): let go of the node's copy, which ends the
	// interface once the shell has closed its own.
	if sn, _ := x.d.solnetNow(); sn != nil && x.d.vpnAttachedMode() == vpnExit {
		sn.stack.DetachHost()
	}
	if w != nil && w.Want == vpnPrivate && x.d.vpnAttachedMode() == vpnExit {
		return errors.New("Android's VPN did not leave exit mode; switch System routing off and on")
	}
	return nil
}

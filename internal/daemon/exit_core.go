package daemon

// Internet via Anchor: the exit controller (design/ANCHOR_EXIT_REVIEW.md).
//
// Two roles live here, both opt-in and both off by default:
//
//   - Anchor: a device whose signed list entry carries the Anchor flag, whose owner enabled
//     the exit locally ("offer"), and who authorized specific paired devices ("authorize").
//     It forwards an authorized client's packets to its own uplink with scoped masquerading.
//   - Client: a device whose user chose one Anchor ("on"). While the mode is on, public IPv4,
//     IPv6 and DNS go only through that Anchor; if the tunnel is down, they are blocked.
//
// Invariants:
//   - Authorization is three independent facts checked on every tunnel admission: the Anchor
//     flag in the current signed device list, the Anchor's local offer, and the Anchor's local
//     per-client entry. The tunnel rides one stream of the verified Sol session with that client
//     and ends with it; revocation, removal from the list or loss of the Anchor role close it.
//     An authorization entry for a removed device is deleted, never revived.
//   - The client's requested mode is separate from link health. Losing the tunnel keeps the
//     OS guard (public traffic blocked, Sol's own sockets and private Solnet exempt). Only an
//     explicit Off restores ordinary routing, and Off restores exactly what was there.
//   - A first "on" that cannot reach an active tunnel changes nothing: it rolls back.
//   - The OS layer is pluggable (ExitClientOS, ExitAnchorOS): a kernel TUN plus nftables on
//     Linux, Android's VpnService later. A platform without a verified layer reports the exit
//     unavailable with the reason and every change returns not_implemented.
//   - Exit consent is never delegated: apps and agents cannot call sol.solnet.exit.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/internal/transport"
	"github.com/apv022/sol/sdk/go/sol"
	"golang.zx2c4.com/wireguard/tun"
)

const (
	exitPathHTTP = "/p/solnet/exit"
	exitFile     = "exit.json"
	exitSlots    = 64 // concurrent clients per Anchor: one /30 each in 10.90.0.0/24
)

var errExitUnauthorized = errors.New("solnet exit: authorization missing or retired")

// ExitClientOS is the client's OS routing layer for "Internet via Anchor". The controller calls
// it in this order: Guard, Open, Switch (tunnel up), then Close (tunnel lost; guard stays) and
// Open/Switch again, or Close and Unguard (explicit Off). Every method may be called after a
// crash with leftovers from an earlier process, so each must be idempotent.
type ExitClientOS interface {
	// Available returns "" when this platform can run the verified exit client, else why not.
	Available() string
	// Guard installs the persistent fail-closed block: from its return until Unguard, public
	// IPv4, IPv6 and DNS leave only through the exit device. Sol's own marked peer sockets,
	// loopback and the private Solnet prefix stay reachable. The block must outlive the process.
	Guard(private netip.Prefix) error
	// Guarded reports whether the durable guard is in place now.
	Guarded() (bool, error)
	// Open creates the capture device for an assignment. Traffic stays blocked until Switch.
	Open(a transport.ExitAssignment) (tun.Device, error)
	// Switch sends public IPv4, IPv6 and DNS into the device from Open.
	Switch(a transport.ExitAssignment) error
	// Health returns "" while capture and guard are intact, else what broke.
	Health() string
	// Close removes capture state (routes, DNS capture, the device) and keeps the guard.
	Close() error
	// Unguard removes the guard and restores ordinary routing exactly. Called only on Off.
	Unguard() error
}

// ExitAnchorOS is the Anchor's forwarding layer.
type ExitAnchorOS interface {
	// Available returns "" when this device can forward for clients, else why not.
	Available() string
	// CheckHomeLAN validates subnets the owner wants to reach from authorized clients.
	CheckHomeLAN(subnets []netip.Prefix) error
	// Serve creates the transit device and policy for one client slot. cleanup removes both.
	Serve(slot int, a transport.ExitAssignment) (dev tun.Device, cleanup func() error, err error)
	// Cleanup removes transit state a crashed process left behind.
	Cleanup() error
}

// androidExitClient, when set (by exit_android*.go), provides the client layer in the Android
// app's shell. Until then Android reports the exit unavailable.
var androidExitClient func(*Daemon) ExitClientOS

// exitConfig is this device's persisted exit state (exit.json, 0600). Anchor fields and client
// fields are independent: a device can be both an Anchor for others and a client of another.
type exitConfig struct {
	// Anchor side.
	ShareSubnets bool                      `json:"share_subnets,omitempty"` // only set by an explicit all-client offer
	Offer        bool                      `json:"offer,omitempty"`
	HomeLAN      []string                  `json:"home_lan,omitempty"` // owner-approved private subnets
	Clients      map[string]exitClientAuth `json:"clients,omitempty"`  // device ID -> authorization
	// Client side.
	Mode       string `json:"mode,omitempty"` // "" (off) or "anchor"
	Anchor     string `json:"anchor,omitempty"`
	UseHomeLAN bool   `json:"use_home_lan,omitempty"`
}

// exitClientAuth is the owner's explicit decision on the Anchor for one client device.
type exitClientAuth struct {
	Authorized time.Time `json:"authorized"`
}

func (cfg exitConfig) sharedSubnets() []string {
	if cfg.Offer && cfg.ShareSubnets {
		return cfg.HomeLAN
	}
	return nil
}

func privateSubnet(p netip.Prefix) bool {
	for _, block := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"} {
		n := netip.MustParsePrefix(block)
		if n.Contains(p.Addr()) && p.Bits() >= n.Bits() {
			return true
		}
	}
	return false
}

// exitServed is one live client tunnel on the Anchor.
type exitServed struct {
	slot    int
	dev     tun.Device
	link    *transport.ExitLink
	cleanup func() error
	sess    *session.Session
	assign  transport.ExitAssignment
	since   time.Time
}

// exitState is the controller. mu guards the fields; op serializes the client's OS changes and
// aop the Anchor's, so slow OS work never holds mu.
type exitState struct {
	mu  sync.Mutex
	op  sync.Mutex
	aop sync.Mutex

	cfg      exitConfig
	clientOS ExitClientOS
	anchorOS ExitAnchorOS

	// Client.
	pendingOn     int // concurrent real requests, including platform preflight
	state, reason string
	guarded       bool // this process installed the guard (or found it) and has not removed it
	link          *transport.ExitLink
	linkDev       tun.Device
	linkSess      *session.Session
	assign        transport.ExitAssignment
	gen           uint64 // bumps on every link change, so stale watchers do nothing
	retry         *time.Timer
	backoff       time.Duration
	kick          chan struct{} // wakes exitWorker

	// Anchor.
	served map[string]*exitServed
	slots  [exitSlots]string
}

// SetExitPlatform replaces the OS layers (tests, and the Android shell). Call before Start's
// network comes up, or before the first exit action.
func (d *Daemon) SetExitPlatform(c ExitClientOS, a ExitAnchorOS) {
	d.exit.mu.Lock()
	d.exit.clientOS, d.exit.anchorOS = c, a
	d.exit.mu.Unlock()
}

func (x *exitState) platforms() (ExitClientOS, ExitAnchorOS) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.clientOS, x.anchorOS
}

func exitActions() []sol.ActionSpec {
	return []sol.ActionSpec{{Name: "sol.solnet.exit", Effect: sol.EffectDestructive, Approval: sol.ApprovalAgents,
		Description: "Internet via Anchor. On a client: status, on (device: the Anchor, includes only its explicitly shared subnets), off (restores routing and DNS exactly). On an Anchor: offer (local enablement; subnets: comma-separated private subnets with share_subnets: all to share with every authorized exit device), unoffer, authorize (device), revoke (device). While on, public IPv4, IPv6 and DNS go only through the Anchor; if it is lost they are blocked until it returns or you choose off",
		Input: &sol.Schema{Type: "object", Required: []string{"operation"}, Properties: map[string]*sol.Schema{
			"operation":     {Type: "string", Enum: enumOf([]string{"status", "on", "off", "offer", "unoffer", "authorize", "revoke"})},
			"device":        {Type: "string"},
			"share_subnets": {Type: "string", Enum: enumOf([]string{"all"})},
			"subnets":       {Type: "string"},
		}}}}
}

func (d *Daemon) exitPath() string { return filepath.Join(d.dir, exitFile) }

func (d *Daemon) saveExit(c exitConfig) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(d.exitPath(), b, 0o600)
}

// The two roles share one file. Serialize publishing client choices with
// Anchor grant changes, so a concurrent Off cannot resurrect a revocation.
func (d *Daemon) saveClientChoice(next exitConfig) error {
	x := &d.exit
	x.aop.Lock()
	defer x.aop.Unlock()
	x.mu.Lock()
	cfg := x.cfg
	x.mu.Unlock()
	cfg.Mode, cfg.Anchor, cfg.UseHomeLAN = next.Mode, next.Anchor, next.UseHomeLAN
	if err := d.saveExit(cfg); err != nil {
		return err
	}
	x.mu.Lock()
	x.cfg = cfg
	x.mu.Unlock()
	return nil
}

// registerExit loads the exit state, puts back a client guard the mode still asks for, clears
// leftovers of a crashed Off or crashed Anchor, and serves the exit stream on the peer mux.
// It runs before the network starts; it still holds op so that it never interleaves with the
// worker or an action.
func (d *Daemon) registerExit(m *http.ServeMux) {
	m.HandleFunc("GET "+exitPathHTTP, d.acceptExit)
	m.HandleFunc("GET "+exitPathHTTP+"/access", d.exitAccess)
	x := &d.exit
	x.op.Lock()
	defer x.op.Unlock()
	x.mu.Lock()
	if x.clientOS == nil {
		x.clientOS = newExitClientOS(d)
	}
	if x.anchorOS == nil {
		x.anchorOS = newExitAnchorOS(d)
	}
	x.served = map[string]*exitServed{}
	x.state = "off"
	if x.kick == nil {
		x.kick = make(chan struct{}, 1)
	}
	savedChoice := false
	x.cfg = exitConfig{}
	if b, err := os.ReadFile(d.exitPath()); err == nil {
		if err := json.Unmarshal(b, &x.cfg); err != nil {
			d.log.Warn("exit settings unreadable; preserve any existing guard", "error", err)
			x.cfg = exitConfig{}
		} else {
			savedChoice = true
		}
	}
	// Legacy per-device grants must never become an all-client offer.
	if x.cfg.Offer && len(x.cfg.HomeLAN) > 0 && !x.cfg.ShareSubnets {
		d.log.Warn("legacy private subnets paused; review and explicitly re-offer them with sol anchor offer")
	}
	cfg, cos, aos := x.cfg, x.clientOS, x.anchorOS
	x.mu.Unlock()
	exitStartPlatform(cos, aos)
	if cfg.Offer && aos.Available() == "" {
		if err := aos.Cleanup(); err != nil {
			d.log.Warn("exit: clearing old transit state", "error", err)
		}
	}
	switch {
	case cfg.Mode == "anchor":
		// The user's mode survives restarts: put the guard back before any traffic flows.
		if reason := cos.Available(); reason != "" {
			d.exitSetState("failed", "exit is on but this process cannot manage routing ("+reason+")")
			return
		}
		if err := cos.Guard(d.exitPrivate()); err != nil {
			d.exitSetState("failed", "could not restore the guard: "+err.Error())
			return
		}
		x.mu.Lock()
		x.guarded = true
		x.mu.Unlock()
		_ = cos.Close() // capture of the dead process
		d.exitSetState("blocked", "waiting for the Anchor")
	case cos.Available() == "":
		if g, err := cos.Guarded(); err == nil && g {
			if !savedChoice {
				d.exitSetGuarded(true)
				d.exitSetState("failed", "Cannot verify the saved exit choice. Choose Off explicitly to remove the guard.")
				return
			}
			// Off was chosen but did not finish (crash): finish it.
			if err := cos.Close(); err == nil {
				_ = cos.Unguard()
			}
		}
	}
}

func (d *Daemon) exitPrivate() netip.Prefix {
	return netip.PrefixFrom(netip.AddrFrom16(solnetPrefix(d.Keyring.Person())), 48)
}

func (d *Daemon) exitSetGuarded(g bool) {
	d.exit.mu.Lock()
	d.exit.guarded = g
	d.exit.mu.Unlock()
}

func (d *Daemon) exitSetState(state, reason string) {
	d.exit.mu.Lock()
	changed := d.exit.state != state || d.exit.reason != reason
	d.exit.state, d.exit.reason = state, reason
	d.exit.mu.Unlock()
	if changed {
		d.emit("solnet_exit", state)
	}
}

// exitStatus is the "exit" object of sol.solnet.status and of sol.solnet.exit.
type exitStatus struct {
	// Available: this platform runs the verified client path; Unavailable says why not.
	Available   bool   `json:"available"`
	Unavailable string `json:"unavailable,omitempty"`
	Mode        string `json:"mode"`             // off | anchor
	Anchor      string `json:"anchor,omitempty"` // the selected Anchor's device ID
	State       string `json:"state"`            // off | connecting | active | blocked | failed
	Reason      string `json:"reason,omitempty"`
	Guard       bool   `json:"guard"`               // the OS block is installed
	Handshake   string `json:"handshake,omitempty"` // recent | stale | pending | unknown
	// Tunnel is what the Anchor assigned for the live tunnel.
	Tunnel *exitTunnelStatus `json:"tunnel,omitempty"`
	// HomeLAN: requested by this client, and the subnets the Anchor granted.
	HomeLAN *exitHomeStatus `json:"home_lan,omitempty"`
	// Serve is the Anchor side of this device.
	Serve exitServeStatus `json:"serve"`
}

type exitTunnelStatus struct {
	Address4 string   `json:"address4"`
	Address6 string   `json:"address6"`
	DNS      []string `json:"dns"`
}

type exitHomeStatus struct {
	Requested bool     `json:"requested"`
	Routes    []string `json:"routes"`
}

type exitServeStatus struct {
	NetworkService bool               `json:"network_service,omitempty"`
	Available      bool               `json:"available"`
	Unavailable    string             `json:"unavailable,omitempty"`
	Anchor         bool               `json:"anchor"` // the signed list marks this device an Anchor
	Offer          bool               `json:"offer"`
	LegacySubnets  bool               `json:"legacy_subnets,omitempty"`
	HomeLAN        []string           `json:"home_lan,omitempty"`
	Clients        []exitClientStatus `json:"clients"`
}

type exitClientStatus struct {
	Device    string     `json:"device"`
	Name      string     `json:"name,omitempty"`
	HomeLAN   bool       `json:"home_lan"`
	Connected bool       `json:"connected"`
	Since     *time.Time `json:"since,omitempty"`
}

// exitStatusNow reports the exit. deep also asks the OS (guard present, capture healthy); the
// general status leaves it out and uses what this process last installed, so it stays cheap.
func (d *Daemon) exitStatusNow(deep bool) exitStatus {
	x := &d.exit
	cos, aos := x.platforms()
	st := exitStatus{Mode: "off", State: "off", Serve: exitServeStatus{Clients: []exitClientStatus{}}}
	if cos == nil || aos == nil {
		st.Unavailable, st.Serve.Unavailable = "exit not initialised", "exit not initialised"
		return st
	}
	st.Unavailable = cos.Available()
	st.Available = st.Unavailable == ""
	st.Serve.Unavailable = aos.Available()
	st.Serve.Available = st.Serve.Unavailable == ""
	if m, ok := aos.(interface{ managedForwarding() bool }); ok {
		st.Serve.NetworkService = m.managedForwarding()
	}
	// The Android permission and descriptor can disappear independently of the saved mode.
	if st.Available && (deep || d.solnetVPNStatus() != nil) {
		st.Guard, _ = cos.Guarded()
	} else {
		x.mu.Lock()
		st.Guard = x.guarded
		x.mu.Unlock()
	}
	names := map[string]string{}
	if b, err := d.Keyring.Bundle(); err == nil {
		for _, dv := range b.Devices.Devices {
			names[identity.ID(dv.Ref())] = dv.Name
		}
		if me, ok := b.Devices.Find(d.Keyring.DevicePublic()); ok {
			st.Serve.Anchor = me.Anchor()
		}
	}
	x.mu.Lock()
	cfg, link, assign := x.cfg, x.link, x.assign
	st.State, st.Reason = x.state, x.reason
	for id := range cfg.Clients {
		row := exitClientStatus{Device: id, Name: names[id], HomeLAN: len(cfg.sharedSubnets()) > 0}
		if s, ok := x.served[id]; ok {
			row.Connected = true
			since := s.since
			row.Since = &since
		}
		st.Serve.Clients = append(st.Serve.Clients, row)
	}
	x.mu.Unlock()
	slices.SortFunc(st.Serve.Clients, func(a, b exitClientStatus) int { return strings.Compare(a.Device, b.Device) })
	st.Serve.Offer, st.Serve.HomeLAN = cfg.Offer, cfg.sharedSubnets()
	st.Serve.LegacySubnets = len(cfg.HomeLAN) > 0 && !cfg.ShareSubnets
	if cfg.Mode == "anchor" {
		st.Mode, st.Anchor = "anchor", cfg.Anchor
		st.HomeLAN = &exitHomeStatus{Requested: cfg.UseHomeLAN, Routes: []string{}}
	}
	if link != nil {
		st.Handshake = link.Handshake(time.Now())
		st.Tunnel = &exitTunnelStatus{Address4: assign.Client4.Addr().String(), Address6: assign.Client6.Addr().String(),
			DNS: []string{assign.Anchor4.String(), assign.Anchor6.String()}}
		for _, p := range assign.HomeLAN {
			st.HomeLAN.Routes = append(st.HomeLAN.Routes, p.String())
		}
		if st.State == "active" && deep {
			if broken := cos.Health(); broken != "" {
				// Fail closed: the guard drops what the broken capture would have sent.
				st.State, st.Reason = "blocked", broken
			}
		}
	}
	if st.Mode == "anchor" && !st.Guard && st.Available {
		st.State, st.Reason = "failed", "The OS guard is missing. Public traffic may go directly. Choose Off, then reconnect."
		if d.solnetVPNStatus() != nil {
			st.Reason = "Android VPN is not attached. Traffic may go directly. Allow Sol’s VPN in System routing or choose Off."
		}
	}
	return st
}

// Suppress new discovery broadcasts from the start of a real On request,
// including permission checks and the interval before the kernel guard.
// Keep them paused through outages and incomplete Off. The kernel guard
// remains responsible for the network, including other processes.
func (d *Daemon) allowLANBeacon() bool {
	x := &d.exit
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.pendingOn == 0 && x.cfg.Mode != "anchor" && !x.guarded && (x.state == "" || x.state == "off")
}

// changeExit runs sol.solnet.exit. args are the action's string arguments.
func (d *Daemon) changeExit(ctx context.Context, args map[string]string, dry bool) (any, error) {
	if args["operation"] == "on" && !dry {
		x := &d.exit
		x.mu.Lock()
		x.pendingOn++
		x.mu.Unlock()
		defer func() {
			x.mu.Lock()
			x.pendingOn--
			x.mu.Unlock()
		}()
	}
	cos, aos := d.exit.platforms()
	if cos == nil || aos == nil {
		return nil, sol.Errorf("not_implemented", "Internet exit unavailable")
	}
	op := args["operation"]
	switch op {
	case "status":
		return d.exitStatusNow(true), nil
	case "on":
		if r := cos.Available(); r != "" {
			return nil, sol.Errorf("not_implemented", fmt.Sprintf("Internet via Anchor is not available on this device: %s", r))
		}
		return d.exitOn(ctx, args["device"], true, dry)
	case "off":
		return d.exitOff(dry)
	case "offer", "unoffer", "authorize", "revoke":
		if browserSession(ctx) != "" {
			return nil, sol.Errorf("forbidden", "Manage Anchor offers and device permissions from the local CLI.")
		}
		if r := aos.Available(); r != "" && op != "unoffer" && op != "revoke" {
			return nil, sol.Errorf("not_implemented", fmt.Sprintf("this device cannot be an exit: %s", r))
		}
		return d.exitAnchorChange(op, args, dry)
	}
	return nil, sol.Errorf("bad_request", fmt.Sprintf("unknown exit operation %q", op))
}

// exitTarget checks that id names a listed sibling with the Anchor role and a current session
// over a path that does not itself depend on public routing (Tor or I2P would loop).
func (d *Daemon) exitTarget(id string) (*session.Session, error) {
	ref, err := identity.ParseID(id)
	if err != nil || identity.ID(ref) != id || id == d.DeviceID() {
		return nil, sol.Errorf("bad_request", "choose one of my other devices as the Anchor")
	}
	b, err := d.Keyring.Bundle()
	if err != nil {
		return nil, err
	}
	dv, listed := b.Devices.Find(ref)
	if _, me := b.Devices.Find(d.Keyring.DevicePublic()); !me || !listed {
		return nil, sol.Errorf("forbidden", "that device is not on my signed device list")
	}
	if !dv.Anchor() {
		return nil, sol.Errorf("forbidden", fmt.Sprintf("%s is not an Anchor; only an Anchor can be an exit", dv.Name))
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok || ss.Peer().Relation != session.Self || !ss.Peer().Person.Equal(d.Keyring.Person()) {
		return nil, sol.Errorf("unavailable", fmt.Sprintf("%s is not connected", dv.Name))
	}
	if ss.Anonymous() {
		return nil, sol.Errorf("unavailable", fmt.Sprintf("%s is reachable only over Tor or I2P; the exit needs a direct path", dv.Name))
	}
	return ss, nil
}

func (d *Daemon) exitOn(ctx context.Context, id string, home bool, dry bool) (any, error) {
	if _, err := d.exitTarget(id); err != nil {
		return nil, err
	}
	if dry {
		return map[string]any{"dry_run": true, "would": "route public IPv4, IPv6 and DNS through " + id, "home_lan": home}, nil
	}
	x := &d.exit
	x.op.Lock()
	defer x.op.Unlock()
	cos, _ := x.platforms()
	x.mu.Lock()
	prev := x.cfg
	if prev.Mode == "anchor" && prev.Anchor == id && prev.UseHomeLAN == home && x.link != nil {
		x.mu.Unlock()
		return d.exitStatusNow(true), nil
	}
	cfg := x.cfg
	cfg.Mode, cfg.Anchor, cfg.UseHomeLAN = "anchor", id, home
	x.stopRetryLocked()
	x.mu.Unlock()
	// Persist first: a crash from here on comes back guarded, as the user asked.
	if err := d.saveClientChoice(cfg); err != nil {
		return nil, err
	}
	d.exitDropLink("switching Anchor")
	if prev.Mode != "anchor" {
		d.exitSetState("connecting", "")
	}
	if err := cos.Guard(d.exitPrivate()); err != nil {
		d.exitRollback(prev)
		return nil, fmt.Errorf("could not install the exit guard: %w", err)
	}
	d.exitSetGuarded(true)
	if err := d.exitConnect(ctx, nil); err != nil {
		if prev.Mode != "anchor" {
			// A first "on" that fails changes nothing.
			d.exitRollback(prev)
			return nil, err
		}
		d.exitSetState("blocked", exitRetryReason(err))
		d.exitScheduleRetry()
		return nil, err
	}
	return d.exitStatusNow(true), nil
}

// exitRollback restores the state before a failed first "on". Called with op held.
func (d *Daemon) exitRollback(prev exitConfig) {
	x := &d.exit
	cos, _ := x.platforms()
	d.exitDropLink("")
	err := cos.Close()
	if err == nil {
		if err = cos.Unguard(); err == nil {
			d.exitSetGuarded(false)
		}
	}
	if serr := d.saveClientChoice(prev); serr != nil {
		err = errors.Join(err, serr)
	}
	if err != nil {
		d.exitSetState("failed", "rollback incomplete, choose off: "+err.Error())
		return
	}
	d.exitSetState("off", "")
}

func (d *Daemon) exitOff(dry bool) (any, error) {
	if dry {
		return map[string]any{"dry_run": true, "would": "close the tunnel and restore the original routes and DNS"}, nil
	}
	x := &d.exit
	x.op.Lock()
	defer x.op.Unlock()
	cos, _ := x.platforms()
	x.mu.Lock()
	x.stopRetryLocked()
	cfg := x.cfg
	needsCleanup := cfg.Mode == "anchor" || x.guarded
	cfg.Mode, cfg.Anchor, cfg.UseHomeLAN = "", "", false
	x.mu.Unlock()
	// Persist first: a crash during Off finishes Off at the next start.
	if err := d.saveClientChoice(cfg); err != nil {
		return nil, err
	}
	d.exitDropLink("")
	if reason := cos.Available(); reason != "" && needsCleanup {
		d.exitSetState("failed", "Off is waiting for network cleanup. "+reason)
		return nil, errors.New("restore the network service and retry Off. " + reason)
	} else if reason == "" {
		if err := cos.Close(); err != nil {
			d.exitSetState("failed", "off did not finish, retry off: "+err.Error())
			return nil, err
		}
		if err := cos.Unguard(); err != nil {
			d.exitSetState("failed", "off did not finish, retry off: "+err.Error())
			return nil, err
		}
		d.exitSetGuarded(false)
	}
	d.exitSetState("off", "")
	return d.exitStatusNow(true), nil
}

// exitDropLink closes the client's tunnel, if any, without touching the OS layer.
func (d *Daemon) exitDropLink(reason string) {
	x := &d.exit
	x.mu.Lock()
	l := x.link
	x.link, x.linkDev, x.linkSess, x.assign = nil, nil, nil, transport.ExitAssignment{}
	x.gen++
	if reason != "" {
		x.state, x.reason = "blocked", reason
	}
	x.mu.Unlock()
	if reason != "" {
		d.emit("solnet_exit", "blocked")
	}
	if l != nil {
		l.Close()
	}
}

// Only a managed kernel TUN supports this. A duplicate keeps the interface
// and its bounded queue alive. Never run two WireGuard readers on it.
func retainExitDevice(dev tun.Device) tun.Device {
	if d, ok := dev.(interface{ retain() tun.Device }); ok {
		return d.retain()
	}
	return nil
}

func sameExitAssignment(a, b transport.ExitAssignment) bool {
	return a.Valid() && a.Client4 == b.Client4 && a.Client6 == b.Client6 &&
		a.Anchor4 == b.Anchor4 && a.Anchor6 == b.Anchor6 && slices.Equal(a.HomeLAN, b.HomeLAN)
}

// A fresh WireGuard device can negotiate over the new stream before it
// reads the kernel queue. Keep traffic on the old authenticated stream
// until the client has proof of the new handshake. Closing the old stream
// signals the Anchor to switch too. The bound covers a stuck old stream.
// Only the exact same device and policy can enter this handoff.
type exitHandoff struct {
	tun.Device
	ready  <-chan struct{}
	retire func()
	timer  *time.Timer
}

type retiringExit interface {
	Stopped() <-chan struct{}
	Close()
}

func stageExitDevice(dev tun.Device, old retiringExit, limit time.Duration) tun.Device {
	h := &exitHandoff{Device: dev, ready: old.Stopped(), retire: sync.OnceFunc(old.Close)}
	h.timer = time.AfterFunc(limit, h.retire)
	return h
}

func (h *exitHandoff) Read(b [][]byte, sizes []int, off int) (int, error) {
	<-h.ready
	return h.Device.Read(b, sizes, off)
}

func (h *exitHandoff) Write(b [][]byte, off int) (int, error) {
	<-h.ready
	return h.Device.Write(b, off)
}

func (h *exitHandoff) Close() error {
	h.timer.Stop()
	h.retire()
	<-h.ready
	return h.Device.Close()
}

// exitConnect opens one tunnel to the selected Anchor and switches capture to it. Called with
// op held and the guard installed. On error the capture is closed again; the guard stays.
func (d *Daemon) exitConnect(ctx context.Context, held tun.Device) error {
	x := &d.exit
	cos, _ := x.platforms()
	x.mu.Lock()
	cfg, prev, previous := x.cfg, x.assign, x.link
	x.mu.Unlock()
	// A live same-Anchor session may drain while the replacement authenticates.
	// Drop the old reader before attaching the new one, even on failure.
	fail := func(err error) error {
		if previous != nil {
			d.exitDropLink("")
		}
		if held != nil {
			held.Close()
		}
		_ = cos.Close()
		return err
	}
	ss, err := d.exitTarget(cfg.Anchor)
	if err != nil {
		return fail(err)
	}
	// A retry behind the kill switch remains blocked until it succeeds.
	x.mu.Lock()
	blocked := x.state == "blocked"
	x.mu.Unlock()
	if !blocked {
		d.exitSetState("connecting", "")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, err := openUpgrade(cctx, ss, exitPathHTTP)
	if err != nil {
		if strings.Contains(err.Error(), "refused") {
			return fail(exitRefusal(cctx, ss))
		}
		return fail(sol.Errorf("unavailable", "Could not reach the Anchor. Check its connection and try again."))
	}
	keys, a, err := transport.ExitClientHello(c, transport.ExitRequest{HomeLAN: cfg.UseHomeLAN})
	if err != nil {
		c.Close()
		return fail(sol.Errorf("unavailable", "The Anchor did not complete setup. Check its connection and exit settings."))
	}
	// Session.Open can transparently follow a replacement. Never commit
	// a tunnel to an unverified path or install a watcher for the wrong one.
	if cur, err := d.exitTarget(cfg.Anchor); err != nil || cur != ss {
		c.Close()
		return fail(errors.New("the Anchor connection changed during setup"))
	}
	if held != nil && !sameExitAssignment(prev, a) {
		d.exitDropLink("")
		previous = nil
		held.Close()
		held = nil
		if err := cos.Close(); err != nil {
			c.Close()
			return err
		}
	}
	dev := held
	reused := held != nil
	held = nil // ownership passed to the new link or its error path
	if !reused {
		dev, err = cos.Open(a)
	}
	if err != nil {
		c.Close()
		return fail(fmt.Errorf("could not create the exit interface: %w", err))
	}
	device := dev
	if reused {
		device = stageExitDevice(dev, previous, exitHandshakeWait(ss.Path()))
	}
	link, err := transport.StartExitLink(c, device, keys, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}, true)
	if err != nil {
		device.Close()
		c.Close()
		return fail(err)
	}
	if reused {
		if reason := cos.Health(); reason != "" {
			err = errors.New(reason)
		}
	} else {
		err = cos.Switch(a)
	}
	if err != nil {
		link.Close()
		return fail(fmt.Errorf("could not route through the exit: %w", err))
	}
	// The keepalive starts a handshake at once; wait for proof that the Anchor's peer answers.
	wait := exitHandshakeWait(ss.Path())
	deadline := time.Now().Add(wait)
	for link.Handshake(time.Now()) != "recent" {
		if time.Now().After(deadline) {
			link.Close()
			return fail(fmt.Errorf("the Anchor accepted but the tunnel did not answer within %s", wait))
		}
		select {
		case <-link.Done():
			return fail(errors.New("the Anchor closed the tunnel"))
		case <-time.After(100 * time.Millisecond):
		}
	}
	if reused {
		d.exitDropLink("")
	}
	x.mu.Lock()
	x.gen++
	gen := x.gen
	x.link, x.linkDev, x.linkSess, x.assign = link, dev, ss, a
	x.state, x.reason = "active", ""
	x.backoff = 0
	x.mu.Unlock()
	d.emit("solnet_exit", "active")
	d.log.Info("exit: tunnel to the Anchor is up", "anchor", exitShort(cfg.Anchor), "path", ss.Path().Transport, "home_lan", cfg.UseHomeLAN)
	d.wg.Add(1) // exitConnect runs on the worker or an action, never after Close's Wait
	go func() {
		defer d.wg.Done()
		select {
		case <-link.Done():
			d.exitLost(gen, "the tunnel to the Anchor ended")
		case <-ss.Done():
			d.exitLost(gen, "the connection to the Anchor was lost")
		case <-d.ctx.Done():
			link.Close()
		}
	}()
	return nil
}

// exitLost handles an unexpected end of the tunnel: capture goes, the guard stays.
func (d *Daemon) exitLost(gen uint64, reason string) {
	x := &d.exit
	x.op.Lock()
	defer x.op.Unlock()
	x.mu.Lock()
	if x.gen != gen {
		x.mu.Unlock()
		return
	}
	x.mu.Unlock()
	d.exitDropLink(reason)
	cos, _ := x.platforms()
	if err := cos.Close(); err != nil {
		d.exitSetState("blocked", reason+"; cleanup: "+err.Error())
	}
	d.log.Info("exit: tunnel lost, public traffic blocked until it returns or off", "reason", reason)
	d.exitScheduleRetry()
}

func (x *exitState) stopRetryLocked() {
	if x.retry != nil {
		x.retry.Stop()
		x.retry = nil
	}
}

// exitScheduleRetry wakes the worker again after a backoff while the mode is on. A new session
// with the Anchor wakes it at once.
func (d *Daemon) exitScheduleRetry() {
	x := &d.exit
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cfg.Mode != "anchor" || d.ctx.Err() != nil {
		return
	}
	switch {
	case x.backoff == 0:
		x.backoff = time.Second
	case x.backoff < 30*time.Second:
		x.backoff *= 2
	}
	x.stopRetryLocked()
	x.retry = time.AfterFunc(x.backoff, d.kickExit)
}

// startExit starts the worker once sessions exist, and gives a mode that survived a restart its
// first try.
func (d *Daemon) startExit() {
	d.wg.Add(1)
	go d.exitWorker()
	d.kickExit()
}

// kickExit wakes exitWorker. It never blocks.
func (d *Daemon) kickExit() {
	if d.exit.kick == nil {
		return
	}
	select {
	case d.exit.kick <- struct{}{}:
	default:
	}
}

// exitWorker re-checks authorization and the client's tunnel whenever kicked: my identity
// changed, a session came up, or a retry is due. It is the only place that reconnects.
func (d *Daemon) exitWorker() {
	defer d.wg.Done()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-d.exit.kick:
			d.exitIdentityChanged()
			d.exitFollowSession()
		}
	}
}

// exitFollowSession reconnects when the mode is on and no tunnel is up, and moves the tunnel
// to the Anchor's current session when a newer one replaced it, behind the guard.
func (d *Daemon) exitFollowSession() {
	x := &d.exit
	x.op.Lock()
	defer x.op.Unlock()
	x.mu.Lock()
	cfg, link, linkSess, dev := x.cfg, x.link, x.linkSess, x.linkDev
	x.mu.Unlock()
	if cfg.Mode != "anchor" || d.ctx.Err() != nil {
		return
	}
	cos, _ := x.platforms()
	var held tun.Device
	if link != nil {
		ref, err := identity.ParseID(cfg.Anchor)
		cur, ok := d.Sessions.Session(ref)
		if err != nil || !ok || cur == linkSess {
			return
		}
		d.log.Info("exit: moving the tunnel to the Anchor's newer connection", "path", cur.Path().Transport)
		held = retainExitDevice(dev)
		if held == nil {
			d.exitDropLink("moving to a new connection with the Anchor")
			_ = cos.Close()
		}
	}
	if g, err := cos.Guarded(); err != nil || !g {
		// Never reconnect without the block in place.
		if held != nil {
			d.exitDropLink("restoring the exit guard")
			held.Close()
			held = nil
			_ = cos.Close()
		}
		if err := cos.Guard(d.exitPrivate()); err != nil {
			d.exitSetState("failed", "could not restore the guard: "+err.Error())
			return
		}
	}
	d.exitSetGuarded(true)
	if err := d.exitConnect(d.ctx, held); err != nil {
		d.log.Info("exit: could not reach the Anchor; public traffic stays blocked", "error", err)
		d.exitSetState("blocked", exitRetryReason(err))
		d.exitScheduleRetry()
	}
}

// exitSessionUp is called when any session comes up; one with the selected Anchor wakes the
// worker without waiting for the backoff.
func (d *Daemon) exitSessionUp(s *session.Session) {
	x := &d.exit
	x.mu.Lock()
	match := x.cfg.Mode == "anchor" && x.cfg.Anchor == identity.ID(s.Peer().Device)
	if match {
		x.backoff = 0
	}
	x.mu.Unlock()
	if match {
		d.kickExit()
	}
}

// exitIdentityChanged re-checks authorization after my signed identity changed (a device added,
// removed or re-flagged). Removed clients lose their authorization for good.
func (d *Daemon) exitIdentityChanged() {
	b, err := d.Keyring.Bundle()
	if err != nil {
		return
	}
	x := &d.exit
	listed := map[string]identity.Device{}
	for _, dv := range b.Devices.Devices {
		listed[identity.ID(dv.Ref())] = dv
	}
	me, meListed := b.Devices.Find(d.Keyring.DevicePublic())
	// Anchor side.
	x.aop.Lock()
	x.mu.Lock()
	cfg := x.cfg
	cfg.Clients = copyAuth(cfg.Clients)
	changed := false
	var drop []string
	for id := range cfg.Clients {
		if _, ok := listed[id]; !ok {
			delete(cfg.Clients, id)
			changed = true
		}
	}
	for id := range x.served {
		if _, ok := cfg.Clients[id]; !ok {
			drop = append(drop, id)
		}
	}
	if cfg.Offer && (!meListed || !me.Anchor()) {
		cfg.Offer = false
		changed = true
		for id := range x.served {
			drop = append(drop, id)
		}
	}
	x.mu.Unlock()
	if changed {
		if err := d.saveExit(cfg); err != nil {
			d.log.Warn("exit: saving authorization change", "error", err)
		}
		x.mu.Lock()
		x.cfg.Offer, x.cfg.Clients = cfg.Offer, cfg.Clients
		x.mu.Unlock()
	}
	for _, id := range drop {
		d.exitUnserve(id)
	}
	x.aop.Unlock()
	// Client side: an Anchor that left the list or lost its role cannot carry traffic.
	x.mu.Lock()
	sel := x.cfg.Anchor
	on := x.cfg.Mode == "anchor" && x.link != nil
	x.mu.Unlock()
	if dv, ok := listed[sel]; on && (!ok || !dv.Anchor()) {
		x.op.Lock()
		d.exitDropLink("the selected device is no longer a listed Anchor")
		cos, _ := x.platforms()
		_ = cos.Close()
		x.op.Unlock()
		d.exitScheduleRetry()
	}
}

func copyAuth(m map[string]exitClientAuth) map[string]exitClientAuth {
	out := make(map[string]exitClientAuth, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// exitAnchorChange runs the Anchor-side operations. Only the local owner reaches it: the admin
// API with this device's token, never an app, an agent or a remote device.
func (d *Daemon) exitAnchorChange(op string, args map[string]string, dry bool) (any, error) {
	x := &d.exit
	_, aos := x.platforms()
	b, err := d.Keyring.Bundle()
	if err != nil {
		return nil, err
	}
	me, ok := b.Devices.Find(d.Keyring.DevicePublic())
	isAnchor := ok && me.Anchor()
	x.aop.Lock()
	defer x.aop.Unlock()
	x.mu.Lock()
	cfg := x.cfg
	cfg.Clients = copyAuth(cfg.Clients)
	x.mu.Unlock()
	var drop []string
	switch op {
	case "offer":
		if !isAnchor {
			return nil, sol.Errorf("forbidden", "only a device marked Anchor in the signed device list can be an exit (sol.devices.set --anchor on)")
		}
		if args["subnets"] != "" && args["share_subnets"] != "all" {
			return nil, sol.Errorf("bad_request", "use sol anchor offer --subnets to share with all authorized exit clients")
		}
		var subnets []netip.Prefix
		for _, s := range strings.Split(args["subnets"], ",") {
			if s = strings.TrimSpace(s); s == "" {
				continue
			}
			p, err := netip.ParsePrefix(s)
			if err != nil || p != p.Masked() || !privateSubnet(p) {
				return nil, sol.Errorf("bad_request", fmt.Sprintf("home subnet %q must be a private network such as 192.168.1.0/24", s))
			}
			subnets = append(subnets, p)
		}
		if err := aos.CheckHomeLAN(subnets); err != nil {
			return nil, sol.Errorf("bad_request", fmt.Sprintf("%s", err.Error()))
		}
		old := strings.Join(cfg.sharedSubnets(), ",")
		cfg.ShareSubnets = len(subnets) > 0
		cfg.Offer, cfg.HomeLAN = true, nil
		for _, p := range subnets {
			cfg.HomeLAN = append(cfg.HomeLAN, p.String())
		}
		if strings.Join(cfg.HomeLAN, ",") != old {
			// Clients with home access reconnect and get only what is offered now.
			x.mu.Lock()
			for id := range x.served {
				drop = append(drop, id)
			}
			x.mu.Unlock()
		}
	case "unoffer":
		cfg.Offer = false
		x.mu.Lock()
		for id := range x.served {
			drop = append(drop, id)
		}
		x.mu.Unlock()
	case "authorize", "revoke":
		id := args["device"]
		ref, err := identity.ParseID(id)
		if err != nil || identity.ID(ref) != id || id == d.DeviceID() || !d.listedSibling(id) {
			return nil, sol.Errorf("bad_request", "choose one of my other listed devices")
		}
		if op == "authorize" {
			if !isAnchor {
				return nil, sol.Errorf("forbidden", "only an Anchor can authorize exit clients")
			}
			cfg.Clients[id] = exitClientAuth{Authorized: time.Now().UTC()}
		} else {
			delete(cfg.Clients, id)
			drop = append(drop, id)
		}
	}
	if dry {
		return map[string]any{"dry_run": true, "operation": op, "offer": cfg.Offer, "home_lan": cfg.HomeLAN, "clients": len(cfg.Clients)}, nil
	}
	if err := d.saveExit(cfg); err != nil {
		return nil, err
	}
	x.mu.Lock()
	x.cfg.Offer, x.cfg.HomeLAN, x.cfg.Clients, x.cfg.ShareSubnets = cfg.Offer, cfg.HomeLAN, cfg.Clients, cfg.ShareSubnets
	x.mu.Unlock()
	for _, id := range drop {
		d.exitUnserve(id)
	}
	return d.exitStatusNow(true), nil
}

// exitAdmit decides whether peer p may open a tunnel now. Nothing about an earlier tunnel counts.
func (d *Daemon) exitAdmit(p session.Peer) (exitClientAuth, *session.Session, error) {
	x := &d.exit
	_, aos := x.platforms()
	x.mu.Lock()
	cfg := x.cfg
	auth, authorized := cfg.Clients[identity.ID(p.Device)]
	x.mu.Unlock()
	g := exitGrant{Enabled: cfg.Offer && authorized, ClientID: identity.ID(p.Device)}
	if aos == nil || aos.Available() != "" || !g.permits(d.Keyring, p) {
		return auth, nil, errExitUnauthorized
	}
	ss, ok := d.Sessions.Session(p.Device)
	if !ok || !ss.Peer().Device.Equal(p.Device) {
		return auth, nil, errExitUnauthorized
	}
	return auth, ss, nil
}

// acceptExit serves GET /p/solnet/exit on the Anchor: one client tunnel on this stream.
func (d *Daemon) acceptExit(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || r.Header.Get("Upgrade") != "sol-stream" {
		panic(http.ErrAbortHandler)
	}
	auth, ss, err := d.exitAdmit(p)
	if err != nil || ss.Anonymous() || !ss.Serves(r.Context()) {
		panic(http.ErrAbortHandler) // rule 7: no bytes to a refused peer
	}
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	if rw.Reader.Buffered() != 0 {
		c.Close()
		return
	}
	if _, err = c.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\n")); err != nil {
		c.Close()
		return
	}
	id := identity.ID(p.Device)
	x := &d.exit
	_, aos := x.platforms()
	x.aop.Lock()
	defer x.aop.Unlock()

	var dev tun.Device
	var cleanup func() error
	slot := -1
	keys, a, err := transport.ExitAnchorHello(c, func(req transport.ExitRequest) (transport.ExitAssignment, error) {
		// Re-check after the hello: authorization may have changed while it was in flight.
		if current, now, err := d.exitAdmit(p); err != nil || now != ss || current != auth {
			return transport.ExitAssignment{}, errors.New("not authorized")
		}
		x.mu.Lock()
		old, home := x.served[id], x.cfg.sharedSubnets()
		x.mu.Unlock()
		var subnets []netip.Prefix
		if req.HomeLAN {
			for _, s := range home {
				if p, err := netip.ParsePrefix(s); err == nil && privateSubnet(p) && p == p.Masked() {
					subnets = append(subnets, p)
				}
			}
		}
		// Reuse only this authorized device's unchanged transit policy. Hold
		// aop throughout. The old watcher's pointer check protects the new lease.
		if old != nil && old.sess != ss && old.sess.Alive() {
			a := exitSlotAssignment(old.slot)
			a.HomeLAN = subnets
			if sameExitAssignment(a, old.assign) && aos.CheckHomeLAN(subnets) == nil {
				if dev = retainExitDevice(old.dev); dev != nil {
					x.mu.Lock()
					delete(x.served, id)
					x.mu.Unlock()
					slot, cleanup = old.slot, old.cleanup
					dev = stageExitDevice(dev, old.link, exitHandshakeWait(ss.Path()))
					return a, nil
				}
			}
		}
		d.exitUnserve(id)
		x.mu.Lock()
		for i, owner := range x.slots {
			if owner == "" {
				slot = i
				x.slots[i] = id
				break
			}
		}
		x.mu.Unlock()
		if slot < 0 {
			return transport.ExitAssignment{}, errors.New("the Anchor serves too many devices")
		}
		a := exitSlotAssignment(slot)
		a.HomeLAN = subnets
		var err error
		if dev, cleanup, err = aos.Serve(slot, a); err != nil {
			d.log.Warn("exit: could not serve a client", "error", err)
			return transport.ExitAssignment{}, errors.New("the Anchor could not set up forwarding")
		}
		return a, nil
	})
	freeSlot := func() {
		if slot >= 0 {
			x.mu.Lock()
			if x.slots[slot] == id {
				x.slots[slot] = ""
			}
			x.mu.Unlock()
		}
	}
	if err != nil {
		if cleanup != nil {
			dev.Close()
			_ = cleanup()
		}
		freeSlot()
		c.Close()
		return
	}
	allowed := []netip.Prefix{netip.PrefixFrom(a.Client4.Addr(), 32), netip.PrefixFrom(a.Client6.Addr(), 128)}
	link, err := transport.StartExitLink(c, dev, keys, allowed, false)
	if err != nil {
		dev.Close()
		_ = cleanup()
		freeSlot()
		c.Close()
		return
	}
	if h, ok := dev.(*exitHandoff); ok {
		dev = h.Device // retain the kernel attachment, never a chain of old wrappers
	}
	s := &exitServed{slot: slot, dev: dev, link: link, cleanup: cleanup, sess: ss, assign: a, since: time.Now().UTC()}
	x.mu.Lock()
	x.served[id] = s
	x.mu.Unlock()
	d.log.Info("exit: serving a client", "device", id[:8], "home_lan", len(a.HomeLAN) > 0)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		select {
		case <-link.Done():
		case <-ss.Done():
		case <-d.ctx.Done():
		}
		x.aop.Lock()
		x.mu.Lock()
		cur := x.served[id]
		x.mu.Unlock()
		if cur == s {
			d.exitUnserve(id)
		}
		x.aop.Unlock()
	}()
}

// exitUnserve tears down a client's tunnel and transit policy. Called with aop held.
func (d *Daemon) exitUnserve(id string) {
	x := &d.exit
	x.mu.Lock()
	s, ok := x.served[id]
	if ok {
		delete(x.served, id)
		if x.slots[s.slot] == id {
			x.slots[s.slot] = ""
		}
	}
	x.mu.Unlock()
	if !ok {
		return
	}
	s.link.Close()
	if err := s.cleanup(); err != nil {
		d.log.Warn("exit: transit cleanup", "error", err)
	}
}

// exitSlotAssignment is slot n's addresses: a /30 in 10.90.0.0/24 and a /64 in fd90::/48.
// exitHandshakeWait is how long a new tunnel may take to complete its first WireGuard handshake
// before the attempt counts as failed. The handshake rides inside the Sol session, so it costs a
// round trip over whatever carries that session, plus wireguard-go's own retransmission: an
// initiation that is lost or late is resent after REKEY_TIMEOUT (5 s). The wait covers at least
// three initiations on a direct path and more over Tor, where one round trip can take seconds;
// a slow link then connects on the first attempt instead of looping through retries. It does
// not weaken fail-closed: until the handshake completes, the guard blocks public traffic.
func exitHandshakeWait(p session.PathInfo) time.Duration {
	switch p.Transport {
	case "tor", "i2p", "ble":
		return 45 * time.Second
	case "":
		return 45 * time.Second // the Anchor dialed us; its path is unknown here
	default:
		return 20 * time.Second
	}
}

func exitSlotAssignment(n int) transport.ExitAssignment {
	b := byte(4 * n)
	var v6 [16]byte
	v6[0], v6[1], v6[7] = 0xfd, 0x90, byte(n)
	a6, c6 := v6, v6
	a6[15], c6[15] = 1, 2
	return transport.ExitAssignment{
		Client4: netip.PrefixFrom(netip.AddrFrom4([4]byte{10, 90, 0, b + 2}), 30),
		Client6: netip.PrefixFrom(netip.AddrFrom16(c6), 64),
		Anchor4: netip.AddrFrom4([4]byte{10, 90, 0, b + 1}),
		Anchor6: netip.AddrFrom16(a6),
	}
}

// exitShort is the first 8 characters of a device ID, for logs.
func exitShort(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

//go:build linux && sol_exit_lab

package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/internal/transport"
	"github.com/apv022/sol/sdk/go/sol"
	"golang.zx2c4.com/wireguard/device"
)

const exitPathHTTP = "/p/solnet/exit"

type exitState struct {
	sync.Mutex
	offering     bool // local, volatile consent, distinct from the signed Anchor role
	grant        exitGrant
	grantSession *session.Session
	grantSeq     uint64
	expires      time.Time
	peer         string
	selected     string
	dev          *device.Device
	stream       net.Conn
	tx           *exitTransaction
	serving      bool
}

func exitActions() []sol.ActionSpec {
	return []sol.ActionSpec{{Name: "sol.solnet.exit", Effect: sol.EffectDestructive, Approval: sol.ApprovalAgents, Description: "Disposable Linux network only. Enable this Anchor locally, grant one paired device, turn on through a chosen Anchor, show status or explicitly turn off", Input: &sol.Schema{Type: "object", Required: []string{"operation"}, Properties: map[string]*sol.Schema{
		"operation": {Type: "string", Enum: enumOf([]string{"enable", "grant", "on", "reconnect", "off", "status"})}, "device": {Type: "string"},
	}}}}
}
func (d *Daemon) registerExit(m *http.ServeMux) { m.HandleFunc("GET "+exitPathHTTP, d.acceptExit) }

// Never run this adapter in the host network or outside the synthetic lab.
func labNamespace() bool {
	a, e := os.Readlink("/proc/self/ns/net")
	b, f := os.Readlink("/proc/1/ns/net")
	return e == nil && f == nil && a != b && os.Geteuid() == 0 && os.Getenv("SOL_EXIT_DISPOSABLE") == "1"
}
func labGuard() (bool, error) {
	out, err := exec.Command("nft", "list", "tables").Output()
	if err != nil {
		return false, fmt.Errorf("check exit guard: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "table inet sol_guard" {
			if err := exec.Command("nft", "list", "chain", "inet", "sol_guard", "sol_capture").Run(); err != nil {
				return false, fmt.Errorf("unrecognized exit guard: %w", err)
			}
			return true, nil
		}
	}
	return false, nil
}
func (x *exitState) closeTunnel() {
	if x.stream != nil {
		x.stream.Close()
		x.stream = nil
	}
	if x.dev != nil {
		x.dev.Close()
		x.dev = nil
	}
	x.peer = ""
	if x.serving {
		if exec.Command("nft", "delete", "table", "inet", "sol_transit").Run() == nil {
			x.serving = false
		}
	}
}

func (d *Daemon) changeExit(ctx context.Context, op, id string, dry bool) (any, error) {
	if !labNamespace() {
		return nil, sol.Errorf("forbidden", "requires the disposable exit network")
	}
	x := &d.exit
	x.Lock()
	defer x.Unlock()
	if x.grant.Enabled {
		b, err := d.Keyring.Bundle()
		if err != nil || b.Devices.Seq != x.grantSeq || !time.Now().Before(x.expires) || !x.grantSession.Alive() {
			x.grantSession = nil
			x.grant = exitGrant{}
		}
	}
	status := func() (any, error) {
		guard, err := labGuard()
		if err != nil {
			return nil, err
		}
		mode := "off"
		if x.offering {
			mode = "ready"
		}
		if guard {
			mode = "blocked"
		}
		if x.grant.Enabled {
			mode = "granted"
		}
		result := map[string]any{"offering": x.offering, "peer": x.peer, "grant": x.grant.ClientID, "guard": guard}
		if x.grant.Enabled {
			result["expires"] = x.expires
		}
		if x.serving {
			mode = "cleanup_required"
		}
		if x.dev != nil {
			mode = "configured"
			if x.serving {
				mode = "serving"
			} else if !guard {
				mode = "guard_missing"
			}
			// Do not expose the IPC response, which also contains key material.
			result["handshake"] = "unknown"
			if state, e := x.dev.IpcGet(); e == nil {
				result["handshake"] = exitHandshake(state, time.Now())
			}
		}
		result["mode"] = mode
		result["selected"] = x.selected
		return result, nil
	}
	switch op {
	case "status":
		return status()
	case "enable":
		if id != "" || !d.Keyring.IsAdmin() {
			return nil, errExitUnauthorized
		}
		b, e := d.Keyring.Bundle()
		if e != nil {
			return nil, e
		}
		me, ok := b.Devices.Find(d.Keyring.DevicePublic())
		if !ok || !me.Anchor() {
			return nil, errExitUnauthorized
		}
		guard, e := labGuard()
		if e != nil {
			return nil, e
		}
		if guard || x.dev != nil || x.tx != nil || x.serving {
			return nil, sol.Errorf("conflict", "switch Off first")
		}
		if _, e = transitPolicy(); e != nil {
			return nil, e
		}
		if dry {
			return map[string]bool{"dry_run": true}, nil
		}
		x.offering = true
		return status()
	case "off":
		if dry {
			return map[string]bool{"dry_run": true}, nil
		}
		x.offering = false
		x.grantSession = nil
		x.grant = exitGrant{}
		if x.tx == nil {
			x.closeTunnel()
		}
		if x.serving {
			return nil, fmt.Errorf("exit forwarding cleanup failed, retry Off")
		}
		guard, err := labGuard()
		if err != nil {
			return nil, err
		}
		if guard && (x.tx == nil || !x.tx.guarded) {
			x.tx = newExitTransaction(&labPlatform{x: x}, true)
		}
		if x.tx != nil {
			if err := x.tx.disable(); err != nil {
				return nil, err
			}
			x.tx = nil
		}
		x.selected = ""
		return status()
	}
	ref, err := identity.ParseID(id)
	if err != nil || identity.ID(ref) != id || !d.listedSibling(id) || id == d.DeviceID() {
		return nil, errExitUnauthorized
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok || ss.Peer().Relation != session.Self || !ss.Peer().Person.Equal(d.Keyring.Person()) {
		return nil, errExitUnauthorized
	}
	guard, err := labGuard()
	if err != nil {
		return nil, err
	}
	retry := op == "reconnect" && guard && x.selected == id && x.tx != nil && x.tx.guarded
	if x.serving || x.dev != nil || x.grant.Enabled || (guard && !retry) || (op == "reconnect" && !retry) {
		return nil, sol.Errorf("conflict", "switch Off before a new selection")
	}
	if (op == "grant") != x.offering {
		return nil, errExitUnauthorized
	}
	if op == "grant" {
		if _, err := transitPolicy(); err != nil {
			return nil, err
		}
		g := exitGrant{Enabled: true, ClientID: id}
		if !d.Keyring.IsAdmin() || !g.permits(d.Keyring, ss.Peer()) {
			return nil, errExitUnauthorized
		}
		if dry {
			return map[string]bool{"dry_run": true}, nil
		}
		bundle, err := d.Keyring.Bundle()
		if err != nil {
			return nil, err
		}
		x.grantSession = ss
		x.grantSeq = bundle.Devices.Seq
		x.expires = time.Now().Add(5 * time.Minute)
		x.grant = g
		return status()
	}
	b, err := d.Keyring.Bundle()
	if err != nil {
		return nil, err
	}
	anchor, ok := b.Devices.Find(ref)
	if (op != "on" && !retry) || !ok || !anchor.Anchor() {
		return nil, errExitUnauthorized
	}
	if dry {
		return map[string]bool{"dry_run": true}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	c, err := openUpgrade(ctx, ss, exitPathHTTP)
	if err != nil {
		return nil, err
	}
	if err = d.startExit(ss, c, false); err != nil {
		c.Close()
		return nil, err
	}
	return status()
}

func (d *Daemon) acceptExit(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || !labNamespace() || r.Header.Get("Upgrade") != "sol-stream" {
		panic(http.ErrAbortHandler)
	}
	x := &d.exit
	x.Lock()
	defer x.Unlock()
	ss, ok := d.Sessions.Session(p.Device)
	bundle, err := d.Keyring.Bundle()
	if !x.offering || err != nil || bundle.Devices.Seq != x.grantSeq || !time.Now().Before(x.expires) || x.grantSession != ss || !ok || x.dev != nil || !x.grant.permits(d.Keyring, p) {
		panic(http.ErrAbortHandler)
	}
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	if rw.Reader.Buffered() != 0 {
		c.Close()
		return
	}
	x.grantSession = nil
	x.grant = exitGrant{}
	if _, err = c.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\n")); err != nil {
		c.Close()
		return
	}
	if err = d.startExit(ss, c, true); err != nil {
		c.Close()
		d.log.Warn("exit unavailable", "error", err)
	}
}

func (d *Daemon) startExit(ss *session.Session, c net.Conn, anchor bool) error {
	x := &d.exit
	b, err := d.Keyring.Bundle()
	if err != nil {
		return err
	}
	valid := func() bool {
		select {
		case <-ss.Retired():
			return false
		case <-d.ctx.Done():
			return false
		default:
		}
		now, e := d.Keyring.Bundle()
		return e == nil && now.Devices.Seq == b.Devices.Seq
	}
	if anchor && !(exitGrant{Enabled: true, ClientID: identity.ID(ss.Peer().Device)}).permits(d.Keyring, ss.Peer()) {
		return errExitUnauthorized
	}
	dev, done, err := transport.ExitTunnel(c, anchor, valid)
	if err != nil {
		return err
	}
	x.dev, x.stream, x.peer = dev, c, identity.ID(ss.Peer().Device)
	if anchor {
		if err = installTransit(); err == nil {
			x.serving = true
			err = labAddresses("10.90.0.1/30", "fd90::1/64")
		}
	} else {
		// A reconnect uses the same authenticated TCP session that the guard
		// already admits. Never open a direct route to establish a new session.
		if x.selected != "" && x.tx != nil && x.tx.guarded {
			err = x.tx.resume(func() bool { return x.selected == x.peer && valid() })
		} else {
			x.tx = newExitTransaction(&labPlatform{x: x, private: netip.PrefixFrom(netip.AddrFrom16(solnetPrefix(d.Keyring.Person())), 48)}, false)
			err = x.tx.enable(valid)
			if x.tx.guarded {
				x.selected = identity.ID(ss.Peer().Device)
			}
		}
	}
	if err != nil {
		x.closeTunnel()
		return err
	}
	go func() {
		select {
		case <-done:
		case <-ss.Retired():
		case <-d.ctx.Done():
		}
		x.Lock()
		defer x.Unlock()
		if x.dev == dev {
			if x.tx != nil {
				_ = x.tx.disconnected()
			}
			x.closeTunnel()
		}
	}()
	return nil
}

type labPlatform struct {
	x       *exitState
	private netip.Prefix
}

func labAddresses(v4, v6 string) error {
	for _, cmd := range [][]string{{"addr", "add", v4, "dev", "sole0"}, {"-6", "addr", "add", v6, "dev", "sole0", "nodad"}, {"link", "set", "sole0", "up"}} {
		if b, err := exec.Command("ip", cmd...).CombinedOutput(); err != nil {
			return fmt.Errorf("exit interface: %s %w", b, err)
		}
	}
	return nil
}

func (p *labPlatform) installExitGuard() error {
	local, ok := p.x.stream.LocalAddr().(*net.TCPAddr)
	remote, rok := p.x.stream.RemoteAddr().(*net.TCPAddr)
	if !ok || !rok || local.IP.To4() == nil || remote.IP.To4() == nil || remote.IP.IsLoopback() {
		return errExitUnauthorized
	}
	iface, err := net.InterfaceByName(os.Getenv("SOL_EXIT_CONTROL"))
	if err != nil || iface.Name == "sol0" || iface.Name == "sole0" {
		return errExitUnauthorized
	}
	// The established connection must be on-link, so installing the default
	// route cannot recursively send the transport into its own tunnel.
	out, err := exec.Command("ip", "-4", "route", "get", remote.IP.String(), "from", local.IP.String()).Output()
	if err != nil || hasWord(string(out), "via") || !strings.Contains(" "+strings.Join(strings.Fields(string(out)), " ")+" ", " dev "+iface.Name+" ") {
		return errExitUnauthorized
	}
	if !p.private.IsValid() || !p.private.Addr().Is6() || p.private.Bits() != 48 {
		return errExitUnauthorized
	}
	rule := fmt.Sprintf(`create table inet sol_guard
add chain inet sol_guard output { type filter hook output priority filter; policy drop; }
add chain inet sol_guard sol_capture
add rule inet sol_guard output jump sol_capture
add rule inet sol_guard output oifname "lo" accept
add rule inet sol_guard output oifname "sol0" ip6 daddr %s accept
add rule inet sol_guard output meta oif %d ip saddr %s ip daddr %s tcp sport %d tcp dport %d ct state established accept
add rule inet sol_guard output meta nfproto ipv4 counter drop
add rule inet sol_guard output meta nfproto ipv6 counter drop
`, p.private, iface.Index, local.IP.String(), remote.IP.String(), local.Port, remote.Port)
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rule)
	if b, e := cmd.CombinedOutput(); e != nil {
		return fmt.Errorf("guard: %s %w", b, e)
	}
	return nil
}
func (p *labPlatform) stageExitCapture() error {
	if err := labAddresses("10.90.0.2/30", "fd90::2/64"); err != nil {
		return err
	}
	for _, family := range []string{"-4", "-6"} {
		if err := exec.Command("ip", family, "route", "add", "default", "dev", "sole0", "metric", "10").Run(); err != nil {
			return err
		}
	}
	return nil
}
func (p *labPlatform) switchExit() error {
	// A successful route add need not win against policy rules or another
	// default. Keep the guard closed until both actual lookups select us.
	for _, key := range []string{"SOL_EXIT_ALLOW4", "SOL_EXIT_ALLOW6"} {
		target, e := netip.ParsePrefix(os.Getenv(key))
		if e != nil {
			return errExitUnauthorized
		}
		path, e := exec.Command("ip", "route", "get", target.Addr().String()).Output()
		if e != nil || !strings.Contains(" "+strings.Join(strings.Fields(string(path)), " ")+" ", " dev sole0 ") {
			return fmt.Errorf("exit route did not win for both address families")
		}
	}
	iface, err := net.InterfaceByName("sole0")
	if err != nil {
		return err
	}
	return exec.Command("nft", "insert", "rule", "inet", "sol_guard", "sol_capture", "meta", "oif", fmt.Sprint(iface.Index), "accept").Run()
}
func (p *labPlatform) clearExitCapture() error {
	err := exec.Command("nft", "flush", "chain", "inet", "sol_guard", "sol_capture").Run()
	p.x.closeTunnel()
	if err != nil {
		return fmt.Errorf("close guarded tunnel: %w", err)
	}
	if _, err := net.InterfaceByName("sole0"); err == nil {
		return fmt.Errorf("exit interface still present")
	}
	return nil
}
func (p *labPlatform) removeExitGuard() error {
	return exec.Command("nft", "delete", "table", "inet", "sol_guard").Run()
}

// The host owns an independent deny-by-default boundary for the lifetime
// of the single grant. Other forwarding, NAT and host policy stay untouched.
func transitPolicy() (string, error) {
	up, err := net.InterfaceByName(os.Getenv("SOL_EXIT_UPLINK"))
	if err != nil || up.Flags&net.FlagLoopback != 0 || up.Flags&net.FlagUp == 0 || up.Name == "sole0" || up.Name == "sol0" {
		return "", fmt.Errorf("choose an active disposable exit uplink")
	}
	v4, e4 := netip.ParsePrefix(os.Getenv("SOL_EXIT_ALLOW4"))
	v6, e6 := netip.ParsePrefix(os.Getenv("SOL_EXIT_ALLOW6"))
	if e4 != nil || e6 != nil || !v4.Addr().Is4() || !v6.Addr().Is6() || v6.Addr().Is4In6() || v4.Bits() != 32 || v6.Bits() != 128 {
		return "", fmt.Errorf("configure one IPv4 /32 and one IPv6 /128 disposable observer")
	}
	for _, path := range []string{"/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv6/conf/all/forwarding"} {
		b, e := os.ReadFile(path)
		if e != nil || strings.TrimSpace(string(b)) != "1" {
			return "", fmt.Errorf("both IP families must already support forwarding")
		}
	}
	// Keep the fixture destination fence independent of the uplink policy.
	// Both are installed atomically. There is no unfenced mode.
	return fmt.Sprintf(`create table inet sol_transit
add chain inet sol_transit fixture { type filter hook forward priority -20; policy accept; }
add rule inet sol_transit fixture iifname "sole0" ip daddr != %[2]s drop
add rule inet sol_transit fixture iifname "sole0" ip6 daddr != %[3]s drop
add chain inet sol_transit local { type filter hook input priority -10; policy accept; }
add rule inet sol_transit local iifname "sole0" drop
add chain inet sol_transit forward { type filter hook forward priority -10; policy accept; }
add rule inet sol_transit forward iifname "sole0" ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.88.99.0/24, 192.168.0.0/16, 224.0.0.0/3 } drop
add rule inet sol_transit forward iifname "sole0" ip6 daddr != 2000::/3 drop
add rule inet sol_transit forward iifname "sole0" meta oif %[1]d ip saddr 10.90.0.2 accept
add rule inet sol_transit forward iifname "sole0" meta oif %[1]d ip6 saddr fd90::2 accept
add rule inet sol_transit forward iifname "sole0" drop
add rule inet sol_transit forward meta iif %[1]d oifname "sole0" ct state established,related accept
add rule inet sol_transit forward oifname "sole0" drop
add chain inet sol_transit post { type nat hook postrouting priority srcnat; policy accept; }
add rule inet sol_transit post iifname "sole0" meta oif %[1]d ip saddr 10.90.0.2 masquerade
add rule inet sol_transit post iifname "sole0" meta oif %[1]d ip6 saddr fd90::2 masquerade
`, up.Index, v4, v6), nil
}

func installTransit() error {
	policy, err := transitPolicy()
	if err != nil {
		return err
	}
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(policy)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("restrict transit: %w %s", err, out)
	}
	return nil
}

func exitHandshake(state string, now time.Time) string {
	for _, line := range strings.Split(state, "\n") {
		if v, ok := strings.CutPrefix(line, "last_handshake_time_sec="); ok {
			sec, e := strconv.ParseInt(v, 10, 64)
			if e != nil || sec < 0 || sec > now.Unix() {
				return "unknown"
			}
			if sec == 0 {
				return "pending"
			}
			if now.Sub(time.Unix(sec, 0)) > 3*time.Minute {
				return "stale"
			}
			return "recent"
		}
	}
	return "unknown"
}

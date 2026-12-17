//go:build linux && sol_exit_lab

package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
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
	grant        exitGrant
	grantSession *session.Session
	grantSeq     uint64
	expires      time.Time
	peer         string
	dev          *device.Device
	stream       net.Conn
	tx           *exitTransaction
}

func exitActions() []sol.ActionSpec {
	return []sol.ActionSpec{{Name: "sol.solnet.exit", Effect: sol.EffectDestructive, Approval: sol.ApprovalAgents, Description: "Disposable Linux network only. Grant one paired device on this Anchor, turn on through a chosen Anchor, show status or explicitly turn off", Input: &sol.Schema{Type: "object", Required: []string{"operation"}, Properties: map[string]*sol.Schema{
		"operation": {Type: "string", Enum: enumOf([]string{"grant", "on", "off", "status"})}, "device": {Type: "string"},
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
}

func (d *Daemon) changeExit(ctx context.Context, op, id string, dry bool) (any, error) {
	if !labNamespace() {
		return nil, sol.Errorf("forbidden", "requires the disposable exit network")
	}
	x := &d.exit
	x.Lock()
	defer x.Unlock()
	if x.grant.Enabled && (!time.Now().Before(x.expires) || !x.grantSession.Alive()) {
		x.grantSession = nil
		x.grant = exitGrant{}
	}
	status := func() (any, error) {
		guard, err := labGuard()
		if err != nil {
			return nil, err
		}
		mode := "off"
		if guard {
			mode = "blocked"
		}
		if x.grant.Enabled {
			mode = "granted"
		}
		if x.dev != nil {
			mode = "configured"
		}
		return map[string]any{"mode": mode, "peer": x.peer, "grant": x.grant.ClientID}, nil
	}
	switch op {
	case "status":
		return status()
	case "off":
		if dry {
			return map[string]bool{"dry_run": true}, nil
		}
		x.grantSession = nil
		x.grant = exitGrant{}
		x.closeTunnel()
		guard, err := labGuard()
		if err != nil {
			return nil, err
		}
		if x.tx == nil && guard {
			x.tx = newExitTransaction(&labPlatform{x: x}, true)
		}
		if x.tx != nil {
			if err := x.tx.disable(); err != nil {
				return nil, err
			}
			x.tx = nil
		}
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
	if x.dev != nil || x.grant.Enabled || guard {
		return nil, sol.Errorf("conflict", "switch Off before a new selection")
	}
	if op == "grant" {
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
	if op != "on" || !ok || !anchor.Anchor() {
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
	if err != nil || bundle.Devices.Seq != x.grantSeq || !time.Now().Before(x.expires) || x.grantSession != ss || !ok || x.dev != nil || !x.grant.permits(d.Keyring, p) {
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
		err = labAddresses("10.90.0.1/30", "fd90::1/64")
	} else {
		x.tx = newExitTransaction(&labPlatform{x: x}, false)
		err = x.tx.enable(valid)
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

type labPlatform struct{ x *exitState }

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
	if !ok || !rok || local.IP.String() != "192.0.2.1" || remote.IP.String() != "192.0.2.2" {
		return errExitUnauthorized
	}
	rule := fmt.Sprintf(`create table inet sol_guard
add chain inet sol_guard output { type filter hook output priority filter; policy drop; }
add rule inet sol_guard output oifname "lo" accept
add rule inet sol_guard output oifname "sol0" accept
add rule inet sol_guard output oifname "cu" ip saddr 192.0.2.1 ip daddr 192.0.2.2 tcp sport %d tcp dport %d ct state established accept
add rule inet sol_guard output meta nfproto ipv4 counter drop
add rule inet sol_guard output meta nfproto ipv6 counter drop
`, local.Port, remote.Port)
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
	iface, err := net.InterfaceByName("sole0")
	if err != nil {
		return err
	}
	return exec.Command("nft", "insert", "rule", "inet", "sol_guard", "output", "meta", "oif", fmt.Sprint(iface.Index), "accept").Run()
}
func (p *labPlatform) clearExitCapture() error {
	p.x.closeTunnel()
	if _, err := net.InterfaceByName("sole0"); err == nil {
		return fmt.Errorf("exit interface still present")
	}
	return nil
}
func (p *labPlatform) removeExitGuard() error {
	return exec.Command("nft", "delete", "table", "inet", "sol_guard").Run()
}

package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/gateway"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

const gatewayPath = "/p/gateway/v1/"

// GatewayRoute is a local, device-specific authorization. The two ends
// independently approve the same policy. No request selects a destination.
type GatewayRoute struct {
	AccessHash string `json:"access_hash,omitempty"`
	Role       string `json:"role"`
	Domain     string `json:"domain"`
	Person     string `json:"person"`
	Device     string `json:"device"`
	Service    string `json:"service"`
	Prefix     string `json:"prefix"`
	Mode       string `json:"mode"`
	Listen     string `json:"listen,omitempty"`
	Confirm    string `json:"confirm,omitempty"`
	Enabled    bool   `json:"enabled"`
	Port       int    `json:"port,omitempty"`
}

type gatewayGrant struct {
	GatewayRoute
	Registration string `json:"registration,omitempty"`
}

type gatewayStatus struct {
	GatewayRoute
	Active int    `json:"active"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

type gatewayEntry struct {
	since    time.Time
	attempts int
	grant    gatewayGrant
	streams  map[*gatewayOp]context.CancelFunc
}
type gatewayOp struct{ marker byte }
type gatewayState struct {
	sync.Mutex
	routes  map[string]*gatewayEntry
	servers map[string]*edgeServer
}

func (r GatewayRoute) policy() gateway.Policy {
	return gateway.Policy{Domain: r.Domain, Prefix: r.Prefix, Mode: r.Mode}
}
func (r GatewayRoute) isRelay() bool { return r.Mode == "nostr-private" || r.Mode == "nostr-public" }
func (r GatewayRoute) validatePolicy() error {
	if r.isRelay() {
		return (gateway.Relay{Policy: r.policy(), AccessHash: r.AccessHash}).Validate()
	}
	if r.AccessHash != "" {
		return sol.Errorf("bad_request", "access hash requires a private relay")
	}
	return r.policy().Validate()
}
func (r GatewayRoute) binding() string {
	if r.isRelay() {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{"nostr-v1", r.Domain, r.Service, r.Prefix, r.Mode, r.AccessHash}, "\x00"))))
	}

	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{r.Domain, r.Service, r.Prefix, r.Mode}, "\x00"))))
}
func (d *Daemon) gatewayFile() string { return filepath.Join(d.dir, "gateway.json") }
func (d *Daemon) certDir() string     { return filepath.Join(d.dir, "gateway-certs") }
func (d *Daemon) certFiles(domain string) (string, string) {
	dir := filepath.Join(d.certDir(), domain)
	return filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
}

func (d *Daemon) startGateway() {
	g := &d.gateway
	g.Lock()
	defer g.Unlock()
	var saved []gatewayGrant
	// Only load daemon-written grants. Refuse repeated, unknown or
	// case-folded policy fields rather than silently upgrading a route.
	data, err := os.ReadFile(d.gatewayFile())
	if !os.IsNotExist(err) {
		if err != nil || json.Unmarshal(data, &saved) != nil || saved == nil {
			d.log.Error("invalid gateway configuration; disabled")
			return
		}
		canonical, _ := json.MarshalIndent(saved, "", "  ")
		if !bytes.Equal(data, canonical) {
			d.log.Error("ambiguous gateway configuration; disabled")
			return
		}
	}
	if len(saved) > 64 {
		d.log.Error("invalid gateway configuration; disabled")
		return
	}
	g.servers = map[string]*edgeServer{}
	g.routes = map[string]*gatewayEntry{}
	for _, v := range saved {
		if v.validatePolicy() != nil || g.routes[v.Domain] != nil {
			g.routes = nil
			d.log.Error("invalid gateway route; disabled")
			return
		}
		g.routes[v.Domain] = &gatewayEntry{grant: v}
	}
	for _, e := range g.routes {
		if e.grant.Enabled && e.grant.Role == "edge" && d.validateGrant(e.grant) == nil {
			if err := d.listenEdge(e.grant.Listen); err != nil {
				d.log.Warn("gateway listener unavailable; check Settings")
			}
		}
	}
}
func (d *Daemon) closeGateway() {
	g := &d.gateway
	g.Lock()
	for _, e := range g.routes {
		e.cut()
	}
	g.routes = nil
	listeners := g.servers
	g.servers = nil
	g.Unlock()
	for _, s := range listeners {
		_ = s.Close()
	}
}
func (e *gatewayEntry) cut() {
	for _, stop := range e.streams {
		stop()
	}
}
func (d *Daemon) saveGateway() error {
	list := []gatewayGrant{}
	for _, e := range d.gateway.routes {
		list = append(list, e.grant)
	}
	slices.SortFunc(list, func(a, b gatewayGrant) int { return strings.Compare(a.Domain, b.Domain) })
	b, _ := json.MarshalIndent(list, "", "  ")
	if fsutil.WriteFileAtomic(d.gatewayFile(), b, 0600) != nil {
		return sol.Errorf("unavailable", "could not persist gateway settings")
	}
	return nil
}

// Check current signed membership even for an already authenticated session.
func (d *Daemon) gatewayPeer(r GatewayRoute) bool {
	person, err := identity.ParseID(r.Person)
	if err != nil || person.Equal(d.Keyring.Person()) || !d.Contacts.IsContact(person) {
		return false
	}
	device, err := identity.ParseID(r.Device)
	if err != nil {
		return false
	}
	_, devices, ok := d.Cache.Latest(person)
	if !ok {
		return false
	}
	_, ok = devices.Find(device)
	return ok
}

func (d *Daemon) gatewaySession(r GatewayRoute) *session.Session {
	ref, err := identity.ParseID(r.Device)
	if err != nil {
		return nil
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok || ss.Peer().Relation != session.Contact || identity.ID(ss.Peer().Person) != r.Person || identity.ID(ss.Peer().Device) != r.Device {
		return nil
	}
	return ss
}

func (d *Daemon) localService(r GatewayRoute, bind bool) (int, string, error) {
	ps := d.ports
	ps.mu.Lock()
	defer ps.mu.Unlock()
	s, ok := ps.services[r.Service]
	if !ok || !s.HTTP || s.Port < 1 || s.Port > 65535 {
		return 0, "", sol.Errorf("forbidden", "use a registered HTTP service")
	}
	for _, alias := range ps.services {
		if alias.Port == s.Port && slices.Contains(alias.People, r.Person) {
			return 0, "", sol.Errorf("forbidden", "use a registered HTTP service without a raw share to this contact")
		}
	}
	for _, t := range ps.tunnels {
		if t.cfg.Port == s.Port {
			return 0, "", sol.Errorf("forbidden", "cannot publish a tunnel")
		}
	}
	rev := ps.revision[s.Name]
	if bind && rev == "" {
		rev = randomHex(16)
		ps.revision[s.Name] = rev
		if ps.saveServicesLocked() != nil {
			delete(ps.revision, s.Name)
			return 0, "", sol.Errorf("unavailable", "cannot bind service")
		}
	}
	return s.Port, rev, nil
}

func (d *Daemon) validateGrant(v gatewayGrant) error { return d.reviewGateway(v, false) }

func (d *Daemon) reviewGateway(v gatewayGrant, staging bool) error {
	r := v.GatewayRoute
	if err := r.validatePolicy(); err != nil {
		return sol.Errorf("bad_request", "check domain, exact relay path, access mode and private access hash")
	}
	if !serviceNameRe.MatchString(r.Service) {
		return sol.Errorf("bad_request", "invalid service name")
	}
	if !d.serviceAdmin(d.Keyring.DevicePublic()) || !d.gatewayPeer(r) {
		return sol.Errorf("forbidden", "a local manager and a separate paired contact device are required")
	}
	switch r.Role {
	case "origin":
		port, rev, err := d.localService(r, false)
		if err != nil {
			return err
		}
		if r.Listen != "" || (!staging && rev == "") || v.Registration != rev || port != r.Port || d.sealedPort(port) {
			return sol.Errorf("forbidden", "private or changed service; review the registration and save again")
		}
	case "edge":
		host, p, err := net.SplitHostPort(r.Listen)
		n, _ := strconv.Atoi(p)
		ip, e := netip.ParseAddr(host)
		if runtime.GOOS != "linux" || err != nil || n < 1 || n > 65535 || p != strconv.Itoa(n) || host != "" && (e != nil || ip.Zone() != "" || ip.IsMulticast()) || d.sealedPort(n) {
			return sol.Errorf("bad_request", "use Linux and an available IP:port or :443")
		}
	default:
		return sol.Errorf("bad_request", "choose origin or edge")
	}
	return nil
}

func (d *Daemon) invalidateGateway(person string) {
	g := &d.gateway
	g.Lock()
	defer g.Unlock()
	changed := false
	for _, e := range g.routes {
		v := e.grant
		if v.Enabled && ((person != "" && v.Person == person) || d.validateGrant(v) != nil) {
			e.cut()
			e.grant.Enabled = false
			changed = true
		}
	}
	if changed {
		d.trimListeners()
		if d.saveGateway() != nil {
			d.log.Error("could not persist gateway revocation")
		}
		d.emit("gateway", nil)
	}
}

func (d *Daemon) routeStatus(e *gatewayEntry) gatewayStatus {
	r := e.grant.GatewayRoute
	s := gatewayStatus{GatewayRoute: r, State: "paused", Active: len(e.streams)}
	if !r.Enabled {
		return s
	}
	s.State = "blocked"
	if err := d.validateGrant(e.grant); err != nil {
		s.Detail = err.Error()
		return s
	}
	if r.Role == "edge" {
		cert, key := d.certFiles(r.Domain)
		exp, err := gateway.ValidateCertificate(r.Domain, cert, key)
		if err != nil {
			s.Detail = "Check certificate, key permissions and expiry"
			return s
		}
		if d.gateway.servers[r.Listen] == nil {
			s.Detail = "Listener unavailable. Check address and port, then resume."
			return s
		}
		s.Detail = "TLS expires " + exp.UTC().Format(time.DateOnly)
	}
	s.State = "ready"
	if d.gatewaySession(r) == nil {
		s.State = "offline"
		s.Detail = "Contact device offline"
	}
	return s
}

func (d *Daemon) gatewayList() any {
	peers := []map[string]string{}
	for _, p := range d.People() {
		for _, dv := range p.Devices {
			name := p.DisplayName
			if dv.Name != "" {
				name += " · " + dv.Name
			}
			peers = append(peers, map[string]string{"name": name, "person": p.ID, "device": dv.ID})
		}
	}
	routes := []gatewayStatus{}
	for _, e := range d.gateway.routes {
		routes = append(routes, d.routeStatus(e))
	}
	slices.SortFunc(routes, func(a, b gatewayStatus) int { return strings.Compare(a.Domain, b.Domain) })
	return map[string]any{"person": d.PersonID(), "device": d.DeviceID(), "routes": routes, "services": d.ports.Services(), "peers": peers, "linux": runtime.GOOS == "linux", "cert_dir": d.certDir()}
}

// GatewayAction changes this device only. Set always stages a paused policy.
func (d *Daemon) GatewayAction(ctx context.Context, op string, r GatewayRoute, dry bool) (any, error) {
	g := &d.gateway
	g.Lock()
	if op == "check" && !dry {
		e := g.routes[r.Domain]
		if e == nil {
			g.Unlock()
			return nil, sol.Errorf("not_found", "unknown gateway route")
		}
		s := d.routeStatus(e)
		g.Unlock()
		return d.checkGateway(ctx, s), nil
	}
	defer g.Unlock()
	if g.routes == nil {
		return nil, sol.Errorf("unavailable", "gateway settings unavailable")
	}
	if op == "status" {
		return d.gatewayList(), nil
	}
	old := g.routes[r.Domain]
	if old == nil && op != "set" {
		return nil, sol.Errorf("not_found", "unknown gateway route")
	}
	var next gatewayGrant
	if old != nil {
		next = old.grant
	}
	switch op {
	case "set":
		if old != nil && old.grant.Enabled {
			return nil, sol.Errorf("conflict", "pause before editing")
		}
		if r.Confirm != r.Domain || r.Domain == "" {
			return nil, sol.Errorf("bad_request", "confirm the exact public domain")
		}
		if old == nil && len(g.routes) >= 64 {
			return nil, sol.Errorf("conflict", "route limit reached")
		}
		r.Enabled = false
		r.Confirm = ""
		r.Port = 0
		next = gatewayGrant{GatewayRoute: r}
		if r.Role == "origin" {
			port, rev, err := d.localService(r, false)
			if err != nil {
				return nil, err
			}
			next.Port = port
			next.Registration = rev
		}
		if err := d.reviewGateway(next, true); err != nil {
			return nil, err
		}
		if !dry && r.Role == "origin" && next.Registration == "" {
			port, rev, err := d.localService(r, true)
			if err != nil {
				return nil, err
			}
			if port != next.Port {
				return nil, sol.Errorf("conflict", "service changed; review again")
			}
			next.Registration = rev
		}
	case "check":
		return d.routeStatus(old), nil
	case "resume":
		if err := d.validateGrant(next); err != nil {
			return nil, err
		}
		if next.Role == "edge" {
			cert, key := d.certFiles(r.Domain)
			if _, err := gateway.ValidateCertificate(r.Domain, cert, key); err != nil {
				return nil, sol.Errorf("bad_request", "check TLS certificate, expiry and private key permissions")
			}
			if !dry {
				if err := d.listenEdge(next.Listen); err != nil {
					return nil, err
				}
			}
		}
		if next.Enabled {
			return d.routeStatus(old), nil
		}
		next.Enabled = true
	case "pause", "remove":
		next.Enabled = false
	default:
		return nil, sol.Errorf("bad_request", "unknown gateway operation")
	}
	if dry {
		return next.GatewayRoute, nil
	}
	e := &gatewayEntry{grant: next}
	if op == "remove" {
		delete(g.routes, r.Domain)
	} else {
		g.routes[r.Domain] = e
	}
	if err := d.saveGateway(); err != nil {
		if old != nil {
			g.routes[r.Domain] = old
		} else {
			delete(g.routes, r.Domain)
		}
		d.trimListeners()
		return nil, err
	}
	if old != nil {
		old.cut()
	}
	d.trimListeners()
	d.emit("gateway", map[string]string{"domain": r.Domain})
	return d.routeStatus(e), nil
}

package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/internal/solnet"
	"github.com/apv022/sol/sdk/go/sol"
)

// Solnet (design/SOLNET.md) is my personal network: every device on my signed list gets a
// stable IPv6 ULA address in a /48 derived from my person reference and a stable .sol name. It
// is opt-in per device.
//
// User mode (built): the device holds its address in a user-space TCP/IP stack
// (internal/solnet) and packets between my devices ride the existing sessions on a packet
// stream (GET /p/solnet, "Upgrade: sol-stream"). Programs reach it through an opt-in SOCKS5
// proxy on 127.0.0.1 and `sol nc` (POST /admin/v1/solnet/connect). System mode (a TUN
// interface) is not built.
//
// Invariants:
//   - Only my own devices: a stream is opened only to, and accepted only from, a session whose
//     verified person is me (relation self) and whose device is on my current signed list.
//     Contacts never get Solnet; they reach shared services through `sol tunnel`.
//   - Both ends opted in: a device with Solnet off refuses the stream by closing it without a
//     byte (rule 7). Older nodes answer 404, which is a refusal too.
//   - Every packet is checked against the stream's authenticated device (solnet.Check).
//   - Turning Solnet on exposes nothing new: an inbound connection to port P on my address is
//     forwarded to 127.0.0.1:P only while P is the port of one of my `sol service` entries
//     (which my own devices may always open) and not Sol's own (ownPort). Removing or changing
//     the service cuts those connections, as it cuts tunnel streams.
//   - Turning Solnet off, removing a device from the list, or the session ending stops the
//     traffic at once (solnet.Stack Close, Prune; a stream dies with its session).
//   - The proxy serves only the daemon's own OS user (peercred.go, as browser auto-login) and
//     only Solnet destinations, so it is never an open proxy to the internet.

// SolnetPath is the session endpoint of the Solnet packet stream (design/PROTOCOL.md).
const SolnetPath = "/p/solnet"

// SolnetConnectPath is the admin endpoint `sol nc` upgrades to a TCP stream through Solnet.
const SolnetConnectPath = "/admin/v1/solnet/connect"

// DefaultSolnetProxy is the port the UI suggests for the SOCKS5 proxy (Tailscale's userspace
// default, so existing ssh and browser settings carry over).
const DefaultSolnetProxy = 1055

// solnetDialTimeout bounds one connection through Solnet (opening the stream and the TCP
// handshake), for the proxy and `sol nc`.
const solnetDialTimeout = 20 * time.Second

// solnetDevice is one listed device in the directory.
type solnetDevice struct {
	Alias   string `json:"alias,omitempty"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	Address string `json:"address"`
	This    bool   `json:"this"`
	Online  bool   `json:"online"`
	Path    string `json:"path,omitempty"`
	// Reachable: my packet stream to the device is up (it has Solnet on and accepted it).
	Reachable bool `json:"reachable"`
}

// solnetService is one of this device's shared services, reachable over Solnet from my other
// devices.
type solnetService struct {
	LocalSite string `json:"local_site,omitempty"`
	Site      string `json:"site,omitempty"`
	Contacts  bool   `json:"contacts,omitempty"`
	HTTP      bool   `json:"http"`
	Name      string `json:"name"`
	Port      int    `json:"port"`
}

// solnetStatus is sol.solnet.status: whether this device opted in, how it routes, and the
// directory.
type solnetStatus struct {
	UIPort        int        `json:"ui_port,omitempty"`
	Exit          exitStatus `json:"exit"`
	VPN           *solnetVPN `json:"vpn,omitempty"`
	DNSAction     string     `json:"dns_action,omitempty"`
	Authorization string     `json:"authorization,omitempty"`
	Enabled       bool       `json:"enabled"`
	// Routing is "off", "user" (the user-space stack is up: proxy and sol nc), "system" (an
	// interface too: every program reaches my devices by name) or "error" (Detail says why).
	Routing string `json:"routing"`
	// System is whether system mode is switched on here; SystemError says why it is not up
	// (no permission yet, a route conflict, waiting for Android's VPN). Interface is its name
	// and Resolver how .sol names resolve (systemd-resolved, vpn, or why not).
	System      bool   `json:"system"`
	SystemError string `json:"system_error,omitempty"`
	Interface   string `json:"interface,omitempty"`
	Resolver    string `json:"resolver,omitempty"`
	DNS         string `json:"dns,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	Address     string `json:"address,omitempty"`
	// ProxyPort is the configured SOCKS5 port (0: off); Proxy is where it listens now, and
	// ProxyError why it does not.
	ProxyPort  int    `json:"proxy_port"`
	Proxy      string `json:"proxy,omitempty"`
	ProxyError string `json:"proxy_error,omitempty"`
	// Services are the ports my other devices reach over Solnet: this device's `sol service`
	// entries.
	Services []solnetService `json:"services"`
	Devices  []solnetDevice  `json:"devices"`
}

// solnetPrefix is the personal /48: fd + 40 bits of a domain-separated hash of the person.
func solnetPrefix(person identity.Ref) [16]byte {
	sum := sha256.Sum256(append([]byte("solnet/v1/personal\x00"), person...))
	var addr [16]byte
	addr[0] = 0xfd
	copy(addr[1:6], sum[:5])
	return addr
}

// solnetAddr is a device's address: the personal prefix, subnet zero, and 64 bits of a
// domain-separated hash of the device.
func solnetAddr(prefix [16]byte, device identity.Ref) netip.Addr {
	addr := prefix
	sum := sha256.Sum256(append([]byte("solnet/v1/device\x00"), device...))
	copy(addr[8:], sum[:8])
	return netip.AddrFrom16(addr)
}

// solnetHost is a DNS-safe label from the device name (at most 45 chars) plus the hex address
// suffix, so two devices with the same name never share a host name.
func solnetHost(name string, suffix []byte) string {
	var label strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if label.Len() >= 45 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && label.Len() > 0 {
				label.WriteByte('-')
			}
			dash = false
			label.WriteByte(byte(r))
		} else {
			dash = true
		}
	}
	slug := label.String()
	if slug == "" {
		slug = "device"
	}
	return slug + "-" + hex.EncodeToString(suffix) + ".sol"
}

// solnetStatus lists the signed device list as directory entries (empty while off).
func (d *Daemon) solnetStatus() solnetStatus {
	d.trMu.Lock()
	enabled, proxyPort, system := d.cfg.Solnet, d.cfg.SolnetProxy, d.cfg.SolnetSystem
	d.trMu.Unlock()
	status := solnetStatus{UIPort: d.UIPort(), Exit: d.exitStatusNow(false), VPN: d.solnetVPNStatus(), Enabled: enabled, Routing: "off", ProxyPort: proxyPort, System: system, Services: []solnetService{},
		Devices: []solnetDevice{}}
	if !enabled {
		return status
	}
	bundle, err := d.Keyring.Bundle()
	if err != nil {
		return status
	}
	sn, snErr := d.solnetNow()
	switch {
	case sn != nil:
		status.Routing = "user"
		sn.mu.Lock()
		sys := sn.sys
		sn.mu.Unlock()
		if sn.stack.HostAttached() {
			status.Routing, status.Interface, status.Resolver = "system", sys.name, sys.resolver
			// Link settings are transient. A resolver restart can discard
			// them while the TUN and our last setup result survive.
			if sys.name == "sol0" {
				status.DNSAction = splitAction()
				if sys.native {
					status.DNSAction = "networkmanager"
				}
			}
		} else if system {
			status.SystemError = sys.err
			if !sys.native && (sys.permission || sys.name == "sol0") {
				status.Authorization = routingBroker()
			}
			if sys.native {
				status.SystemError = "NetworkManager private routing stopped. Check the active uplink and .sol DNS, then switch System routing off and on."
			} else if sys.name != "" { // it was up and the OS took it away
				status.SystemError = "the system interface went away (another VPN, or the permission was withdrawn)"
			}
		}
		status.DNS = solnetDNS(sn.prefix).String()
		status.Proxy, status.ProxyError = sn.proxyState()
		if svcs := sn.services(); svcs != nil {
			status.Services = svcs
		}
	case snErr != "":
		status.Routing, status.Detail = "error", snErr
	}
	prefix := solnetPrefix(bundle.Person.Person)
	status.Prefix = netip.PrefixFrom(netip.AddrFrom16(prefix), 48).String()
	local := d.Keyring.DevicePublic()
	for _, member := range bundle.Devices.Devices {
		ref := member.Ref()
		addr := solnetAddr(prefix, ref)
		suffix := addr.As16()
		row := solnetDevice{ID: identity.ID(ref), Name: member.Name, Host: solnetHost(member.Name, suffix[8:]),
			Address: addr.String(), This: ref.Equal(local)}
		if sn != nil {
			if alias := shortHost(row.Host); alias != "" {
				if a, ok := sn.lookup(alias); ok && a == addr {
					row.Alias = alias
				}
			}
		}
		row.Online = row.This
		if row.This {
			status.Address = row.Address
			row.Reachable = sn != nil
		} else if sn != nil {
			row.Reachable = sn.stack.Reachable(row.ID)
		}
		if s, ok := d.Sessions.Session(ref); ok {
			row.Online = true
			path := s.Path()
			row.Path = path.Transport
			if row.Path == "" {
				row.Path = path.Via
			}
		}
		status.Devices = append(status.Devices, row)
	}
	return status
}

// setSolnet turns this device's Solnet on or off (on/nil: unchanged) and sets the SOCKS5 proxy
// port (nil: unchanged, 0: off), persisted in config.json.
func (d *Daemon) setSolnet(on *bool, proxy *int, system *bool, dry bool) (any, error) {
	if on == nil && proxy == nil && system == nil {
		return nil, sol.Errorf("bad_request", "give state (on|off), proxy (a port, 0 for off), system (on|off), or any of them")
	}
	if on != nil && !*on && d.vpnExitWanted() {
		return nil, sol.Errorf("bad_request", "Turn off Internet via Anchor before disabling Solnet.")
	}
	if on != nil && *on && len(d.Keyring.Person()) == 0 {
		return nil, sol.Errorf("bad_request", "join a Sol identity before enabling Solnet")
	}
	if proxy != nil && (*proxy < 0 || *proxy > 65535) {
		return nil, sol.Errorf("bad_request", "proxy must be a port (1-65535), or 0 for off")
	}
	if proxy != nil && *proxy != 0 && d.apiPort(*proxy) {
		return nil, sol.Errorf("bad_request", "that port is Sol's own")
	}
	if dry {
		out := map[string]any{"dry_run": true}
		if on != nil {
			out["enabled"] = *on
		}
		if proxy != nil {
			out["proxy_port"] = *proxy
		}
		if system != nil {
			out["system"] = *system
		}
		return out, nil
	}
	d.trMu.Lock()
	cfg := d.cfg
	if on != nil {
		cfg.Solnet = *on
	}
	if proxy != nil {
		cfg.SolnetProxy = *proxy
	}
	if system != nil {
		cfg.SolnetSystem = *system
	}
	changed := cfg.Solnet != d.cfg.Solnet || cfg.SolnetProxy != d.cfg.SolnetProxy || cfg.SolnetSystem != d.cfg.SolnetSystem
	if changed {
		if err := writeConfig(d.dir, cfg); err != nil {
			d.trMu.Unlock()
			return nil, err
		}
		d.cfg.Solnet, d.cfg.SolnetProxy, d.cfg.SolnetSystem = cfg.Solnet, cfg.SolnetProxy, cfg.SolnetSystem
	}
	d.trMu.Unlock()
	if changed || system != nil && *system {
		d.solnetApply()
	}
	status := d.solnetStatus()
	if changed {
		d.emitStatus()
	}
	return status, nil
}

// resolveSolnet finds a listed device by host name (case and a trailing dot ignored),
// address or device ID.
func (d *Daemon) resolveSolnet(target string) (solnetDevice, error) {
	status := d.solnetStatus()
	if !status.Enabled {
		return solnetDevice{}, sol.Errorf("unavailable", "Solnet is off on this device")
	}
	name := strings.TrimSuffix(strings.ToLower(target), ".")
	addr, _ := netip.ParseAddr(strings.Trim(target, "[]"))
	for _, row := range status.Devices {
		if row.ID == target || row.Host == name || row.Alias != "" && row.Alias == name || addr.IsValid() && row.Address == addr.String() {
			return row, nil
		}
	}
	return solnetDevice{}, sol.Errorf("not_found", "device is not in the personal Solnet directory")
}

// --- routing (user mode) ---

// solnetNet is the running user-mode network of this device.
type solnetNet struct {
	d      *Daemon
	stack  *solnet.Stack
	web    *privateWeb
	person identity.Ref // what it was built for: a rotated person or device rebuilds it
	device identity.Ref
	prefix [16]byte
	addr   netip.Addr
	routes atomic.Pointer[map[netip.Addr]string] // listed devices but this one: address -> device ID

	mu        sync.Mutex
	lns       map[int]net.Listener          // port -> listener on my address (kept once opened)
	open      map[int]bool                  // ports that are services now (forwarded)
	fwd       map[int]map[net.Conn]struct{} // service port -> forwarded connections
	svcs      []solnetService               // the services the listeners are for
	proxy     net.Listener                  // the SOCKS5 proxy (nil: off or failed)
	proxyPort int                           // the port it was asked for
	proxyErr  string                        // why it is not listening
	sys       sysState                      // system mode (solnet_sys.go)
	closed    bool

	names    atomic.Pointer[map[string]netip.Addr] // .sol name -> address, every listed device
	upstream upstreamList                          // the OS's resolvers for other names (Android)
	wg       sync.WaitGroup
}

// solnetNow returns the running network (nil when off) and why starting it failed.
func (d *Daemon) solnetNow() (*solnetNet, string) {
	d.snMu.Lock()
	defer d.snMu.Unlock()
	return d.sn, d.snErr
}

// kickSolnet asks watchSolnet to re-apply Solnet (my identity changed). It never blocks.
func (d *Daemon) kickSolnet() {
	if d.snKick == nil {
		return
	}
	select {
	case d.snKick <- struct{}{}:
	default:
	}
}

// watchSolnet re-applies Solnet whenever kicked, until the daemon stops.
func (d *Daemon) watchSolnet() {
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			select {
			case <-d.ctx.Done():
				return
			case <-d.snKick:
				d.solnetApply()
				d.emitStatus()
			}
		}
	}()
}

// solnetApply brings the running network in line with the config, my signed device list and
// my services: it starts or stops the stack, cuts devices no longer listed, and opens or
// closes the service listeners and the proxy.
func (d *Daemon) solnetApply() {
	defer d.solnetVPNSync()
	d.snMu.Lock()
	defer d.snMu.Unlock()
	d.trMu.Lock()
	on, proxyPort, system := d.cfg.Solnet, d.cfg.SolnetProxy, d.cfg.SolnetSystem
	d.trMu.Unlock()
	person, local := d.Keyring.Person(), d.Keyring.DevicePublic()
	bundle, berr := d.Keyring.Bundle()
	want := on && person != nil && berr == nil && d.ctx.Err() == nil
	if sn := d.sn; sn != nil && (!want || !sn.person.Equal(person) || !sn.device.Equal(local)) {
		sn.close()
		d.sn = nil
	}
	if !want {
		d.snErr = ""
		return
	}
	if d.sn == nil {
		sn := &solnetNet{d: d, person: person, device: local, prefix: solnetPrefix(person),
			lns: map[int]net.Listener{}, open: map[int]bool{}, fwd: map[int]map[net.Conn]struct{}{}}
		sn.addr = solnetAddr(sn.prefix, local)
		sn.reroute(bundle)
		sn.web = sn.newPrivateWeb()
		cfg := solnet.Config{Addr: sn.addr, Prefix: netip.PrefixFrom(netip.AddrFrom16(sn.prefix), 48),
			Route: sn.route, Open: d.solnetOpen, OnChange: d.emitStatus, Log: d.log,
			DNS: solnetDNS(sn.prefix), Lookup: sn.lookup, Upstream: sn.forwardDNS}
		if sn.web != nil {
			cfg.Home = sn.web.serve
			if sn.web.cert != nil {
				cfg.HomeTLS = sn.web.serveTLS
			}
		} else {
			cfg.Home = func(l net.Listener) {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					_ = c.SetDeadline(time.Now().Add(5 * time.Second))
					serveSolnetHome(c, d.UIURL())
					c.Close()
				}
			}
		}
		st, err := solnet.New(cfg)
		if err != nil {
			d.snErr = "the network stack did not start: " + err.Error()
			d.log.Warn("solnet: stack did not start", "err", err)
			return
		}
		sn.stack, d.sn, d.snErr = st, sn, ""
		d.log.Info("solnet: up (user mode)", "address", sn.addr)
		for _, s := range d.Sessions.Sessions() { // open my streams to the siblings online now
			if p := s.Peer(); p.Relation == session.Self {
				st.Connect(identity.ID(p.Device))
			}
		}
	} else {
		d.sn.reroute(bundle)
	}
	d.sn.syncPorts(d.ports.Services())
	d.sn.syncProxy(proxyPort)
	d.sn.syncSystem(system || d.vpnExitWanted())
}

// closeSolnet stops Solnet for good (daemon shutdown).
func (d *Daemon) closeSolnet() {
	d.snMu.Lock()
	defer d.snMu.Unlock()
	if d.sn != nil {
		d.sn.close()
		d.sn = nil
	}
}

// reroute installs the routes for the listed devices and cuts every device no longer listed.
func (sn *solnetNet) reroute(b identity.Bundle) {
	routes := map[netip.Addr]string{}
	ids := map[string]bool{}
	names := map[string]netip.Addr{}
	for _, m := range b.Devices.Devices {
		ref := m.Ref()
		a := solnetAddr(sn.prefix, ref)
		suffix := a.As16()
		names[solnetHost(m.Name, suffix[8:])] = a
		if ref.Equal(sn.device) {
			continue
		}
		id := identity.ID(ref)
		routes[solnetAddr(sn.prefix, ref)] = id
		ids[id] = true
	}
	bindAliases(sn.d.dir, names)
	sn.routes.Store(&routes)
	sn.names.Store(&names)
	if sn.stack != nil {
		sn.stack.Prune(func(p string) bool { return ids[p] }, func(a netip.Addr) bool { _, ok := routes[a]; return ok || a == sn.addr })
	}
}

// route is solnet.Config.Route: the listed device at dst.
func (sn *solnetNet) route(dst netip.Addr) (string, bool) {
	id, ok := (*sn.routes.Load())[dst]
	return id, ok
}

// addrOf returns a listed device's address.
func (sn *solnetNet) addrOf(id string) (netip.Addr, bool) {
	for a, v := range *sn.routes.Load() {
		if v == id {
			return a, true
		}
	}
	return netip.Addr{}, false
}

// close stops the proxy, the service listeners and the stack, which ends every stream and
// connection.
func (sn *solnetNet) close() {
	sn.mu.Lock()
	sys := sn.sys
	sn.mu.Unlock()
	if sys.name != "" {
		sn.d.solnetRouter().Down(sys.name)
	}
	sn.mu.Lock()
	sn.closed = true
	sn.d.proxyPort.Store(0)
	if sn.proxy != nil {
		sn.proxy.Close()
		sn.proxy = nil
	}
	for port, ln := range sn.lns {
		ln.Close()
		for c := range sn.fwd[port] {
			c.Close()
		}
	}
	sn.lns, sn.open, sn.fwd = map[int]net.Listener{}, map[int]bool{}, map[int]map[net.Conn]struct{}{}
	sn.mu.Unlock()
	sn.stack.Close()
	sn.wg.Wait()
}

func (sn *solnetNet) services() []solnetService {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	return slices.Clone(sn.svcs)
}

func (sn *solnetNet) proxyState() (string, string) {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	if sn.proxy != nil {
		return sn.proxy.Addr().String(), ""
	}
	return "", sn.proxyErr
}

// solnetOpen is solnet.Config.Open: a packet stream to one of my listed devices, over the
// current session with it (dialed if there is none). The stream closes when that session is
// retired, so the stack reopens it on the session that replaced it.
func (d *Daemon) solnetOpen(ctx context.Context, peer string) (net.Conn, error) {
	ref, err := identity.ParseID(peer)
	if err != nil {
		return nil, err
	}
	person := d.Keyring.Person()
	ss, err := d.Sessions.Connect(ctx, person, ref)
	if err != nil {
		return nil, err
	}
	if cur, ok := d.Sessions.Session(ref); ok {
		ss = cur
	}
	if p := ss.Peer(); p.Relation != session.Self || !bytes.Equal(p.Person, person) {
		return nil, errors.New("solnet: not one of my devices")
	}
	c, err := openUpgrade(ctx, ss, SolnetPath)
	var se *sol.Error
	if errors.As(err, &se) && se.Code != "unavailable" {
		// It answered (403, 404 from an older Sol) or closed the stream unanswered.
		return nil, fmt.Errorf("%w: %v", solnet.ErrRefused, err)
	}
	if err != nil {
		return nil, err
	}
	rc := &retiringConn{Conn: c, done: make(chan struct{})}
	go func() {
		select {
		case <-ss.Retired():
			rc.Close()
		case <-rc.done:
		}
	}()
	return rc, nil
}

// retiringConn is a stream that its session's retirement closes.
type retiringConn struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

// Close closes the stream once.
func (c *retiringConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}

// peerSolnet serves GET /p/solnet: a device of mine opens its packet stream to me. Anything
// but a listed device of mine, with Solnet on here, is refused by closing the stream unanswered.
func (d *Daemon) peerSolnet(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	sn, _ := d.solnetNow()
	reason, id := "", ""
	var src netip.Addr
	switch {
	case !ok:
		reason = "not a session peer"
	case p.Relation != session.Self || !bytes.Equal(p.Person, d.Keyring.Person()):
		reason = "not one of my devices"
	case sn == nil:
		reason = "Solnet is off here"
	case !strings.EqualFold(r.Header.Get("Upgrade"), "sol-stream"):
		reason = "not an upgrade"
	default:
		id = identity.ID(p.Device)
		if src, ok = sn.addrOf(id); !ok {
			reason = "not on my device list"
		}
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	if reason != "" {
		peer := "?"
		if p.Device != nil {
			peer = identity.ID(p.Device)[:8]
		}
		d.log.Info("refused a Solnet stream", "peer", peer, "why", reason)
		conn.Close() // rule 7: no bytes to a refused stream
		return
	}
	var c net.Conn = conn
	if rw.Reader.Buffered() > 0 {
		c = &bufConn{Conn: conn, r: rw.Reader}
	}
	// The 101 is sent only once the stack holds the stream and has rechecked the device, so a
	// removal racing this request cuts it (solnet.Stack.Serve); a stream refused there is
	// closed without a byte.
	sn.stack.Serve(c, id, src, func() error {
		_, err := conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\n"))
		_ = conn.SetDeadline(time.Time{})
		return err
	})
}

// solnetSessionUp opens my packet stream to a sibling whose session just came up, so its
// reachability shows without waiting for traffic.
func (d *Daemon) solnetSessionUp(s *session.Session) {
	if p := s.Peer(); p.Relation == session.Self {
		if sn, _ := d.solnetNow(); sn != nil {
			sn.stack.Connect(identity.ID(p.Device))
		}
	}
}

// solnetServicesChanged follows a change of my services at once: a removed or moved port's
// Solnet connections are cut, as its tunnel streams are.
func (d *Daemon) solnetServicesChanged() {
	d.snMu.Lock()
	sn := d.sn
	d.snMu.Unlock()
	if sn != nil {
		sn.syncPorts(d.ports.Services())
	}
}

// syncPorts makes exactly the ports of my services (never Sol's own) reachable on my address
// and cuts the connections of ports that went away. A port's listener, once opened, stays for
// the stack's life and is only closed to new connections (sn.open): gVisor cannot bind the port
// again while the cut connections linger in TIME_WAIT, and wireguard-go's netstack offers no
// address reuse, so closing it would leave a re-added service unreachable for a minute. A port
// that was never a service has no listener and is refused with a reset.
func (sn *solnetNet) syncPorts(svcs []Service) {
	want := map[int]bool{}
	var list []solnetService
	for _, s := range svcs {
		if sn.d.ownPort(s.Port) {
			continue
		}
		want[s.Port] = true
		list = append(list, solnetService{Contacts: len(s.People) > 0, Name: s.Name, Port: s.Port, HTTP: s.HTTP})
	}
	sn.mu.Lock()
	defer sn.mu.Unlock()
	if sn.closed {
		return
	}
	sn.svcs = list
	for port := range sn.lns {
		if !want[port] && sn.open[port] {
			delete(sn.open, port)
			for c := range sn.fwd[port] {
				c.Close()
			}
			delete(sn.fwd, port)
		}
	}
	for port := range want {
		sn.open[port] = true
		if sn.lns[port] != nil {
			continue
		}
		ln, err := sn.stack.Listen(uint16(port))
		if err != nil {
			sn.d.log.Warn("solnet: cannot listen for a service", "port", port, "err", err)
			delete(sn.open, port)
			continue
		}
		sn.lns[port] = ln
		sn.wg.Add(1)
		go sn.serveService(port, ln)
	}
}

// serveService forwards each connection to port on my address to 127.0.0.1:port while the
// port is a service; otherwise the connection is closed at once.
func (sn *solnetNet) serveService(port int, ln net.Listener) {
	defer sn.wg.Done()
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		sn.wg.Add(1)
		go func() {
			defer sn.wg.Done()
			sn.forward(port, c)
		}()
	}
}

func (sn *solnetNet) forward(port int, c net.Conn) {
	defer c.Close()
	sn.mu.Lock()
	open := sn.open[port]
	sn.mu.Unlock()
	if !open || sn.d.ownPort(port) {
		return
	}
	var dl net.Dialer
	ctx, cancel := context.WithTimeout(sn.d.ctx, 10*time.Second)
	local, err := dl.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	cancel()
	if err != nil {
		return
	}
	defer local.Close()
	sn.mu.Lock()
	if !sn.open[port] { // the service went away meanwhile
		sn.mu.Unlock()
		return
	}
	if sn.fwd[port] == nil {
		sn.fwd[port] = map[net.Conn]struct{}{}
	}
	sn.fwd[port][c] = struct{}{}
	sn.mu.Unlock()
	halfSplice(c, local)
	sn.mu.Lock()
	delete(sn.fwd[port], c)
	sn.mu.Unlock()
}

// syncProxy runs the SOCKS5 proxy on 127.0.0.1:port (0: off).
func (sn *solnetNet) syncProxy(port int) {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	if sn.closed || port == sn.proxyPort && (sn.proxy != nil || port == 0) {
		return
	}
	if sn.proxy != nil {
		sn.proxy.Close()
		sn.proxy = nil
	}
	sn.proxyPort, sn.proxyErr = port, ""
	sn.d.proxyPort.Store(int64(port))
	if port == 0 {
		return
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		sn.proxyErr = "port " + strconv.Itoa(port) + " is not available"
		sn.d.log.Warn("solnet: proxy port unavailable", "port", port, "err", err)
		return
	}
	sn.proxy = ln
	sn.wg.Add(1)
	go sn.serveProxy(ln)
}

// solnetDial connects to host:port through Solnet: host is a listed device's .sol name or an
// address in my /48. Anything else is refused, so neither the proxy nor `sol nc` ever reaches
// the internet.
func (d *Daemon) solnetDial(ctx context.Context, host string, port int) (net.Conn, error) {
	sn, _ := d.solnetNow()
	if sn == nil {
		return nil, sol.Errorf("unavailable", "Solnet is off on this device")
	}
	if port < 1 || port > 65535 {
		return nil, sol.Errorf("bad_request", "port must be 1-65535")
	}
	addr, err := sn.resolve(host)
	if err != nil {
		return nil, err
	}
	c, err := sn.stack.Dial(ctx, netip.AddrPortFrom(addr, uint16(port)))
	var se *solnet.StreamError
	switch {
	case err == nil:
		return c, nil
	case errors.As(err, &se):
		return nil, sol.Errorf("unavailable", "that device is not reachable over Solnet (offline, or Solnet is off there)")
	case errors.Is(err, solnet.ErrNoRoute):
		return nil, sol.Errorf("not_found", "not a device on your Solnet")
	case strings.Contains(err.Error(), "refused"):
		return nil, sol.Errorf("unavailable", "connection refused: port "+strconv.Itoa(port)+" is not a shared service there (sol service add)")
	}
	return nil, sol.Errorf("unavailable", "could not connect over Solnet")
}

// resolve maps a host to a Solnet address: a .sol name of a listed device, or an address in my
// /48 that is a listed device (this one included).
func (sn *solnetNet) resolve(host string) (netip.Addr, error) {
	h := strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	prefix := netip.PrefixFrom(netip.AddrFrom16(sn.prefix), 48)
	if a, err := netip.ParseAddr(h); err == nil {
		a = a.Unmap()
		if !prefix.Contains(a) {
			return netip.Addr{}, sol.Errorf("bad_request", "only addresses on your Solnet ("+prefix.String()+") go through Solnet")
		}
		if _, ok := sn.route(a); ok || a == sn.addr {
			return a, nil
		}
		return netip.Addr{}, sol.Errorf("not_found", "no device of yours has that address")
	}
	if !strings.HasSuffix(h, ".sol") {
		return netip.Addr{}, sol.Errorf("bad_request", "only .sol names go through Solnet")
	}
	row, err := sn.d.resolveSolnet(h)
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.MustParseAddr(row.Address), nil
}

// solnetConnect serves POST /admin/v1/solnet/connect {host, port} with "Upgrade: sol-stream"
// (`sol nc`): the API connection becomes a TCP stream to host:port through Solnet. The admin
// token is the gate, as for every CLI call.
func (d *Daemon) solnetConnect(w http.ResponseWriter, r *http.Request) {
	if browserSession(r.Context()) != "" {
		sol.WriteError(w, sol.Errorf("forbidden", "only the CLI may do this"))
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "sol-stream") {
		sol.WriteError(w, sol.Errorf("bad_request", "connect needs Upgrade: sol-stream"))
		return
	}
	var in struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := decodeJSON(r.Body, &in); err != nil {
		sol.WriteError(w, sol.Errorf("bad_request", "bad JSON"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), solnetDialTimeout)
	c, err := d.solnetDial(ctx, in.Host, in.Port)
	cancel()
	if err != nil {
		sol.WriteError(w, err)
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		c.Close()
		return
	}
	if _, err := conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\n")); err != nil {
		conn.Close()
		c.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	var cc net.Conn = conn
	if rw.Reader.Buffered() > 0 {
		cc = &bufConn{Conn: conn, r: rw.Reader}
	}
	halfSplice(cc, c)
}

// halfSplice copies both ways and passes each side's end of input on as a half-close, so a
// client that finished sending still gets the whole answer; both close once both directions
// are done (or either fails).
func halfSplice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	pass := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		if err != nil || closeWrite(dst) != nil {
			a.Close()
			b.Close()
		}
		done <- struct{}{}
	}
	go pass(a, b)
	go pass(b, a)
	<-done
	<-done
	a.Close()
	b.Close()
}

// closeWrite half-closes c if it can (looking through a handshake buffer).
func closeWrite(c net.Conn) error {
	if bc, ok := c.(*bufConn); ok {
		c = bc.Conn
	}
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return errors.New("no half-close")
}

// decodeJSON decodes a small JSON body.
func decodeJSON(r io.Reader, v any) error {
	return json.NewDecoder(io.LimitReader(r, 64<<10)).Decode(v)
}

// Only registration metadata crosses the session. Neither contact ACLs nor
// target URLs belong on this wire. A nil list is never a successful lookup.
type serviceDirectory struct {
	Manage   bool            `json:"manage,omitempty"`
	State    string          `json:"state"`
	Services []solnetService `json:"services"`
}

func (d *Daemon) listedSibling(id string) bool {
	b, err := d.Keyring.Bundle()
	if err != nil || id == d.DeviceID() {
		return false
	}
	for _, v := range b.Devices.Devices {
		if identity.ID(v.Ref()) == id {
			return true
		}
	}
	return false
}

func (d *Daemon) peerDirectory(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.listedSibling(identity.ID(p.Device)) {
		panic(http.ErrAbortHandler) // no response bytes to rejected peers
	}
	sn, _ := d.solnetNow()
	if sn == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	list := []solnetService{}
	sn.mu.Lock()
	for _, s := range sn.svcs {
		if !sn.closed && sn.open[s.Port] && !d.ownPort(s.Port) {
			list = append(list, s)
		}
	}
	sn.mu.Unlock()
	sol.WriteJSON(w, http.StatusOK, serviceDirectory{State: "ready", Services: list, Manage: d.serviceAdmin(p.Device)})
}

func (d *Daemon) readDirectory(ctx context.Context, id string) serviceDirectory {
	failed := serviceDirectory{State: "unavailable"}
	sn, _ := d.solnetNow()
	ref, err := identity.ParseID(id)
	if err != nil || sn == nil || !d.listedSibling(id) {
		return failed
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok {
		return serviceDirectory{State: "offline"}
	}
	p := ss.Peer()
	if p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !p.Device.Equal(ref) {
		return failed
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://peer"+SolnetPath+"/services", nil)
	client := *ss.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return directoryRequestFailure(ctx)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return serviceDirectory{State: "unsupported"}
	case http.StatusNoContent:
		return serviceDirectory{State: "off"}
	case http.StatusOK:
	default:
		return failed
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil {
		return directoryRequestFailure(ctx)
	}
	if len(data) > 65536 || !d.listedSibling(id) {
		return failed
	}
	if cur, _ := d.solnetNow(); cur != sn {
		return failed
	}
	if cur, ok := d.Sessions.Session(ref); !ok || cur != ss {
		return failed
	}
	out := parseDirectory(data)
	for i, s := range out.Services {
		// Never accept the wire's suggestion of a local browser destination.
		out.Services[i].Site = ""
		out.Services[i].LocalSite = ""
		if s.HTTP && siblingBrowserEnabled() {
			out.Services[i].LocalSite = websiteLabel(id, s)
			out.Services[i].Site = sn.siteURL(siteOwner{Device: id, Name: s.Name, Port: s.Port})
		}
	}
	return out
}

// Report a timeout as such, without exposing transport errors or peer details.
func directoryRequestFailure(ctx context.Context) serviceDirectory {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return serviceDirectory{State: "timeout"}
	}
	return serviceDirectory{State: "unavailable"}
}

func parseDirectory(data []byte) serviceDirectory {
	var out serviceDirectory
	invalid := serviceDirectory{State: "unavailable"}
	if json.Unmarshal(data, &out) != nil || out.State != "ready" || out.Services == nil || len(out.Services) > 256 {
		return invalid
	}
	seen := map[string]bool{}
	for _, s := range out.Services {
		if !serviceNameRe.MatchString(s.Name) || s.Port < 1 || s.Port > 65535 || seen[s.Name] {
			return invalid
		}
		seen[s.Name] = true
	}
	return out
}

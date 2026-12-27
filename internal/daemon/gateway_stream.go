package daemon

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/internal/gateway"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

type edgeServer struct {
	*http.Server
	listener net.Listener
}

// One public socket may serve multiple SNI names. Both routing decisions use
// live grants. No default virtual host, forward proxy, or anonymous peer dial.
func (d *Daemon) listenEdge(addr string) error {
	g := &d.gateway
	if g.servers[addr] != nil {
		return nil
	}
	lookup := func(name string) (string, string, bool) {
		g.Lock()
		defer g.Unlock()
		e := g.routes[name]
		if e == nil || !e.grant.Enabled || e.grant.Role != "edge" || e.grant.Listen != addr {
			return "", "", false
		}
		cert, key := d.certFiles(name)
		return cert, key, true
	}
	srv, ln, err := gateway.ListenRoutes(addr, lookup, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.publicRequest(w, r, addr)
	}))
	if err != nil {
		return sol.Errorf("unavailable", "cannot listen here; check port, address and permissions")
	}
	edge := &edgeServer{srv, ln}
	g.servers[addr] = edge
	go func() {
		_ = srv.Serve(ln)
		g.Lock()
		defer g.Unlock()
		if g.servers[addr] == edge {
			delete(g.servers, addr)
			d.emit("gateway", nil)
		}
	}()
	return nil
}

// Called with the gateway lock held. Do not wait for TLS callbacks here.
func (d *Daemon) trimListeners() {
	g := &d.gateway
outer:
	for addr, srv := range g.servers {
		for _, e := range g.routes {
			if e.grant.Enabled && e.grant.Listen == addr && e.grant.Role == "edge" {
				continue outer
			}
		}
		delete(g.servers, addr)
		_ = srv.listener.Close()
		go srv.Close()
	}
}

// Reserve before opening a transport. Removing the grant cancels both
// in-progress setup and established streams, including a blocked response.
func (d *Daemon) reserve(ctx context.Context, domain string, allow func(gatewayGrant) bool) (GatewayRoute, context.Context, func(), bool) {
	g := &d.gateway
	g.Lock()
	defer g.Unlock()
	e := g.routes[domain]
	if e == nil || !e.grant.Enabled || len(e.streams) >= 48 || !allow(e.grant) || d.validateGrant(e.grant) != nil {
		return GatewayRoute{}, nil, nil, false
	}
	if e.grant.isRelay() {
		// Charge each new relay reservation independently on both devices.
		if time.Since(e.since) >= time.Minute {
			e.since = time.Now()
			e.attempts = 0
		}
		if e.attempts >= 120 {
			return GatewayRoute{}, nil, nil, false
		}
		e.attempts++
	}
	if e.streams == nil {
		e.streams = map[*gatewayOp]context.CancelFunc{}
	}
	op := new(gatewayOp)
	stream, cancel := context.WithTimeout(ctx, 15*time.Minute)
	e.streams[op] = cancel
	return e.grant.GatewayRoute, stream, func() { cancel(); g.Lock(); delete(e.streams, op); g.Unlock() }, true
}

func (d *Daemon) gatewayConn(ctx context.Context, r GatewayRoute, probe bool) (net.Conn, error) {
	ss := d.gatewaySession(r)
	if ss == nil {
		return nil, errors.New("offline")
	}
	path := gatewayPath + r.Domain + "/" + r.binding()
	if probe {
		path += "?probe=1"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return openUpgrade(ctx, ss, path)
}

func (d *Daemon) publicRequest(w http.ResponseWriter, req *http.Request, addr string) {
	if req.TLS == nil {
		http.Error(w, "HTTPS required", 400)
		return
	}
	route, ctx, done, ok := d.reserve(req.Context(), strings.ToLower(req.TLS.ServerName), func(v gatewayGrant) bool { return v.Role == "edge" && v.Listen == addr })
	if !ok {
		http.Error(w, "route unavailable", 503)
		return
	}
	defer done()
	if route.isRelay() {
		relay := gateway.Relay{Policy: route.policy(), AccessHash: route.AccessHash, Peer: func(setup context.Context) (net.Conn, error) { return d.gatewayConn(setup, route, false) }}
		relay.ServeHTTP(w, req.WithContext(ctx))
		return
	}
	// Dial exactly one upgraded stream. Disable connection reuse and redirects.
	// Do not use a regular network dialer even when the peer is unavailable.
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10, ResponseHeaderTimeout: 2 * time.Minute, DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
		return d.gatewayConn(ctx, route, false)
	}}
	proxy := &httputil.ReverseProxy{Transport: tr, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = "peer"
			p.Out.Host = p.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { http.Error(w, "origin unavailable", 502) }}
	route.policy().Wrap(proxy, true).ServeHTTP(w, req.WithContext(ctx))
}

func dialLocal(ctx context.Context, port int) error {
	dl := net.Dialer{Timeout: 4 * time.Second}
	c, err := dl.DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err == nil {
		c.Close()
	}
	return err
}
func (d *Daemon) checkGateway(ctx context.Context, s gatewayStatus) gatewayStatus {
	if s.State != "ready" {
		return s
	}
	var err error
	if s.Role == "origin" {
		err = dialLocal(ctx, s.Port)
		s.Detail = "Local service accepts connections; contact online"
	} else {
		var c net.Conn
		c, err = d.gatewayConn(ctx, s.GatewayRoute, true)
		if err == nil {
			c.Close()
		}
		s.Detail = "TLS configured; peer accepted the grant and reached its service"
	}
	s.State = "verified"
	if s.isRelay() {
		s.Detail += " (TCP only, relay handshake not tested)"
	}
	if err != nil {
		s.State = "unavailable"
		s.Detail = "Check that both ends are enabled, policies match and service is running"
	}
	return s
}

func (d *Daemon) peerGateway(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || p.Relation != session.Contact || !strings.EqualFold(r.Header.Get("Upgrade"), "sol-stream") || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		panic(http.ErrAbortHandler)
	}
	route, ctx, done, ok := d.reserve(d.ctx, r.PathValue("domain"), func(v gatewayGrant) bool {
		return v.Role == "origin" && v.Person == identity.ID(p.Person) && v.Device == identity.ID(p.Device) && v.binding() == r.PathValue("binding")
	})
	if !ok {
		panic(http.ErrAbortHandler)
	}
	defer done()
	probe := r.URL.RawQuery == "probe=1"
	if probe && dialLocal(ctx, route.Port) != nil {
		panic(http.ErrAbortHandler)
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\n"); err != nil || probe {
		return
	}
	// Never splice opaque bytes into the service, even for a compromised
	// gateway. Parse and reauthorize one bounded HTTP exchange at home.
	one := &gatewayListener{Conn: &bufConn{Conn: conn, r: rw.Reader}, done: make(chan struct{})}
	origin := gateway.Origin(route.Port)
	if route.isRelay() {
		origin = gateway.Relay{Policy: route.policy(), AccessHash: route.AccessHash, Port: route.Port}
	}
	checked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A slow header must not retain rights across a service or membership change.
		g := &d.gateway
		g.Lock()
		e := g.routes[route.Domain]
		allowed := e != nil && e.grant.GatewayRoute == route && d.validateGrant(e.grant) == nil
		g.Unlock()
		if !allowed || ctx.Err() != nil {
			panic(http.ErrAbortHandler)
		}
		origin.ServeHTTP(w, r)
	})
	var handler http.Handler = checked
	if !route.isRelay() {
		handler = route.policy().Wrap(checked, false)
	}
	srv := &http.Server{
		DisableGeneralOptionsHandler: true,
		BaseContext:                  func(net.Listener) context.Context { return ctx },
		Handler:                      handler,
		MaxHeaderBytes:               32 << 10, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Minute, WriteTimeout: 15 * time.Minute, ErrorLog: log.New(io.Discard, "", 0),
	}
	srv.SetKeepAlivesEnabled(false)
	_ = srv.Serve(one)
}

// gatewayListener keeps the session handler alive until net/http finishes
// the sole request. Close unblocks Accept without accepting a second request.
type gatewayListener struct {
	net.Conn
	used bool
	once sync.Once
	done chan struct{}
}

func (l *gatewayListener) Accept() (net.Conn, error) {
	if !l.used {
		l.used = true
		return l, nil
	}
	<-l.done
	return nil, net.ErrClosed
}
func (l *gatewayListener) Addr() net.Addr { return l.LocalAddr() }
func (l *gatewayListener) Close() error {
	l.once.Do(func() { close(l.done); l.Conn.Close() })
	return nil
}

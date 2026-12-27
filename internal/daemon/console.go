package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/gateway"
	"github.com/apv022/sol/internal/hosting"
	"github.com/apv022/sol/sdk/go/sol"
)

type consoleRoute struct {
	ID      string `json:"id"`
	Network string `json:"network"`
	Address string `json:"address"`
	Service string `json:"service"`
	Port    int    `json:"port"`
	Prefix  string `json:"prefix"`
	Mode    string `json:"mode"`
	Access  string `json:"access"`
	Limit   int    `json:"limit"`
	Rate    int    `json:"rate"`
	Enabled bool   `json:"enabled"`
}
type consoleGrant struct {
	consoleRoute
	Handle, Revision, Digest string
}
type consoleEvent struct {
	Time string `json:"time"`
	Code int    `json:"code"`
}
type consoleEntry struct {
	consoleGrant
	server             *http.Server
	cancel             context.CancelFunc
	started            time.Time
	requests, bytesOut int64
	active             atomic.Int64
	events             []consoleEvent
	since              time.Time
	count              int
}
type consoleState struct {
	sync.Mutex
	entries map[string]*consoleEntry
	issue   string
}

var routeID = regexp.MustCompile("^[a-z][a-z0-9-]{0,23}$")
var handleID = regexp.MustCompile("^h[a-f0-9]{18}$")

func (d *Daemon) consoleDir() string { abs, _ := filepath.Abs(d.dir); return abs }

func (d *Daemon) consoleFile() string { return filepath.Join(d.dir, "console.json") }
func (d *Daemon) tokenFile(g consoleGrant) string {
	return filepath.Join(d.consoleDir(), "console-"+g.Handle+".token")
}
func (d *Daemon) plan(g consoleGrant) (hosting.PlanInfo, error) {
	p := gateway.Policy{Prefix: g.Prefix, Mode: g.Mode}
	if g.Mode == "nostr" {
		p.Mode = "read"
	} // Reuse path grammar only. Relay enforces exact equality.
	if !routeID.MatchString(g.ID) || !handleID.MatchString(g.Handle) || !serviceNameRe.MatchString(g.Service) || g.Access != "private" && g.Access != "public" || g.Limit < 1 || g.Limit > 64 || g.Rate < 1 || g.Rate > 600 || p.ValidateRoute() != nil || g.Enabled && g.Address == "" {
		return hosting.PlanInfo{}, sol.Errorf("bad_request", "check route name, policy, limit (1–64) and rate (1–600)")
	}
	info, err := hosting.Plan(d.consoleDir(), g.Handle, g.Network, g.Address)
	if err != nil {
		return info, sol.Errorf("bad_request", err.Error())
	}
	return info, nil
}
func (d *Daemon) registerRoute(g *consoleGrant, bind bool) error {
	port, rev, err := d.localService(GatewayRoute{Service: g.Service}, bind)
	if err != nil {
		return err
	}
	if !d.serviceAdmin(d.Keyring.DevicePublic()) || d.sealedPort(port) || g.Port != 0 && (rev == "" || g.Revision != rev || port != g.Port) {
		return sol.Errorf("forbidden", "service private or changed, pause and review registration")
	}
	g.Port, g.Revision = port, rev
	return nil
}
func (d *Daemon) ingressDir() error {
	dir := filepath.Join(d.dir, "ingress")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return d.checkIngressDir()
}
func (d *Daemon) checkIngressDir() error {
	fi, err := os.Lstat(filepath.Join(d.dir, "ingress"))
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0700 {
		return sol.Errorf("unavailable", "ingress requires a private directory (0700)")
	}
	return nil
}
func tokenDigest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (d *Daemon) keyOK(g consoleGrant) bool {
	if g.Access == "public" {
		return true
	}
	path := d.tokenFile(g)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || fi.Size() != 64 {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && tokenDigest(b) == g.Digest
}
func (d *Daemon) validConsole(g consoleGrant) bool {
	return g.Port > 0 && d.registerRoute(&g, false) == nil && d.keyOK(g)
}
func (d *Daemon) startConsole() {
	c := &d.console
	c.Lock()
	defer c.Unlock()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		c.issue = "Use a Linux or macOS host for overlay routes."
		return
	}
	var grants []consoleGrant
	c.issue = "Invalid console.json. Restore a reviewed backup and restart."
	// Only accept the exact stored schema. Unknown, duplicate or case-folded
	// policy fields must never silently broaden a grant on restart.
	data, err := os.ReadFile(d.consoleFile())
	if !os.IsNotExist(err) {
		if err != nil || json.Unmarshal(data, &grants) != nil || grants == nil {
			return
		}
		canonical, _ := json.MarshalIndent(grants, "", "  ")
		if !bytes.Equal(data, canonical) {
			return
		}
	}
	if len(grants) > 64 {
		return
	}
	entries := map[string]*consoleEntry{}
	for _, g := range grants {
		if _, err := d.plan(g); err != nil || entries[g.ID] != nil || g.Port < 1 || g.Revision == "" || g.Access == "public" && g.Digest != "" || g.Access == "private" && len(g.Digest) != 64 || duplicateRoute(entries, g) {
			return
		}
		entries[g.ID] = &consoleEntry{consoleGrant: g}
	}
	c.entries = entries
	c.issue = ""
	for _, e := range entries {
		if e.Enabled && d.validConsole(e.consoleGrant) {
			_ = d.listenConsole(e)
		}
	}
}
func duplicateRoute(entries map[string]*consoleEntry, g consoleGrant) bool {
	for id, e := range entries {
		if id != g.ID && (e.Handle == g.Handle || g.Address != "" && e.Address == g.Address) {
			return true
		}
	}
	return false
}
func (d *Daemon) saveConsole() error {
	gs := []consoleGrant{}
	for _, e := range d.console.entries {
		gs = append(gs, e.consoleGrant)
	}
	slices.SortFunc(gs, func(a, b consoleGrant) int { return strings.Compare(a.ID, b.ID) })
	b, _ := json.MarshalIndent(gs, "", "  ")
	if fsutil.WriteFileAtomic(d.consoleFile(), b, 0600) != nil {
		return sol.Errorf("unavailable", "cannot save hosting routes")
	}
	return nil
}
func (e *consoleEntry) stop() {
	if e.server != nil {
		e.cancel()
		_ = e.server.Close()
		e.server = nil
	}
}
func (d *Daemon) closeConsole() {
	c := &d.console
	c.Lock()
	defer c.Unlock()
	for _, e := range c.entries {
		e.stop()
	}
	c.entries = nil
}
func (d *Daemon) invalidateConsole() {
	c := &d.console
	c.Lock()
	defer c.Unlock()
	changed := false
	for _, e := range c.entries {
		if e.Enabled && !d.validConsole(e.consoleGrant) {
			e.stop()
			e.Enabled = false
			changed = true
		}
	}
	if changed {
		if d.saveConsole() != nil {
			d.log.Error("cannot persist console revocation")
		}
		d.emit("console", nil)
	}
}

type routeResponse struct {
	http.ResponseWriter
	code    int
	written int64
}

func (w *routeResponse) WriteHeader(n int) {
	if w.code == 0 && n >= 200 {
		w.code = n
	}
	w.ResponseWriter.WriteHeader(n)
}
func (w *routeResponse) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = 200
	}
	n, err := w.ResponseWriter.Write(p)
	w.written += int64(n)
	return n, err
}
func (w *routeResponse) RecordUpgrade()              { w.code = 101 }
func (w *routeResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (d *Daemon) listenConsole(e *consoleEntry) error {
	if err := d.ingressDir(); err != nil {
		return err
	}
	info, err := d.plan(e.consoleGrant)
	if err != nil {
		return err
	}
	l, err := net.Listen("unix", info.Socket)
	if err != nil {
		return sol.Errorf("unavailable", "private socket unavailable, check the router instructions")
	}
	if os.Chmod(info.Socket, 0600) != nil {
		l.Close()
		return sol.Errorf("unavailable", "cannot secure socket")
	}
	g := e.consoleGrant
	forward := gateway.ConsoleHandler(gateway.Policy{Domain: g.Address, Prefix: g.Prefix, Mode: g.Mode}, g.Port)
	if g.Mode == "nostr" {
		forward = gateway.Relay{Policy: gateway.Policy{Domain: g.Address, Prefix: g.Prefix, Mode: g.Mode}, Overlay: true, Port: g.Port}
	}
	s := &http.Server{ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 16384, DisableGeneralOptionsHandler: true, ErrorLog: log.New(io.Discard, "", 0)}
	ctx, cancel := context.WithCancel(d.ctx)
	e.cancel = cancel
	e.started = time.Now()
	s.BaseContext = func(net.Listener) context.Context { return ctx }
	s.ConnState = func(conn net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			if e.active.Add(1) > int64(g.Limit) {
				conn.Close()
			}
		case http.StateClosed:
			e.active.Add(-1)
		}
	}
	s.Handler = http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		w := &routeResponse{ResponseWriter: out}
		c := &d.console
		defer func() {
			c.Lock()
			defer c.Unlock()
			if w.code == 0 {
				w.code = 502
			}
			// net/http never reports StateClosed after hijack.
			if w.code == 101 {
				e.active.Add(-1)
			}
			e.requests++
			e.bytesOut += w.written
			e.events = append([]consoleEvent{{time.Now().UTC().Format(time.RFC3339), w.code}}, e.events[:min(len(e.events), 19)]...)
		}()
		c.Lock()
		if time.Since(e.since) >= time.Minute {
			e.since = time.Now()
			e.count = 0
		}
		e.count++
		limited := e.count > g.Rate
		current := e.server == s && c.entries[g.ID] == e
		c.Unlock()
		if limited {
			http.Error(w, "rate limited", 429)
			return
		}
		if !current || d.checkIngressDir() != nil || !d.validConsole(g) {
			http.Error(w, "unavailable", 503)
			return
		}
		keys := r.Header.Values("X-Sol-Access")
		if g.Access == "private" && (len(keys) != 1 || subtle.ConstantTimeCompare([]byte(tokenDigest([]byte(keys[0]))), []byte(g.Digest)) != 1) {
			http.Error(w, "denied", 403)
			return
		}
		r.Header.Del("X-Sol-Access")
		forward.ServeHTTP(w, r)
	})
	e.server = s
	go func() {
		_ = s.Serve(l)
		cancel()
		d.console.Lock()
		defer d.console.Unlock()
		if e.server == s {
			e.server = nil
		}
	}()
	return nil
}

func (d *Daemon) routeView(e *consoleEntry) map[string]any {
	g := e.consoleGrant
	p, _ := d.plan(g)
	b, _ := json.Marshal(g.consoleRoute)
	v := map[string]any{}
	_ = json.Unmarshal(b, &v)
	if e.server != nil {
		v["since"], v["requests"], v["bytes_out"] = e.started.UTC().Format(time.RFC3339), e.requests, e.bytesOut
	}
	v["socket"], v["instructions"] = p.Socket, p.Instructions
	if g.Access == "private" {
		v["token_file"] = d.tokenFile(g)
	}
	v["events"], v["active"] = append([]consoleEvent{}, e.events...), e.active.Load()
	state, detail := "paused", "No listener"
	switch {
	case !d.validConsole(g) || e.server != nil && d.checkIngressDir() != nil:
		state, detail = "blocked", "Review the service registration or rotate the private credential while paused."
	case g.Address == "":
		state, detail = "setup", "Pin the router hostname before enabling."
	case e.server != nil:
		state, detail = "listening", "Local socket ready. External reachability unknown."
	case g.Enabled:
		state, detail = "blocked", "Socket unavailable. Check permissions and stale sockets before resuming."
	}
	v["state"], v["detail"] = state, detail
	return v
}

func (d *Daemon) consoleAction(op string, a map[string]string, dry bool) (any, error) {
	c := &d.console
	c.Lock()
	defer c.Unlock()
	if op == "status" {
		routes := []map[string]any{}
		for _, e := range c.entries {
			routes = append(routes, d.routeView(e))
		}
		slices.SortFunc(routes, func(x, y map[string]any) int { return strings.Compare(x["id"].(string), y["id"].(string)) })
		hints := []map[string]any{}
		if d.Host != nil {
			for _, app := range d.Host.List() {
				m := app.Manifest
				if op := m.Operator; op != nil {
					hints = append(hints, map[string]any{"version": m.Version, "node": op.Node, "app": m.ID, "service": op.Service, "description": op.Description})
				}
			}
		}
		return map[string]any{"hints": hints, "routes": routes, "services": d.ports.Services(), "supported": c.entries != nil, "issue": c.issue}, nil
	}
	if c.entries == nil {
		return nil, sol.Errorf("unavailable", "hosting unavailable, check status")
	}
	id := a["id"]
	if !routeID.MatchString(id) || op != "pause" && op != "check" && a["confirm"] != id {
		return nil, sol.Errorf("bad_request", "use a short lowercase route ID and confirm the same ID")
	}
	old := c.entries[id]
	if old == nil && op != "set" {
		return nil, sol.Errorf("not_found", "unknown route")
	}
	var g consoleGrant
	if old != nil {
		g = old.consoleGrant
	}
	replaceKey := false
	switch op {
	case "check":
		v := d.routeView(old)
		if !dry && v["state"] != "blocked" {
			conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(g.Port), time.Second)
			if err != nil {
				v["detail"] = "Local service unreachable."
			} else {
				conn.Close()
				v["detail"] = "Local TCP connected. External reachability unknown."
			}
		}
		return v, nil
	case "set":
		if old == nil {
			if len(c.entries) >= 64 {
				return nil, sol.Errorf("bad_request", "route limit reached")
			}
			g.Handle = "h" + randomHex(9)
		} else if g.Enabled || g.Network != a["network"] || g.Address != "" && g.Address != a["address"] {
			return nil, sol.Errorf("conflict", "pause to edit, use a new route for a new identity")
		}
		limit, rate := 8, 60
		if n, ok := a["limit"]; ok {
			limit, _ = strconv.Atoi(n)
		}
		if n, ok := a["rate"]; ok {
			rate, _ = strconv.Atoi(n)
		}
		g.consoleRoute = consoleRoute{ID: id, Network: a["network"], Address: a["address"], Service: a["service"], Prefix: a["prefix"], Mode: a["mode"], Access: a["access"], Limit: limit, Rate: rate}
		if _, err := d.plan(g); err != nil {
			return nil, err
		}
		if duplicateRoute(c.entries, g) {
			return nil, sol.Errorf("conflict", "router identity already assigned")
		}
		if err := d.registerRoute(&g, !dry); err != nil {
			return nil, err
		}
		if old != nil && old.Address != "" && (g.Service != old.Service || g.Port != old.Port || g.Revision != old.Revision) {
			return nil, sol.Errorf("conflict", "pinned hostnames cannot move to another service registration")
		}
		replaceKey = g.Access == "private" && (old == nil || old.Access != "private" || old.Revision != g.Revision || old.Service != g.Service || old.Mode != g.Mode || old.Prefix != g.Prefix)
		if g.Access == "public" {
			g.Digest = ""
		}
	case "rotate":
		if g.Enabled || g.Access != "private" {
			return nil, sol.Errorf("conflict", "pause a private route before rotating")
		}
		replaceKey = true
	case "resume":
		if g.Address == "" || !d.validConsole(g) {
			return nil, sol.Errorf("forbidden", "check hostname, service and private credential")
		}
		if old.server != nil {
			return d.routeView(old), nil
		}
		g.Enabled = true
	case "pause", "remove":
		g.Enabled = false
	default:
		return nil, sol.Errorf("bad_request", "unknown console action")
	}
	if dry {
		return g.consoleRoute, nil
	}
	if replaceKey {
		if err := d.ingressDir(); err != nil {
			return nil, err
		}
		key := []byte(randomHex(32))
		if fsutil.WriteFileAtomic(d.tokenFile(g), key, 0600) != nil {
			return nil, sol.Errorf("unavailable", "cannot store private route credential")
		}
		g.Digest = tokenDigest(key)
	}
	e := &consoleEntry{consoleGrant: g}
	if old != nil {
		e.events = old.events
	}
	if op == "resume" {
		if err := d.listenConsole(e); err != nil {
			return nil, err
		}
	}
	if op == "remove" {
		delete(c.entries, id)
	} else {
		c.entries[id] = e
	}
	if err := d.saveConsole(); err != nil {
		e.stop()
		if old != nil {
			c.entries[id] = old
		} else {
			delete(c.entries, id)
		}
		return nil, err
	}
	if old != nil {
		old.stop()
	}
	d.emit("console", map[string]string{"id": id})
	if old != nil && old.Access == "private" && (op == "remove" || g.Access == "public") {
		if err := os.Remove(d.tokenFile(g)); err != nil && !os.IsNotExist(err) {
			return nil, sol.Errorf("unavailable", "route updated, delete the retired token file manually")
		}
	}
	if op == "remove" {
		return map[string]string{"removed": id}, nil
	}
	return d.routeView(e), nil
}

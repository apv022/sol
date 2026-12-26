package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/apv022/sol/internal/appapi"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

const pairedAppsPath = "/p/channel-apps"
const pairedAppsChanged = pairedAppsPath + "/changed"
const pairedAppUIPath = "/p/paired-app-ui/"

type pairedHostHealth struct {
	Device   string `json:"device"`
	Version  string `json:"version"`
	Channels int    `json:"channels"`
}

func (d *Daemon) hostHealth() pairedHostHealth {
	return pairedHostHealth{Device: d.DeviceID(), Version: Version, Channels: len(d.chans.Channels())}
}

type pairedAppChoice struct {
	Digest  string `json:"digest,omitempty"`
	Target  string `json:"target,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Status  bool   `json:"status,omitempty"`
	App     string `json:"app"`
	Channel string `json:"channel"`
	Seq     uint64 `json:"seq"`
	Preview bool   `json:"preview,omitempty"`
	Update  bool   `json:"update,omitempty"`
}

func (d *Daemon) pairedOffers() []AvailableApp {
	rows := d.chans.Available()
	for i := range rows {
		app, ok := d.Host.Manifest(rows[i].ID)
		if ok && rows[i].Installed != "" {
			if b, found := d.chans.binding(rows[i].ID); found && b.Channel == rows[i].Channel && b.Version == app.Version {
				rows[i].Previous = b.PrevVersion
				if live, found := d.Host.App(rows[i].ID); found {
					rows[i].Process = "stopped"
					if live.Addr != "" {
						rows[i].Process = "running"
					}
				}
			}
		}
		rows[i].OwnerUI = ok && app.UI != "" && rows[i].Installed != ""
	}
	return rows
}

func (d *Daemon) applyPairedApp(ctx context.Context, c pairedAppChoice) (any, error) {
	if c.Status {
		return nil, sol.Errorf("bad_request", "use the host status endpoint")
	}
	if c.App == "" || c.Channel == "" || c.Seq == 0 {
		return nil, sol.Errorf("bad_request", "choose a specific app, publisher and release")
	}
	if c.Preview {
		cs := d.chans
		cs.fold()
		r, ok := cs.latest(c.Channel, c.App)
		if !ok || r.Seq != c.Seq {
			return nil, sol.Errorf("conflict", "release changed, refresh the app list")
		}
		art, ok := pickArtifact(r)
		if !ok {
			return nil, noBuild(r)
		}
		var prev *appBinding
		if c.Update {
			b, ok := cs.binding(c.App)
			if !ok || b.Channel != c.Channel || b.Seq >= c.Seq {
				return nil, sol.Errorf("conflict", "no matching upgrade on this host")
			}
			prev = &b
		}
		return cs.applyRelease(ctx, r, art, prev, "", true, PolicyOff)
	}
	var out any
	var err error
	if c.Update {
		out, err = d.chans.updateExpected(ctx, c.App, c.Channel, c.Seq, false, false)
	} else {
		out, err = d.chans.installExpected(ctx, c.App, c.Channel, c.Seq, false)
	}
	return out, err
}

// A grant is specific to this host, a paired device, and one operation on one
// verified release. It is consumed before installation, and never persists.
type pairedAppGrant struct {
	Choice  pairedAppChoice
	Expires time.Time
}

func (d *Daemon) setPairedAppGrant(device string, c *pairedAppChoice) error {
	if !d.serviceAdmin(d.Keyring.DevicePublic()) {
		return sol.Errorf("forbidden", "approve app management on this host's admin device")
	}
	ref, err := identity.ParseID(device)
	if err != nil || identity.ID(ref) != device || device == d.DeviceID() || !d.listedSibling(device) {
		return sol.Errorf("forbidden", "choose another of your paired devices")
	}
	if c == nil {
		d.pairedAppGrants.Delete(device)
		return nil
	}
	if c.Preview || c.Status {
		return sol.Errorf("bad_request", "only installs and updates need approval")
	}
	for _, row := range d.pairedOffers() {
		if row.ID == c.App && row.Channel == c.Channel && row.Seq == c.Seq && row.Installable &&
			(row.Installed != "") == c.Update && row.Installed != row.Version {
			d.pairedAppGrants.Store(device, pairedAppGrant{Choice: *c, Expires: time.Now().Add(5 * time.Minute)})
			return nil
		}
	}
	return sol.Errorf("conflict", "that signed release is no longer available on this host")
}

func (d *Daemon) usePairedAppGrant(device string, c pairedAppChoice, now time.Time) bool {
	v, ok := d.pairedAppGrants.Load(device)
	if !ok {
		return false
	}
	g := v.(pairedAppGrant)
	if !now.Before(g.Expires) {
		d.pairedAppGrants.CompareAndDelete(device, g)
		return false
	}
	return c == g.Choice && d.pairedAppGrants.CompareAndDelete(device, g)
}

func (d *Daemon) peerApps(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.listedSibling(identity.ID(p.Device)) {
		panic(http.ErrAbortHandler)
	}
	if r.Method == http.MethodGet && r.URL.Path == pairedAppsPath+"/status" {
		sol.WriteJSON(w, http.StatusOK, d.hostHealth())
		return
	}
	if r.Method == http.MethodGet {
		if r.URL.Path == hostedPath {
			sol.WriteJSON(w, http.StatusOK, d.hostedApps(p))
			return
		}
		rows := d.pairedOffers()
		for i, row := range rows {
			m, ok := d.Host.Manifest(row.ID)
			rows[i].OwnerUI = row.OwnerUI && ok && d.allowPairedUI(p, m)
			if rows[i].OwnerUI {
				rows[i].Landing = m.UI
			}
		}
		sol.WriteJSON(w, http.StatusOK, rows)
		return
	}
	var c pairedAppChoice
	body, err := io.ReadAll(io.LimitReader(r.Body, 2049))
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err != nil || len(body) > 2048 || dec.Decode(&c) != nil || dec.Decode(new(any)) != io.EOF {
		sol.WriteError(w, sol.Errorf("bad_request", "invalid app choice"))
		return
	}
	if c.App == "sol" {
		sol.WriteError(w, sol.Errorf("forbidden", "Sol updates are local only"))
		return
	}
	if c.Digest != "" || c.Target != "" || c.From != "" || c.To != "" {
		result, err := d.queueHostedUpdate(p, c)
		if err != nil {
			sol.WriteError(w, err)
			return
		}
		sol.WriteJSON(w, http.StatusOK, result)
		return
	}
	if m, ok := d.Host.Manifest(c.App); c.Update && !c.Preview && ok && declaresPairedUI(m) {
		sol.WriteError(w, sol.Errorf("forbidden", "use the verified hosted update in Apps"))
		return
	}
	if !c.Preview && !d.serviceAdmin(p.Device) && !d.usePairedAppGrant(identity.ID(p.Device), c, time.Now()) {
		sol.WriteError(w, sol.Errorf("forbidden", "this host has not approved this exact release for your device"))
		return
	}
	result, err := d.applyPairedApp(r.Context(), c)
	if err != nil {
		sol.WriteError(w, err)
		return
	}
	sol.WriteJSON(w, http.StatusOK, result)
}

func (d *Daemon) pairedApps(ctx context.Context, target string, c *pairedAppChoice) (any, error) {
	return d.queryPairedApps(ctx, target, c, false)
}

func (d *Daemon) queryPairedApps(ctx context.Context, target string, c *pairedAppChoice, hosted bool) (any, error) {
	if c != nil && c.Target != "" && (target == d.DeviceID() || c.Target != target) {
		return nil, sol.Errorf("bad_request", "wrong update target")
	}
	if hosted && target == d.DeviceID() {
		return nil, sol.Errorf("forbidden", "choose another paired device")
	}
	status := c != nil && *c == (pairedAppChoice{Status: true})
	if target == d.DeviceID() {
		if status {
			return d.hostHealth(), nil
		}
		if c == nil {
			return d.pairedOffers(), nil
		}
		return d.applyPairedApp(ctx, *c)
	}
	ref, err := identity.ParseID(target)
	if err != nil || !d.listedSibling(target) {
		return nil, sol.Errorf("forbidden", "choose one of your paired devices")
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok {
		return nil, sol.Errorf("unavailable", "host offline")
	}
	p := ss.Peer()
	if p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !p.Device.Equal(ref) {
		return nil, sol.Errorf("forbidden", "not your paired device")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	method := http.MethodGet
	var data []byte
	path := pairedAppsPath
	if hosted {
		path = hostedPath
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 8*time.Second)
		defer stop()
	} else if status {
		path += "/status"
	} else if c != nil {
		method = http.MethodPost
		data, _ = json.Marshal(c)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://peer"+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := *ss.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, sol.Errorf("unavailable", "could not confirm host response; check its apps before retrying")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && c == nil {
		return nil, sol.Errorf("not_found", "host does not support app management; update Sol on the host")
	}
	if resp.StatusCode != http.StatusOK {
		var failure struct {
			Error struct{ Code, Message string }
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&failure) == nil && failure.Error.Code != "" {
			return nil, sol.Errorf(failure.Error.Code, failure.Error.Message)
		}
		return nil, sol.Errorf("unavailable", "host refused app management")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || !json.Valid(raw) {
		return nil, sol.Errorf("unavailable", "invalid host response")
	}
	if hosted {
		if !d.listedSibling(target) {
			return nil, sol.Errorf("forbidden", "device no longer paired")
		}
		if current, ok := d.Sessions.Session(ref); !ok || current != ss {
			return nil, sol.Errorf("unavailable", "connection changed")
		}
		var rows []hostedApp
		if json.Unmarshal(raw, &rows) != nil || rows == nil {
			return nil, sol.Errorf("unavailable", "invalid app list")
		}
		seen := map[string]bool{}
		for i, a := range rows {
			if !appapi.SafeLanding(a.Landing) || !feeds.ValidApp(a.ID) || seen[a.ID] || a.Name == "" || len(a.Name) > 256 || len(a.Version) > 128 {
				return nil, sol.Errorf("unavailable", "invalid app")
			}
			if a.Offer != nil && (a.ID == "sol" || a.Offer.App != a.ID || !a.Offer.Update || a.Offer.Status || a.Offer.Preview || a.Offer.Seq == 0 || a.Offer.To == "" || a.Offer.Channel == "" || a.Offer.Target != target || a.Offer.From != a.Version || a.Offer.Seq > 1<<53-1) {
				return nil, sol.Errorf("unavailable", "invalid hosted update")
			}
			seen[a.ID] = true
			rows[i].URL = ""
			rows[i].Fallback = ""
			rows[i].Icon = remoteIconURL(target, a.ID, a.Version, a.Landing)
			if a.Running {
				rows[i].URL = strings.TrimSuffix(d.pairedURL(a.ID, target), "/") + a.Landing
				if sn, _ := d.solnetNow(); sn != nil {
					if origin := sn.siteURL(siteOwner{Device: target, Name: a.ID}); origin != "" {
						rows[i].Fallback = rows[i].URL
						rows[i].URL = origin + a.Landing
					}
				}
			}
		}
		return rows, nil
	}
	if status {
		var h pairedHostHealth
		if json.Unmarshal(raw, &h) != nil || h.Device != target || h.Channels < 0 || len(h.Version) > 128 || !d.listedSibling(target) {
			return nil, sol.Errorf("unavailable", "host identity or status changed")
		}
		if current, ok := d.Sessions.Session(ref); !ok || current != ss {
			return nil, sol.Errorf("unavailable", "host reconnected, refresh status")
		}
		return h, nil
	}
	if c != nil {
		return json.RawMessage(raw), nil
	}
	var rows []AvailableApp
	if json.Unmarshal(raw, &rows) != nil {
		return nil, sol.Errorf("unavailable", "invalid host app list")
	}
	for i := range rows {
		rows[i].URL = ""
		if rows[i].OwnerUI && feeds.ValidApp(rows[i].ID) {
			landing := rows[i].Landing
			if landing == "" {
				landing = "/"
			}
			if appapi.SafeLanding(landing) {
				rows[i].URL = strings.TrimSuffix(d.pairedURL(rows[i].ID, target), "/") + landing
			}
		}
	}
	return rows, nil
}

// pairedAppUI proxies exactly one listed sibling's app on its own browser origin.
func (d *Daemon) pairedAppUI(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.Host)
	app, label, ok := strings.Cut(strings.TrimSuffix(host, ".paired-app.localhost"), ".")
	if err != nil || !ok || !feeds.ValidApp(app) || len(label) != 16 || r.Method == http.MethodConnect || r.URL.IsAbs() {
		http.NotFound(w, r)
		return
	}
	for _, device := range d.Devices() {
		if device.This || websiteDevice(device.ID) != label || !d.listedSibling(device.ID) {
			continue
		}
		d.pairedUIFor(w, r, app, device.ID)
		return
	}
	http.NotFound(w, r)
}

// pairedUIFor uses the full signed device ID. The remote app host enforces
// the current manifest and paired UI permission on every proxied request.
func (d *Daemon) pairedUIFor(w http.ResponseWriter, r *http.Request, app, id string) {
	if !d.listedSibling(id) {
		http.Error(w, "App host offline or no longer paired", http.StatusServiceUnavailable)
		return
	}
	if d.Host.ServeShared(w, r) {
		return
	}
	if !appapi.SafeLanding(r.URL.Path) || r.Header.Get("Upgrade") != "" {
		http.NotFound(w, r)
		return
	}
	ref, err := identity.ParseID(id)
	if err != nil {
		http.Error(w, "App host offline or no longer paired", http.StatusServiceUnavailable)
		return
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok {
		http.Error(w, "App host offline or no longer paired", http.StatusServiceUnavailable)
		return
	}
	peer := ss.Peer()
	if peer.Relation != session.Self || !peer.Person.Equal(d.Keyring.Person()) || !peer.Device.Equal(ref) {
		http.Error(w, "App host offline or no longer paired", http.StatusServiceUnavailable)
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &url.URL{Scheme: "http", Host: "peer", Path: pairedAppUIPath + app + pr.In.URL.Path, RawQuery: pr.In.URL.RawQuery}
			pr.Out.Host = "peer"
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Proxy-Authorization")
		},
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); loc != "" && !appapi.PairedRedirect(r.URL, loc) {
				return sol.Errorf("forbidden", "unsafe app redirect")
			}
			resp.Header.Del("Refresh")
			resp.Header.Del("Set-Cookie")
			resp.Header.Del("Content-Security-Policy")
			return nil
		},
		Transport: ss.HTTPClient().Transport,
	}
	proxy.ServeHTTP(w, r)
}

func (d *Daemon) peerAppsChanged(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.listedSibling(identity.ID(p.Device)) {
		panic(http.ErrAbortHandler)
	}
	d.emit("paired-apps", map[string]string{"device": identity.ID(p.Device)})
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) notifyPairedApps() {
	for _, device := range d.Devices() {
		if device.This || !device.Online {
			continue
		}
		ref, err := identity.ParseID(device.ID)
		if err != nil {
			continue
		}
		ss, ok := d.Sessions.Session(ref)
		if !ok {
			continue
		}
		p := ss.Peer()
		if p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !p.Device.Equal(ref) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://peer"+pairedAppsChanged, nil)
		client := *ss.HTTPClient()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		cancel()
	}
}

func (d *Daemon) servePairedAppUI(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.listedSibling(identity.ID(p.Device)) {
		panic(http.ErrAbortHandler)
	}
	_, tail, found := strings.Cut(strings.TrimPrefix(r.URL.Path, pairedAppUIPath), "/")
	if !found || !appapi.SafeLanding("/"+tail) || r.Method == http.MethodConnect || r.Header.Get("Upgrade") != "" {
		http.NotFound(w, r)
		return
	}
	r.URL.Path = appapi.PeerUIPath + strings.TrimPrefix(r.URL.Path, pairedAppUIPath)
	r.URL.RawPath = ""
	d.API.PeerHandler().ServeHTTP(w, r)
}

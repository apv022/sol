package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/sol/internal/appapi"
	"github.com/apv022/sol/internal/apphost"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/nearby"
	"github.com/apv022/sol/internal/pairing"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// The admin API (design/ADMIN.md): /admin/v1/... served to the CLI over the API socket with
// admin.token, and to the Sol app in the browser at the UI root with a session cookie
// (browser.go). One handler serves both; every change is written to the activity log as
// sol.* and pushed on GET /admin/v1/events.

// Status is the reply of GET /admin/v1/status (sol status).
type Status struct {
	// Version is the running daemon's build (Version), so an upgrade that wasn't restarted shows.
	Version      string           `json:"version"`
	Me           StatusMe         `json:"me"`
	Endpoints    []EndpointInfo   `json:"endpoints"`
	Transports   []TransportState `json:"transports"`
	PeerSessions []SessionInfo    `json:"peer_sessions"`
	Solnet       solnetStatus     `json:"solnet"`
	Sessions     []BrowserSession `json:"sessions"`
	Storage      *Storage         `json:"storage,omitempty"`
	PID          int              `json:"pid"`
	API          string           `json:"api"`
	UI           string           `json:"ui"`
	Files        string           `json:"files"`
	// Upgrade is set when this data directory was upgraded to post-quantum keys (upgrade.go).
	Upgrade *UpgradeInfo `json:"upgrade,omitempty"`
}

// StatusMe is who this device is. Person.Name is the name shown for me (my profile's, else my
// certificate's); Profile has the rest of my profile (GET /admin/v1/me).
type StatusMe struct {
	Person  IDName `json:"person"`
	Device  IDName `json:"device"`
	Profile MeInfo `json:"profile"`
}

// IDName is an ID with its display name.
type IDName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// EndpointInfo is one published address; Kind is its transport.
type EndpointInfo struct {
	Addr string `json:"addr"`
	Kind string `json:"kind"`
}

// SessionInfo is one live session with a device (and, as an event, one that came up or ended).
type SessionInfo struct {
	ID       string    `json:"id"` // the peer device's ID
	Person   string    `json:"person"`
	Device   string    `json:"device"`
	Peer     string    `json:"peer"` // display name: the person's name, and the device's if known
	Relation string    `json:"relation"`
	Since    time.Time `json:"since,omitzero"`
	Up       *bool     `json:"up,omitempty"` // events only
	// Path says how the session was reached and why (the Sol app's Advanced view); Paths
	// lists the paths to that device that have had trouble (backoff or probation).
	Path  *session.PathInfo   `json:"path,omitempty"`
	Paths []session.PathState `json:"paths,omitempty"`
}

// Storage says what the Sol folder holds and how much room the device has. Used is the size
// of the synced folder (SolDrive), measured in the background and refreshed at most once a
// minute when status is asked (Measured is false until the first measurement finishes); Free
// is what the device has available to this user and Total the size of its disk.
type Storage struct {
	Used     uint64 `json:"used"`
	Free     uint64 `json:"free"`
	Total    uint64 `json:"total"`
	Measured bool   `json:"measured"`
}

// AppInfo is one row of GET /admin/v1/apps (sol apps).
type AppInfo struct {
	Android []string `json:"android,omitempty"` // Local Android UI capabilities.
	apphost.Status
	URL string `json:"url,omitempty"`
	// Icon is a kit glyph name, or the URL of the app's own icon (/app-icons/<id>?v=..., on the
	// UI root, which needs the session). A bundled app keeps its manifest's icon.
	Icon        string   `json:"icon,omitempty"`
	Description string   `json:"description,omitempty"`
	Scopes      []string `json:"scopes"`
	// Package is the Android package an external app is bound to (design/APPS_EVERYWHERE.md M5).
	Package string `json:"package,omitempty"`
	// Cert binds an Android icon and launch to the same signing identity as the grant.
	Cert string `json:"cert,omitempty"`
	// External is true for an app Sol does not run (it connected from outside, M5).
	External bool `json:"external,omitempty"`
	// Channel is the channel key an app installed from a channel is pinned to, Policy how its
	// updates are applied and Rollback the version sol.apps.rollback would put back
	// (design/CHANNELS.md).
	Channel  string `json:"channel,omitempty"`
	Policy   string `json:"policy,omitempty"`
	Rollback string `json:"rollback,omitempty"`
}

// Status describes this device.
func (d *Daemon) Status() Status {
	return d.status("")
}

func (d *Daemon) status(browser string) Status {
	st := Status{Version: Version, PID: os.Getpid(), API: d.apiURL, UI: d.UIURL(), Files: d.cfg.Files, Endpoints: []EndpointInfo{},
		Upgrade:    d.upgradeInfo(),
		Transports: d.Transports(), PeerSessions: []SessionInfo{}, Sessions: d.browser.list(browser), Solnet: d.solnetStatus()}
	st.Me.Person.ID, st.Me.Device.ID = d.me()
	st.Me.Profile = d.Me()
	if b, err := d.Keyring.Bundle(); err == nil {
		st.Me.Person.Name = st.Me.Profile.Name
		if dv, ok := b.Devices.Find(d.Keyring.DevicePublic()); ok {
			st.Me.Device.Name = dv.Name
		}
	}
	for _, e := range d.Keyring.Endpoints().Endpoints {
		st.Endpoints = append(st.Endpoints, EndpointInfo{Addr: e.Address, Kind: e.Transport})
	}
	for _, s := range d.Sessions.Sessions() {
		st.PeerSessions = append(st.PeerSessions, d.liveSessionInfo(s))
	}
	if d.cfg.Files != "" {
		if free, total, ok := diskSpace(d.cfg.Files); ok {
			used, measured := d.folder.get(d.cfg.Files, d.ctx, &d.wg)
			st.Storage = &Storage{Used: used, Free: free, Total: total, Measured: measured}
		}
	}
	return st
}

// liveSessionInfo describes a live session, with its path.
func (d *Daemon) liveSessionInfo(s *session.Session) SessionInfo {
	p := s.Peer()
	si := d.sessionInfo(p.Person, p.Device, string(p.Relation))
	path := s.Path()
	si.Path, si.Paths = &path, d.Sessions.Paths(p.Device)
	return si
}

// sessionInfo describes a session with a device.
func (d *Daemon) sessionInfo(person, device []byte, relation string) SessionInfo {
	si := SessionInfo{ID: identity.ID(device), Person: identity.ID(person), Device: identity.ID(device), Relation: relation}
	name, _ := d.Contacts.Name(person)
	var dl identity.DeviceList
	if relation == "self" {
		if b, err := d.Keyring.Bundle(); err == nil {
			name, dl = b.Person.Name, b.Devices
		}
	} else if _, l, ok := d.Cache.Latest(person); ok {
		dl = l
	}
	si.Peer = name
	if dv, ok := dl.Find(device); ok && dv.Name != "" {
		si.Peer = strings.TrimSpace(name + " · " + dv.Name)
	}
	d.mu.Lock()
	si.Since = d.since[si.Device]
	d.mu.Unlock()
	return si
}

// Apps lists the installed apps with their UI URLs.
func (d *Daemon) Apps() []AppInfo {
	out := []AppInfo{}
	for _, s := range d.Host.Status() {
		out = append(out, d.appInfo(s))
	}
	return out
}

func (d *Daemon) appInfo(s apphost.Status) AppInfo {
	a := AppInfo{Status: s, Scopes: []string{}}
	if s.UI {
		a.URL = apphost.AppURL(s.ID, d.UIPort())
	}
	if m, ok := d.Host.Manifest(s.ID); ok {
		if m.PairedUI && appapi.SafeLanding(m.UI) && a.URL != "" {
			a.URL = strings.TrimSuffix(a.URL, "/") + m.UI
		}
		a.Icon, a.Description = d.Host.OwnIconURL(appIconPath, s.ID), m.Description
		if _, installed := d.Host.Dir(s.ID); installed && s.UI && m.UI != "" && !slices.Contains(m.Scopes, "raypass-v1") {
			a.Android = m.Android
		}
		if m.Scopes != nil {
			a.Scopes = m.Scopes
		}
	}
	if b, ok := d.Host.External(s.ID); ok {
		a.External, a.Package, a.Cert = true, b.Package, b.Cert
		// An external app's manifest is its own claim: its icon may only name a kit glyph,
		// never a path or URL the home page would load. Its real icon is the one the Android
		// shell read from PackageManager, served from the UI root.
		if !glyphName.MatchString(a.Icon) {
			a.Icon = ""
		}
		if _, mod, ok := d.Host.ExternalIcon(s.ID); ok {
			a.Icon = externalIconURL(s.ID, mod)
		}
	}
	if d.chans != nil {
		d.chans.mu.Lock()
		if b := d.chans.apps[s.ID]; b != nil {
			a.Channel, a.Policy, a.Rollback = b.Channel, b.Policy, b.PrevVersion
		}
		d.chans.mu.Unlock()
	}
	return a
}

// appChanged reports an app change on the admin stream (apphost.Config.OnChange).
func (d *Daemon) appChanged(id string) {
	if d.Host == nil {
		return
	}
	defer d.menuChanged()
	// Only a change signal goes to the owner's connected devices. They
	// must rediscover what the host currently authorizes for them.
	if d.Sessions != nil && d.ctx.Err() == nil {
		go d.notifyPairedApps()
	}
	for _, s := range d.Host.Status() {
		if s.ID == id {
			d.emit(EvApp, d.appInfo(s))
			return
		}
	}
	d.emit(EvApp, removed("id", id))
}

// activity appends a sol.* row to the activity log. Direct admin calls have
// no action-input schema, so keep the outcome but no fingerprint or error details.
func (d *Daemon) activity(action string, _ any, err error) {
	result := "ok"
	if err != nil {
		result = "error: action failed"
	}
	me, dev := d.me()
	row := sol.ActivityEntry{Time: time.Now().UTC(), Person: me, Device: dev, App: "sol", Action: action,
		AuditVersion: sol.AuditVersion, Result: result}
	out, _ := json.Marshal(row)
	if me == "" {
		return // no person yet: no feed to write to
	}
	if _, err := d.Store.Append(feeds.InternalApp, appapi.ActivityFeed, out); err != nil {
		d.log.Warn("activity log", "err", err)
	}
}

// BackupState is the reply of GET /admin/v1/backup.
type BackupState struct {
	// Words are the 24 words while the paper backup is unconfirmed on this device.
	Words []string `json:"words"`
	// Confirmed is true on an admin device that holds no unconfirmed words.
	Confirmed bool `json:"confirmed"`
}

// adminHandler serves the admin API under /admin/v1/. Callers are authenticated before it
// (appapi for the token, browserAdmin for the cookie).
func (d *Daemon) adminHandler() http.Handler {
	mx := http.NewServeMux()
	// j registers a JSON endpoint; a non-empty action logs every call as sol.<action>.
	j := func(pattern, action string, f func(r *http.Request) (any, error)) {
		mx.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			out, err := f(r)
			if err != nil {
				var se *sol.Error
				if !errors.As(err, &se) {
					err = sol.Errorf("bad_request", err.Error())
				}
			}
			if action != "" {
				args := map[string]string{}
				for _, k := range []string{"id", "name"} {
					if v := r.PathValue(k); v != "" {
						args[k] = v
					}
				}
				d.activity("sol."+action, args, err)
			}
			if err != nil {
				sol.WriteError(w, err)
				return
			}
			if out == nil {
				out = struct{}{}
			}
			if reply, ok := out.(restartReply); ok {
				defer close(reply.done)
				// Flush a complete, length-delimited response. A chunked
				// response still needs a final chunk after the handler returns.
				data, err := json.Marshal(reply.row)
				if err != nil {
					sol.WriteError(w, err)
					return
				}
				data = append(data, '\n')
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				_, _ = w.Write(data)
				_ = http.NewResponseController(w).Flush()
				return
			}
			sol.WriteJSON(w, http.StatusOK, out)
		})
	}
	body := func(r *http.Request, v any) error {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v); err != nil && !errors.Is(err, io.EOF) {
			return sol.Errorf("bad_request", "bad JSON")
		}
		return nil
	}
	tokenOnly := func(r *http.Request) error {
		if browserSession(r.Context()) != "" {
			return sol.Errorf("forbidden", "only the CLI may do this")
		}
		return nil
	}

	// The browser can verify the route, never launch a privileged helper.
	j("POST /admin/v1/solnet/check-route", "solnet.check-route", func(r *http.Request) (any, error) {
		if !d.localRoutingRequest(r) {
			return nil, sol.Errorf("forbidden", "open System routing in the local Sol browser")
		}
		return d.checkPrivateRoute(r)
	})
	j("GET /admin/v1/status", "", func(r *http.Request) (any, error) { return d.status(browserSession(r.Context())), nil })

	// My profile (IDENTITY.md §Profile): name and picture, synced to my devices and contacts.
	j("GET /admin/v1/me", "", func(r *http.Request) (any, error) { return d.Me(), nil })
	j("PATCH /admin/v1/me", "profile.set", func(r *http.Request) (any, error) {
		var in struct {
			Name *string `json:"name"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		if in.Name == nil {
			return d.Me(), nil
		}
		return d.SetName(r.Context(), *in.Name)
	})
	j("PUT /admin/v1/me/avatar", "profile.avatar", func(r *http.Request) (any, error) {
		b, err := readAvatarBody(r)
		if err != nil {
			return nil, err
		}
		return d.SetAvatar(r.Context(), b)
	})
	j("DELETE /admin/v1/me/avatar", "profile.clear_avatar", func(r *http.Request) (any, error) { return d.ClearAvatar(r.Context()) })

	// Browser login.
	j("POST /admin/v1/login-code", "login-code", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		c := d.browser.code()
		return map[string]any{"code": c, "url": d.UIURL() + "login?code=" + c,
			"expires": time.Now().Add(LoginCodeTTL).UTC()}, nil
	})
	// "Remove Sol from this device": the person types their name to confirm. The daemon stops;
	// the process archives the identity and serves setup at the same address (setup.go).
	j("POST /admin/v1/reset", "reset", func(r *http.Request) (any, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		me := d.Me()
		name, typed := me.Name, strings.TrimSpace(in.Confirm)
		// The shown name (what the page asks for) or the certificate's.
		if typed == "" || !strings.EqualFold(typed, strings.TrimSpace(name)) && !strings.EqualFold(typed, strings.TrimSpace(me.CertName)) {
			return nil, sol.Errorf("bad_request", "type your name ("+name+") to confirm")
		}
		tok := d.requestReset()
		return map[string]string{"setup": "/?setup=" + tok}, nil
	})
	mx.HandleFunc("POST /admin/v1/logout", func(w http.ResponseWriter, r *http.Request) {
		id := browserSession(r.Context())
		if id == "" {
			sol.WriteError(w, sol.Errorf("bad_request", "not a browser session"))
			return
		}
		d.browser.revoke(id)
		d.activity("sol.logout", map[string]string{"session": id}, nil)
		setSessionCookie(w, r, "", -1)
		setSignedOutCookie(w, r, true) // or the same-user auto-login would sign this browser straight back in
		d.emitStatus()
		sol.WriteJSON(w, http.StatusOK, struct{}{})
	})
	j("GET /admin/v1/sessions", "", func(r *http.Request) (any, error) { return d.browser.list(browserSession(r.Context())), nil })
	j("DELETE /admin/v1/sessions/{id}", "sessions.revoke", func(r *http.Request) (any, error) {
		if !d.browser.revoke(r.PathValue("id")) {
			return nil, sol.Errorf("not_found", "no such session")
		}
		d.emitStatus()
		return nil, nil
	})

	history := func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		if r.ContentLength != 0 {
			return nil, sol.Errorf("bad_request", "history requests take no content")
		}
		return d.recoverHistory(r.Context(), r.PathValue("id"), r.PathValue("review"))
	}
	j("GET /admin/v1/history/{id}", "", history)
	j("POST /admin/v1/history/{id}/{review}", "history.recover", history)

	// People and devices.
	j("GET /admin/v1/people", "", func(r *http.Request) (any, error) { return d.People(), nil })
	j("PATCH /admin/v1/people/{id}", "people.update", func(r *http.Request) (any, error) {
		var b struct {
			Petname     *string `json:"petname"`
			Anonymous   *bool   `json:"anonymous"`
			ShowDevices *bool   `json:"show_devices"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if b.Petname == nil && b.Anonymous == nil && b.ShowDevices == nil {
			return nil, sol.Errorf("bad_request", "nothing to change (petname, anonymous, show_devices)")
		}
		if b.ShowDevices != nil {
			if _, err := d.SetShowDevices(r.PathValue("id"), *b.ShowDevices); err != nil {
				return nil, err
			}
		}
		if b.Anonymous != nil {
			if _, err := d.SetAnonymous(r.PathValue("id"), *b.Anonymous); err != nil {
				return nil, err
			}
		}
		if b.Petname != nil {
			return d.SetPetname(r.PathValue("id"), *b.Petname)
		}
		p, _ := d.person(r.PathValue("id"))
		return p, nil
	})
	j("DELETE /admin/v1/people/{id}", "people.unpair", func(r *http.Request) (any, error) {
		return nil, d.Unpair(r.Context(), r.PathValue("id"))
	})
	j("GET /admin/v1/devices", "", func(r *http.Request) (any, error) { return d.Devices(), nil })
	j("PATCH /admin/v1/devices/{id}", "devices.update", func(r *http.Request) (any, error) {
		var p DevicePatch
		if err := body(r, &p); err != nil {
			return nil, err
		}
		return d.UpdateDevice(r.Context(), r.PathValue("id"), p)
	})
	j("DELETE /admin/v1/devices/{id}", "devices.remove", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if n := d.Blobnet.KeptBy(id); n > 0 && r.URL.Query().Get("force") != "1" {
			return nil, sol.Errorf("conflict", keptThere(n))
		}
		return nil, d.RemoveDevice(id)
	})
	j("POST /admin/v1/invite", "invite", func(r *http.Request) (any, error) {
		var b struct {
			Join      bool `json:"join"`
			Anonymous bool `json:"anonymous"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		var l string
		var err error
		switch {
		case b.Anonymous && b.Join:
			return nil, sol.Errorf("bad_request", "a join link adds your own device; it can't be anonymous")
		case b.Anonymous:
			l, err = d.InviteAnonymous()
		default:
			l, err = d.Invite(b.Join)
		}
		return map[string]any{"link": l, "expires": time.Now().Add(pairing.TTL).UTC()}, err
	})
	j("POST /admin/v1/pair", "pair", func(r *http.Request) (any, error) {
		var b struct {
			Link string `json:"link"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		kind, person, err := d.Pair(ctx, b.Link)
		return map[string]string{"kind": kind, "person": person}, err
	})

	// Transports.
	j("GET /admin/v1/transports", "", func(r *http.Request) (any, error) { return d.Transports(), nil })
	j("POST /admin/v1/transports/{name}", "", func(r *http.Request) (any, error) {
		var b struct {
			Enabled *bool `json:"enabled"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if b.Enabled == nil {
			return nil, sol.Errorf("bad_request", `say {"enabled": true} or false`)
		}
		return d.SetTransport(r.PathValue("name"), *b.Enabled)
	})

	// Apps.
	j("GET /admin/v1/apps", "", func(r *http.Request) (any, error) { return d.Apps(), nil })
	j("POST /admin/v1/updates/bootstrap/{id}", "updates.bootstrap", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		var req Bootstrap
		if err := body(r, &req); err != nil {
			return nil, err
		}
		return d.chans.bootstrap(r.Context(), r.PathValue("id"), req)
	})
	j("POST /admin/v1/updates/adopt/{id}", "updates.adopt", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		var a Adoption
		if err := body(r, &a); err != nil {
			return nil, err
		}
		return d.chans.adopt(r.Context(), r.PathValue("id"), a)
	})
	j("POST /admin/v1/updates/source/{id}", "updates.source", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		var approval SourceApproval
		if err := body(r, &approval); err != nil {
			return nil, err
		}
		if err := d.chans.approveSource(r.PathValue("id"), approval); err != nil {
			return nil, err
		}
		return map[string]bool{"approved": !approval.Revoke}, nil
	})
	j("POST /admin/v1/updates/installed/{id}", "updates.installed", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		var req InstalledUpdateRequest
		if err := body(r, &req); err != nil {
			return nil, err
		}
		return d.updateInstalled(r.Context(), githubLatest{d.chans.client}, r.PathValue("id"), req)
	})
	j("POST /admin/v1/updates/check", "updates.check", func(r *http.Request) (any, error) {
		return d.checkLatest(r.Context(), githubLatest{d.chans.client}), nil
	})
	j("POST /admin/v1/updates/install", "updates.install", func(r *http.Request) (any, error) {
		var b struct{ ID, Offer string }
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.installLatest(r.Context(), githubLatest{d.chans.client}, b.ID, b.Offer)
	})
	j("POST /admin/v1/apps/install", "apps.install", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err // a directory on this computer: the CLI's job, not a web page's
		}
		var b struct {
			Dir string `json:"dir"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		d.chans.installMu.Lock()
		defer d.chans.installMu.Unlock()
		m, err := sol.LoadManifest(filepath.Join(b.Dir, "app.json"))
		if err != nil {
			return nil, err
		}
		if _, bound := d.chans.binding(m.ID); bound {
			return nil, sol.Errorf("conflict", "use the pinned channel to update this app or remove it before changing source")
		}
		return d.Host.Install(b.Dir)
	})
	j("POST /admin/v1/apps/external", "apps.external", func(r *http.Request) (any, error) {
		// The CLI on this device only: on Android the Sol shell calls it after the person
		// approved the connecting app (android/README.md "For Android developers"). A web page
		// must never mint app tokens. The answer holds the token: it is never logged.
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		var b struct {
			Manifest *sol.Manifest `json:"manifest"`
			Package  string        `json:"package"`
			Cert     string        `json:"cert"`
			// IconPNG is the app's launcher icon, a base64 PNG (encoding/json decodes it).
			IconPNG []byte `json:"icon_png"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.RegisterExternal(b.Manifest, b.Package, b.Cert, b.IconPNG)
	})
	j("POST /admin/v1/apps/{id}/remove", "apps.remove", func(r *http.Request) (any, error) {
		d.chans.installMu.Lock()
		defer d.chans.installMu.Unlock()
		id := r.PathValue("id")
		if err := d.clearPendingAPK(id); err != nil {
			return nil, err
		}
		if err := d.Host.Remove(id); err != nil {
			return nil, err
		}
		// An immediate reinstall must not inherit a former install's publisher.
		d.chans.binding(id)
		return nil, nil
	})
	j("POST /admin/v1/apps/{id}/restart", "apps.restart", func(r *http.Request) (any, error) {
		return nil, d.Host.Restart(r.PathValue("id"))
	})

	// Port sharing.
	j("GET /admin/v1/services", "", func(r *http.Request) (any, error) { return d.ports.Services(), nil })
	j("POST /admin/v1/services", "services.add", func(r *http.Request) (any, error) {
		var s Service
		if err := body(r, &s); err != nil {
			return nil, err
		}
		return d.ports.AddService(s)
	})
	j("PATCH /admin/v1/services/{name}", "services.update", func(r *http.Request) (any, error) {
		var p ServicePatch
		if err := body(r, &p); err != nil {
			return nil, err
		}
		return d.ports.UpdateService(r.PathValue("name"), p)
	})
	j("DELETE /admin/v1/services/{name}", "services.remove", func(r *http.Request) (any, error) {
		return nil, d.ports.RemoveService(r.PathValue("name"))
	})
	// Public onion services (onions.go): open to anyone with the address.
	j("GET /admin/v1/onions", "", func(r *http.Request) (any, error) { return d.onions.List(), nil })
	j("POST /admin/v1/onions", "onions.add", func(r *http.Request) (any, error) {
		var s PublicService
		if err := body(r, &s); err != nil {
			return nil, err
		}
		return d.onions.Add(s)
	})
	j("DELETE /admin/v1/onions/{name}", "onions.remove", func(r *http.Request) (any, error) {
		return nil, d.onions.Remove(r.PathValue("name"))
	})
	// App channels (channels.go, design/CHANNELS.md). Hosting: the CLI signs records where the
	// channel key lives and hands them, and the artifacts, to this node.
	j("GET /admin/v1/channels/hosted", "", func(r *http.Request) (any, error) { return d.chans.Hosted(), nil })
	j("POST /admin/v1/channels/blobs", "channels.blob", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		return d.chans.PutBlob(r)
	})
	j("POST /admin/v1/channels/hosted", "channels.publish", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		var b struct {
			Name   string `json:"name"`
			Record []byte `json:"record"` // the wire form; base64 in JSON
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.chans.Publish(b.Name, b.Record)
	})
	j("DELETE /admin/v1/channels/hosted/{name}", "channels.unhost", func(r *http.Request) (any, error) {
		return nil, d.chans.Unhost(r.PathValue("name"))
	})
	// Following and installing: the same code as the sol.apps.* actions.
	j("GET /admin/v1/channels", "", func(r *http.Request) (any, error) { return d.chans.Channels(), nil })
	j("POST /admin/v1/channels", "apps.follow", func(r *http.Request) (any, error) {
		var b struct {
			Link string `json:"link"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.chans.Follow(b.Link, false)
	})
	j("DELETE /admin/v1/channels/{id}", "apps.unfollow", func(r *http.Request) (any, error) {
		return d.chans.Unfollow(r.PathValue("id"), false)
	})
	j("POST /admin/v1/channels/records", "channels.import", func(r *http.Request) (any, error) {
		var b struct {
			Record []byte `json:"record"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		rec, err := d.chans.Offer(b.Record, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"app": rec.App, "version": rec.Version, "seq": rec.Seq, "channel": identity.ID(rec.Channel.Ref())}, nil
	})
	j("GET /admin/v1/devices/{device}/hosted-apps", "", func(r *http.Request) (any, error) {
		return d.queryPairedApps(r.Context(), r.PathValue("device"), nil, true)
	})
	j("GET /admin/v1/devices/{device}/channel-apps/status", "", func(r *http.Request) (any, error) {
		return d.pairedApps(r.Context(), r.PathValue("device"), &pairedAppChoice{Status: true})
	})
	j("GET /admin/v1/devices/{device}/channel-apps", "", func(r *http.Request) (any, error) {
		return d.pairedApps(r.Context(), r.PathValue("device"), nil)
	})
	j("POST /admin/v1/devices/{device}/channel-apps", "apps.install", func(r *http.Request) (any, error) {
		var choice pairedAppChoice
		if err := body(r, &choice); err != nil {
			return nil, err
		}
		return d.pairedApps(r.Context(), r.PathValue("device"), &choice)
	})
	j("POST /admin/v1/devices/{device}/channel-app-grant", "apps.install", func(r *http.Request) (any, error) {
		var choice pairedAppChoice
		if err := body(r, &choice); err != nil {
			return nil, err
		}
		return nil, d.setPairedAppGrant(r.PathValue("device"), &choice)
	})
	j("DELETE /admin/v1/devices/{device}/channel-app-grant", "apps.install", func(r *http.Request) (any, error) {
		return nil, d.setPairedAppGrant(r.PathValue("device"), nil)
	})
	j("GET /admin/v1/channels/apps", "", func(r *http.Request) (any, error) { return d.chans.Available(), nil })
	j("GET /admin/v1/channels/updates", "", func(r *http.Request) (any, error) { return d.chans.Updates(), nil })
	j("POST /admin/v1/channels/apps/{id}/install", "apps.install", func(r *http.Request) (any, error) {
		var b struct {
			Channel string `json:"channel"`
			Seq     uint64 `json:"seq"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if b.Seq != 0 && b.Channel == "" {
			return nil, sol.Errorf("bad_request", "Choose a publisher for the reviewed release")
		}
		return d.chans.installExpected(r.Context(), r.PathValue("id"), b.Channel, b.Seq, false)
	})
	j("POST /admin/v1/apps/{id}/update", "apps.update", func(r *http.Request) (any, error) {
		return d.chans.Update(r.Context(), r.PathValue("id"), false)
	})
	j("POST /admin/v1/apps/{id}/rollback", "apps.rollback", func(r *http.Request) (any, error) {
		return d.chans.Rollback(r.PathValue("id"), false)
	})
	j("POST /admin/v1/apps/{id}/policy", "apps.auto", func(r *http.Request) (any, error) {
		var b struct {
			Policy string `json:"policy"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.chans.SetPolicy(r.PathValue("id"), b.Policy, false)
	})
	mx.HandleFunc("POST "+SolnetConnectPath, d.solnetConnect) // sol nc: hijacks the connection
	j("GET /admin/v1/tunnels", "", func(r *http.Request) (any, error) { return d.ports.Tunnels(), nil })
	j("POST /admin/v1/tunnels", "tunnels.open", func(r *http.Request) (any, error) {
		var b struct {
			Person  string `json:"person"`
			Service string `json:"service"`
			Port    int    `json:"port"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		t, err := d.ports.OpenTunnel(d.resolvePerson(b.Person), b.Service, b.Port)
		if err == nil {
			d.emit(EvTunnel, t)
		}
		return t, err
	})
	j("DELETE /admin/v1/tunnels/{id}", "tunnels.close", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if err := d.ports.CloseTunnel(id); err != nil {
			return nil, err
		}
		d.emit(EvTunnel, removed("id", id))
		return nil, nil
	})

	// Inbox.
	j("GET /admin/v1/inbox/{id}/android", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		return d.androidNotice(r.PathValue("id"))
	})
	j("GET /admin/v1/inbox", "", func(r *http.Request) (any, error) { return d.API.InboxItems(), nil })
	answer := func(approve bool) func(r *http.Request) (any, error) {
		return func(r *http.Request) (any, error) {
			id := r.PathValue("id")
			if it, ok := d.API.InboxItem(id); ok && it.Answer != "" {
				return nil, sol.Errorf("conflict", "already "+it.Answer)
			}
			out, err := d.API.Answer(r.Context(), id, approve)
			// Once answered, the item records the outcome; the output (never stored, and left
			// out for output_secret actions) rides along for the person who approved.
			if it, ok := d.API.InboxItem(id); ok && it.Answer != "" {
				it.Result = out
				return it, nil
			}
			return nil, err
		}
	}
	j("POST /admin/v1/inbox/{id}/approve", "inbox.approve", answer(true))
	j("POST /admin/v1/inbox/{id}/deny", "inbox.deny", answer(false))
	j("POST /admin/v1/inbox/{id}/dismiss", "inbox.dismiss", func(r *http.Request) (any, error) {
		return nil, d.dismissInbox(r.PathValue("id"))
	})
	j("POST /admin/v1/inbox/clear", "inbox.clear", func(r *http.Request) (any, error) { return d.clearInbox() })

	// Actions (sol do).
	j("GET /admin/v1/actions", "", func(r *http.Request) (any, error) {
		return d.actionApps(r.URL.Query().Get("app"), nil), nil
	})
	mx.HandleFunc("POST /admin/v1/actions/call", func(w http.ResponseWriter, r *http.Request) {
		var c sol.ActionCall
		if err := body(r, &c); err != nil {
			sol.WriteError(w, err)
			return
		}
		if isGatewayAction(c.Action) && browserSession(r.Context()) != "" && !d.localRoutingRequest(r) {
			sol.WriteError(w, sol.Errorf("forbidden", "open Public Gateway in the local owner's Sol browser or use sol gateway on this device"))
			return
		}
		if c.Action == "sol.solnet.exit" && browserSession(r.Context()) != "" && !d.localRoutingRequest(r) {
			sol.WriteError(w, sol.Errorf("forbidden", "local exit consent required"))
			return
		}
		out, ok, err := d.callSol(r.Context(), c)
		if !ok {
			out, err = d.API.CallAs(r.Context(), "", c)
		}
		if err != nil {
			sol.WriteError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	})

	// Agents.
	j("GET /admin/v1/agents", "", func(r *http.Request) (any, error) { return d.AllAgents(), nil })
	j("POST /admin/v1/agents", "agents.issue", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err // the key file is written where the agent runs: the CLI's job
		}
		var b struct {
			Name   string   `json:"name"`
			Key    string   `json:"key"` // the agent's public key, base64
			Scopes []string `json:"scopes"`
			Days   int      `json:"days"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		pub, err := base64.StdEncoding.DecodeString(b.Key)
		if err != nil {
			return nil, sol.Errorf("bad_request", "bad agent key")
		}
		return d.IssueAgent(b.Name, identity.PublicKey(pub), b.Scopes, time.Duration(b.Days)*24*time.Hour)
	})
	j("POST /admin/v1/agents/{name}/renew", "agents.renew", func(r *http.Request) (any, error) {
		var b struct {
			Days int `json:"days"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.RenewAgent(r.PathValue("name"), time.Duration(b.Days)*24*time.Hour)
	})
	j("POST /admin/v1/agents/{name}/revoke", "agents.revoke", func(r *http.Request) (any, error) {
		id, err := d.RevokeAgent(r.PathValue("name"))
		return map[string]string{"id": id}, err
	})

	// A key made here, for the Sol app's "New agent key": the daemon makes the key pair (the
	// browser cannot write a key file where the agent runs), signs the certificate, keeps the key
	// file where `sol agent new` does (<dir>/agents/<name>.key, 0600) and returns the key file's
	// text once so it can be copied to the machine the agent runs on. Nothing here is logged.
	j("POST /admin/v1/agents/new", "agents.new", func(r *http.Request) (any, error) {
		var b struct {
			Name   string   `json:"name"`
			Scopes []string `json:"scopes"`
			Person string   `json:"person"`
			Days   int      `json:"days"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if !agentNameRe.MatchString(b.Name) {
			return nil, sol.Errorf("bad_request", "an agent name is lowercase letters, digits, . _ - (up to 64)")
		}
		scopes := slices.Clone(b.Scopes)
		if b.Person == "self" {
			b.Person, _ = d.me()
		}
		if b.Person != "" {
			scopes = append(scopes, "person:"+b.Person)
		}
		k, pub, err := NewAgentKey(b.Name)
		if err != nil {
			return nil, err
		}
		info, err := d.IssueAgent(b.Name, pub, scopes, time.Duration(b.Days)*24*time.Hour)
		if err != nil {
			return nil, err
		}
		k.Cert = info.Cert
		file := filepath.Join(d.dir, "agents", b.Name+".key")
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return nil, err
		}
		if err := k.Save(file); err != nil {
			return nil, err
		}
		keyText, _ := json.MarshalIndent(k, "", "  ")
		return map[string]any{"agent": info, "key_file": string(keyText), "path": file}, nil
	})

	// Wallpapers: the person's own images (wallpapers.go). The upload is the raw image with its
	// Content-Type; the Sol app shows one when the wallpaper setting is custom:<id>.
	j("GET /admin/v1/wallpapers", "", func(r *http.Request) (any, error) { return d.Wallpapers(), nil })
	j("POST /admin/v1/wallpapers", "wallpapers.add", func(r *http.Request) (any, error) {
		return d.AddWallpaper(r.Header.Get("Content-Type"), r.Body)
	})
	j("DELETE /admin/v1/wallpapers/{id}", "wallpapers.remove", func(r *http.Request) (any, error) {
		return nil, d.DeleteWallpaper(r.PathValue("id"))
	})

	// Appearance.
	j("GET /admin/v1/themes", "", func(r *http.Request) (any, error) { return d.Themes(), nil })
	j("GET /admin/v1/theme", "", func(r *http.Request) (any, error) {
		return map[string]any{"name": d.activeTheme(), "settings": d.themeSettings()}, nil
	})
	j("POST /admin/v1/theme", "theme.set", func(r *http.Request) (any, error) {
		var b struct {
			Name string `json:"name"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return nil, d.SetTheme(b.Name)
	})
	j("POST /admin/v1/theme/settings", "theme.settings", func(r *http.Request) (any, error) {
		var b map[string]string
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.UpdateThemeSettings(b)
	})

	// Desktop notifications of Inbox items (notify.go); per device, not synced.
	j("GET /admin/v1/notifications", "", func(r *http.Request) (any, error) { return d.Notifications(), nil })
	j("POST /admin/v1/notifications", "notifications.set", func(r *http.Request) (any, error) {
		var b struct {
			Desktop bool `json:"desktop"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.SetNotifications(b.Desktop)
	})

	// Backup.
	j("GET /admin/v1/backup", "", func(r *http.Request) (any, error) {
		w, ok := d.Keyring.PendingWords()
		if !ok {
			return BackupState{Words: []string{}, Confirmed: d.Keyring.IsAdmin()}, nil
		}
		return BackupState{Words: w}, nil
	})
	j("POST /admin/v1/backup/confirm", "backup.confirm", func(r *http.Request) (any, error) { return nil, d.ConfirmBackup() })

	j("POST /admin/v1/network-changed", "", func(r *http.Request) (any, error) {
		var b struct {
			Reason string `json:"reason"`
		}
		_ = body(r, &b)
		d.NetworkChanged(b.Reason)
		return nil, nil
	})
	// Nearby over Wi-Fi Direct: the Android shell's short commands (`sol nearby ...`,
	// design/PROTOCOL.md §Nearby "Wi-Fi Direct"). The group passphrase travels in bodies only.
	j("POST /admin/v1/nearby/wifi-direct/ad", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			Group *nearby.P2PGroup `json:"group"`
		}
		if err := body(r, &b); err != nil { // an empty body: no group
			return nil, err
		}
		return d.WifiDirectAdFor(b.Group)
	})
	j("POST /admin/v1/nearby/wifi-direct/match", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			State string          `json:"state"`
			Seen  []nearby.AdSeen `json:"seen"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.WifiDirectMatch(b.State, b.Seen)
	})
	j("POST /admin/v1/nearby/wifi-direct/report", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			State  string `json:"state"`
			Detail string `json:"detail"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if err := d.ReportWifiDirect(b.State, b.Detail); err != nil {
			return nil, err
		}
		return d.Nearby(), nil
	})
	// Nearby over Bluetooth LE: the Android shell's short commands (`sol nearby ble-...`,
	// design/PROTOCOL.md §Nearby "Bluetooth LE"). Link handles travel in replies only.
	j("POST /admin/v1/nearby/ble/ad", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			PSM int `json:"psm"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.BLEAdFor(b.PSM)
	})
	j("POST /admin/v1/nearby/ble/match", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			Seen []nearby.BLESeen `json:"seen"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		return d.BLEMatch(b.Seen)
	})
	j("POST /admin/v1/nearby/ble/report", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			State  string `json:"state"`
			Detail string `json:"detail"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if err := d.ReportBLE(b.State, b.Detail); err != nil {
			return nil, err
		}
		return d.Nearby(), nil
	})
	j("POST /admin/v1/nearby/interfaces", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil { // the Android shell's, never a page's
			return nil, err
		}
		var b struct {
			Addrs []netip.Addr `json:"addrs"`
		}
		if err := body(r, &b); err != nil {
			return nil, err
		}
		if err := d.SetNearbyInterfaces(b.Addrs); err != nil {
			return nil, err
		}
		return d.Nearby(), nil
	})
	// sol stop: answer first, then let the owner of the process (sol run) call Close.
	j("POST /admin/v1/shutdown", "", func(r *http.Request) (any, error) {
		if err := tokenOnly(r); err != nil {
			return nil, err
		}
		d.RequestShutdown()
		return nil, nil
	})
	mx.HandleFunc("GET /admin/v1/events", func(w http.ResponseWriter, r *http.Request) { d.events.serve(w, r) })
	mx.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		sol.WriteError(w, sol.Errorf("not_found", "no such endpoint"))
	})
	return mx
}

// resolvePerson accepts a person ID or a contact's petname.
func (d *Daemon) resolvePerson(s string) string {
	if _, err := identity.ParseID(s); err == nil {
		return s
	}
	for _, p := range d.People() {
		if p.Petname == strings.ToLower(s) {
			return p.ID
		}
	}
	return s
}

func itoa(n int) string { return strconv.Itoa(n) }

// Client is the CLI's connection to a running daemon: its admin API (Connect), or its agent
// API as one agent key (ConnectAgent).
type Client struct {
	base  string
	token string
	hc    *http.Client
	// network and addr are where the API listens, for upgraded streams (Stream).
	network, addr string

	agent     *AgentKey // set for an agent client
	agentPath string    // its key file, rewritten when the daemon renews the certificate
}

// Prefix is where this client's endpoints live: "/admin/v1" or "/agent/v1".
func (c *Client) Prefix() string {
	if c.agent != nil {
		return "/agent/v1"
	}
	return "/admin/v1"
}

// IsAgent reports whether the client calls as an agent key.
func (c *Client) IsAgent() bool { return c.agent != nil }

// ConnectAgent reaches the daemon running on dir as the agent whose key file is keyPath. It
// does not read the admin token. SOL_API, when set, overrides dir's api.url.
func ConnectAgent(dir, keyPath string) (*Client, error) {
	k, err := LoadAgentKey(keyPath)
	if err != nil {
		return nil, err
	}
	api := os.Getenv("SOL_API")
	if api == "" {
		u, err := os.ReadFile(filepath.Join(dir, "api.url"))
		if err != nil {
			return nil, ErrNotRunning
		}
		api = string(u)
	}
	c, err := dialAPI(strings.TrimSpace(api))
	if err != nil {
		return nil, err
	}
	c.agent, c.agentPath = &k, keyPath
	return c, nil
}

// ErrNotRunning means no daemon answers for the data directory.
var ErrNotRunning = errors.New("daemon: sol is not running here (start it with sol run)")

// Connect reaches the daemon running on dir, through api.url and admin.token.
func Connect(dir string) (*Client, error) {
	u, err := os.ReadFile(filepath.Join(dir, "api.url"))
	if err != nil {
		return nil, ErrNotRunning
	}
	tok, err := os.ReadFile(filepath.Join(dir, "admin.token"))
	if err != nil {
		return nil, ErrNotRunning
	}
	c, err := dialAPI(strings.TrimSpace(string(u)))
	if err != nil {
		return nil, err
	}
	c.token = strings.TrimSpace(string(tok))
	return c, nil
}

// ConnectLocal accepts only the local socket or loopback address written by startAPI.
func ConnectLocal(dir string) (*Client, error) {
	c, err := Connect(dir)
	if err != nil {
		return nil, err
	}
	if c.network != "unix" {
		addr, err := netip.ParseAddrPort(c.addr)
		if err != nil || !addr.Addr().IsLoopback() {
			return nil, errors.New("expected local daemon")
		}
	}
	c.hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

// dialAPI returns a client for an API address in SOL_API form.
func dialAPI(api string) (*Client, error) {
	c := &Client{}
	network, addr := "tcp", ""
	if p, ok := strings.CutPrefix(api, "unix://"); ok {
		network, addr, c.base = "unix", p, "http://sol"
	} else if h, ok := strings.CutPrefix(api, "http://"); ok {
		addr, c.base = h, api
	} else {
		return nil, fmt.Errorf("daemon: bad api.url %q", api)
	}
	c.network, c.addr = network, addr
	c.hc = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}}}
	return c, nil
}

// renewed stores a certificate the daemon renewed in the agent's key file.
func (c *Client) renewed(b64 string) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return
	}
	nc, err := identity.ParseAgentCert(raw)
	if err != nil || !bytes.Equal(nc.Agent, c.agent.private().PublicKey()) {
		return
	}
	c.agent.Cert = raw
	if c.agentPath != "" {
		_ = c.agent.Save(c.agentPath)
	}
}

// Do calls an admin endpoint with a JSON body (nil for GET) and decodes the reply into out.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	if c.agent != nil {
		c.agent.sign(r, body, time.Now())
	} else {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(r)
	if err != nil {
		return ErrNotRunning
	}
	defer resp.Body.Close()
	if n := resp.Header.Get("Sol-Agent-Renewed"); n != "" && c.agent != nil {
		c.renewed(n)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode/100 != 2 {
		var w struct {
			Error *sol.Error `json:"error"`
		}
		if json.Unmarshal(b, &w) == nil && w.Error != nil {
			return w.Error
		}
		return fmt.Errorf("daemon: %s", resp.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// Stream calls an admin endpoint that upgrades the connection ("Upgrade: sol-stream", e.g.
// SolnetConnectPath for `sol nc`) with a JSON body, and returns the raw stream. Admin token only.
func (c *Client) Stream(ctx context.Context, path string, in any) (net.Conn, error) {
	if c.agent != nil {
		return nil, errors.New("daemon: streams need the admin token")
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, c.network, c.addr)
	if err != nil {
		return nil, ErrNotRunning
	}
	body, _ := json.Marshal(in)
	r, err := http.NewRequest(http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		conn.Close()
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "sol-stream")
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := r.Write(conn); err != nil {
		conn.Close()
		return nil, ErrNotRunning
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, r)
	if err != nil {
		conn.Close()
		return nil, ErrNotRunning
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer conn.Close()
		defer resp.Body.Close()
		var w struct {
			Error *sol.Error `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&w) == nil && w.Error != nil {
			return nil, w.Error
		}
		return nil, fmt.Errorf("daemon: %s", resp.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	return &bufConn{Conn: conn, r: br}, nil
}

// CloseWrite half-closes a stream from Stream (end of input), when the connection can.
func CloseWrite(c net.Conn) error { return closeWrite(c) }

// Upload sends body as the raw request body of an admin endpoint (an artifact for
// POST /admin/v1/channels/blobs) and decodes the JSON reply into out. Admin token only.
func (c *Client) Upload(ctx context.Context, path string, body io.Reader, out any) error {
	if c.agent != nil {
		return errors.New("daemon: uploads need the admin token")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.hc.Do(r)
	if err != nil {
		return ErrNotRunning
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var w struct {
			Error *sol.Error `json:"error"`
		}
		if json.Unmarshal(b, &w) == nil && w.Error != nil {
			return w.Error
		}
		return fmt.Errorf("daemon: %s", resp.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// dismissInbox removes one notice or answered approval (also the sol.inbox.dismiss action).
func (d *Daemon) dismissInbox(id string) error {
	if err := d.API.Dismiss(id); err != nil {
		return err
	}
	d.emit(EvInbox, removed("id", id))
	return nil
}

// clearInbox removes every notice and answered approval whose result nobody still waits for
// (also the sol.inbox.clear action).
func (d *Daemon) clearInbox() (map[string]int, error) {
	ids, err := d.API.DismissAll()
	for _, id := range ids {
		d.emit(EvInbox, removed("id", id))
	}
	return map[string]int{"cleared": len(ids)}, err
}

package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/apv022/sol/internal/appapi"
	"github.com/apv022/sol/internal/apphost"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// appIconPath is where the UI root serves app icons (design/ADMIN.md): /app-icons/<id>?v=... for
// an app on this device, with &device=<id> for one on another of my devices.
const appIconPath = "/app-icons/"

// iconMissFor is how long a host that gave no icon is left alone. A page asks each time it draws.
const iconMissFor = time.Minute

// savedIcon is another device's app icon as kept in <dir>/app-icons/, so that it still shows
// while that device is away.
type savedIcon struct {
	Version string            `json:"version"`
	Icon    apphost.IconImage `json:"icon"`
}

// remoteIconURL is the icon of app id on another device; landing is the page to ask for it.
func remoteIconURL(device, id, version, landing string) string {
	u := apphost.IconURL(appIconPath, id, version) + "&device=" + url.QueryEscape(device)
	if landing != "/" {
		u += "&at=" + url.QueryEscape(landing)
	}
	return u
}

// serveAppIcon serves GET /app-icons/<id> on the UI root. It needs the session cookie like the
// wallpapers (the home page's own request carries it).
func (d *Daemon) serveAppIcon(w http.ResponseWriter, r *http.Request) {
	if !d.hasSession(r) {
		sol.WriteError(w, sol.Errorf("unauthorized", "This browser isn't signed in to Sol."))
		return
	}
	q := r.URL.Query()
	id, device := r.PathValue("id"), q.Get("device")
	var ic apphost.IconImage
	ok := false
	switch {
	case !feeds.ValidApp(id):
	case device != "" && device != d.DeviceID():
		ic, ok = d.remoteIcon(r.Context(), device, id, q.Get("v"), cmp.Or(q.Get("at"), "/"))
	default:
		if _, external := d.Host.External(id); external {
			d.serveExternalIcon(w, r)
			return
		}
		ic, ok = d.Host.AppIcon(r.Context(), id, strconv.Itoa(d.UIPort()))
	}
	if !ok {
		sol.WriteError(w, sol.Errorf("not_found", "no such icon"))
		return
	}
	apphost.ServeIcon(w, ic)
}

// remoteIcon returns the icon of app id on another of my devices: the saved one when it is of this
// version, else the one the app's page there declares, else whatever was saved last. It asks over
// the same path that opens the app, so it works with any Sol that lets this device open it.
func (d *Daemon) remoteIcon(ctx context.Context, device, id, version, landing string) (apphost.IconImage, bool) {
	if !d.listedSibling(device) || !appapi.SafeLanding(landing) || len(version) > 128 {
		return apphost.IconImage{}, false
	}
	file := filepath.Join(d.dir, "app-icons", websiteDevice(device)+"."+id+".json")
	var saved savedIcon
	have := false
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &saved) == nil {
		saved.Icon, have = apphost.CheckIcon(saved.Icon.Body)
	}
	if have && saved.Version == version {
		return saved.Icon, true
	}
	if t, ok := d.iconMisses.Load(file); ok && time.Since(t.(time.Time)) < iconMissFor {
		return saved.Icon, have
	}
	ss := d.siblingSession(device)
	if ss == nil {
		return saved.Icon, have
	}
	ic, err := apphost.PageIcon(ctx, landing, func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme, req.URL.Host, req.Host = "http", "peer", "peer"
		req.URL.Path, req.URL.RawPath = pairedAppUIPath+id+req.URL.Path, ""
		return ss.HTTPClient().Transport.RoundTrip(req)
	})
	if err != nil {
		if errors.Is(err, apphost.ErrNoIcon) {
			d.iconMisses.Store(file, time.Now())
		}
		return saved.Icon, have
	}
	d.iconMisses.Delete(file)
	if b, err := json.Marshal(savedIcon{Version: version, Icon: ic}); err == nil && os.MkdirAll(filepath.Dir(file), 0o700) == nil {
		if err := fsutil.WriteFileAtomic(file, b, 0o600); err != nil {
			d.log.Warn("saving an app icon", "app", id, "err", err)
		}
	}
	return ic, true
}

// siblingSession is the live session with one of my other devices, or nil.
func (d *Daemon) siblingSession(device string) *session.Session {
	ref, err := identity.ParseID(device)
	if err != nil {
		return nil
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok {
		return nil
	}
	if p := ss.Peer(); p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !p.Device.Equal(ref) {
		return nil
	}
	return ss
}

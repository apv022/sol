package daemon

import (
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/sol/internal/appapi"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

const hostedPath = "/p/hosted-apps"

type hostedApp struct {
	Fallback string           `json:"fallback,omitempty"`
	Offer    *pairedAppChoice `json:"offer,omitempty"`
	Progress string           `json:"progress,omitempty"`
	Landing  string           `json:"landing"`
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Version  string           `json:"version"`
	Running  bool             `json:"running"`
	URL      string           `json:"url,omitempty"`
	// Icon is where this device's UI root serves the app's icon. The asking device fills it in;
	// what the host says is ignored.
	Icon string `json:"icon,omitempty"`
}

func (d *Daemon) pairedURL(app, device string) string {
	return "http://" + app + "." + websiteDevice(device) + ".paired-app.localhost:" + strconv.Itoa(d.UIPort()) + "/"
}

// The same decision protects discovery, shortcuts and direct peer UI requests.
// Do not infer eligibility from a channel subscription or a shared port.
func (d *Daemon) allowPairedUI(p session.Peer, m *sol.Manifest) bool {
	device := identity.ID(p.Device)
	if AndroidShell() || runtime.GOOS == "android" || p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.listedSibling(device) || !declaresPairedUI(m) {
		return false
	}
	_, ok := d.Host.Dir(m.ID)
	if !ok {
		return false
	}
	current, ok := d.Host.Manifest(m.ID)
	return ok && current == m
}

// Vault access, Studio's per-device permission and dedicated clients have
// independent security contracts. A UI flag cannot override them.
func declaresPairedUI(m *sol.Manifest) bool {
	if m == nil || !m.PairedUI || !appapi.SafeLanding(m.UI) || slices.Contains(m.Scopes, "raypass-v1") || strings.HasPrefix(m.Exec, "builtin:") {
		return false
	}
	switch m.ID {
	case "sol", "solcrypt", "raypass", "raytube", "raytube-studio", "raygent", "raychat":
		return false

	}
	return true
}

func (d *Daemon) hostedApps(p session.Peer) []hostedApp {
	rows := []hostedApp{}
	for _, a := range d.Host.List() {
		if m := a.Manifest; d.allowPairedUI(p, m) {
			rows = append(rows, hostedApp{ID: m.ID, Name: m.Name, Landing: m.UI, Version: m.Version, Running: a.Addr != ""})
			d.describeHostedUpdate(p, &rows[len(rows)-1])
		}
	}
	return rows
}

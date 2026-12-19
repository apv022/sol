package daemon

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

const hostedPath = "/p/hosted-apps"

type hostedApp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Running bool   `json:"running"`
	URL     string `json:"url,omitempty"`
}

func (d *Daemon) pairedURL(app, device string) string {
	return "http://" + app + "." + websiteDevice(device) + ".paired-app.localhost:" + strconv.Itoa(d.UIPort()) + "/"
}

// The same decision protects discovery, shortcuts and direct peer UI requests.
// Do not infer eligibility from a channel subscription or a shared port.
func (d *Daemon) allowPairedUI(p session.Peer, m *sol.Manifest) bool {
	device := identity.ID(p.Device)
	if p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.listedSibling(device) || m == nil || m.UI == "" || slices.Contains(m.Scopes, "raypass-v1") || strings.HasPrefix(m.Exec, "builtin:") {
		return false
	}
	dir, ok := d.Host.Dir(m.ID)
	if !ok {
		return false
	}
	current, ok := d.Host.Manifest(m.ID)
	if !ok || current != m {
		return false
	}
	switch m.ID {
	case "sol", "solcrypt", "raypass", "raytube-studio", "raygent", "raychat":
		return false
	case "ares", "git":
		return true
	case "raytube":
		return studioAllows(dir, device)
	}
	return m.PairedUI
}

func hostedName(m *sol.Manifest) string {
	if m.ID == "raytube" {
		return "RayTube Studio"
	}
	return m.Name
}

func studioAllows(dir, device string) bool {
	file := filepath.Join(dir, "studio-config.json")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return false
	}
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	var cfg struct{ Allow, Host string }
	return err == nil && len(raw) <= 16384 && json.Unmarshal(raw, &cfg) == nil && cfg.Host == "" && cfg.Allow != "" && cfg.Allow == device
}

func (d *Daemon) hostedApps(p session.Peer) []hostedApp {
	rows := []hostedApp{}
	for _, a := range d.Host.List() {
		if m := a.Manifest; d.allowPairedUI(p, m) {
			rows = append(rows, hostedApp{ID: m.ID, Name: hostedName(m), Version: m.Version, Running: a.Addr != ""})
		}
	}
	return rows
}

func blockedHostedPath(raw string) bool {
	clean := path.Clean(raw)
	if clean != raw && clean+"/" != raw {
		return true
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(clean, "/"), "/")
	switch first {
	case "_sol", "admin", "agent", "p":
		return true
	}
	return false
}

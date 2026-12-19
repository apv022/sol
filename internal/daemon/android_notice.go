package daemon

import (
	"regexp"
	"slices"

	"github.com/apv022/sol/sdk/go/sol"
)

var noticeThread = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

// Look up all authority at tap time. Only the inbox ID comes from the pending
// intent. Device is the authenticated sender recorded by peerInbox.
func (d *Daemon) androidNotice(id string) (any, error) {
	for _, it := range d.API.InboxItems() {
		if it.ID != id || it.Kind != "notice" || it.Answer != "" || it.From != "" || !sol.ValidAppID(it.App) {
			continue
		}
		m, ok := d.Host.Manifest(it.App)
		if !ok {
			break
		}
		if it.Device == "" && it.Thread == "" && m.UI != "" {
			return map[string]string{"app": m.ID, "name": m.Name}, nil
		}
		b, bound := d.Host.External(it.App)
		if !bound || b.Package == "" || b.Cert == "" || !d.listedSibling(it.Device) || it.Device == d.DeviceID() {
			break
		}
		legacy := m.ID == "raygent" && b.Package == "app.raygent" && len(m.Android) == 0
		if !validThread(it.Thread) || (!legacy && !slices.Contains(m.Android, "notice-thread")) {
			break
		}
		return map[string]any{"app": m.ID, "package": b.Package, "cert": b.Cert, "device": it.Device, "thread": it.Thread, "legacy": legacy}, nil
	}
	return nil, sol.Errorf("forbidden", "notification destination unavailable")
}

func validThread(thread string) bool {
	return thread != "." && thread != ".." && noticeThread.MatchString(thread)
}

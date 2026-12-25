package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
)

// A manually installed app has no release listing. The registration endpoint
// used by Home must still resolve it independently on each eligible device.
func TestHomeShortcutHosts(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHANNEL_TEST_BINARY", exe)
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	client := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Owner", Device: "Laptop"}, nil)
	cookie := map[string]string{"Cookie": signedIn(t, client)}
	type registration struct {
		ID, URL string
		Running bool
	}
	install := func(name string) (*sold.Daemon, string) {
		t.Helper()
		h := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Join: true, Device: name}, client)
		waitSession(t, client, h)
		waitSession(t, h, client)
		dir := t.TempDir()
		for file, body := range map[string]string{
			"app.json": `{"id":"demo","name":"Reader","version":"1.0.0","exec":"run","ui":"/start","paired_ui":true,"scopes":[]}`,
			"run":      "#!/bin/sh\nexec \"$CHANNEL_TEST_BINARY\" -test.run '^TestChannelDemoProcess$'\n",
			"VERSION":  name,
		} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := h.Host.Install(dir); err != nil {
			t.Fatal(err)
		}
		base := "/admin/v1/devices/" + h.DeviceID()
		var health struct{ Channels *int }
		if code, body := ui(t, client, "", "GET", base+"/channel-apps/status", "", "", cookie); code != 200 || json.Unmarshal([]byte(body), &health) != nil || health.Channels == nil || *health.Channels != 0 {
			t.Fatalf("expected a host with no channels, status %d", code)
		}
		var app string
		eventually(t, "manual registration", func() bool {
			var rows []registration
			code, body := ui(t, client, "", "GET", base+"/hosted-apps", "", "", cookie)
			if code != 200 || json.Unmarshal([]byte(body), &rows) != nil || len(rows) != 1 || rows[0].ID != "demo" || !rows[0].Running {
				return false
			}
			app, _, _ = strings.Cut(strings.TrimPrefix(rows[0].URL, "http://"), ".localhost:")
			return strings.HasSuffix(rows[0].URL, "/start") && strings.HasSuffix(app, ".paired-app")
		})
		return h, app
	}
	first, one := install("Homelab")
	_, two := install("Studio")
	if one == two || version(client, "demo") != "" {
		t.Fatal("registrations must stay distinct and remote")
	}
	check := func(app string, want int, name string) {
		t.Helper()
		eventually(t, "exact host", func() bool {
			code, body := ui(t, client, app, "GET", "/version", "", "", nil)
			return code == want && (want != 200 || body == name)
		})
	}
	check(one, 200, "Homelab")
	check(two, 200, "Studio")
	if err := first.Sessions.Close(); err != nil {
		t.Fatal(err)
	}
	check(one, 503, "")
	check(two, 200, "Studio")
}

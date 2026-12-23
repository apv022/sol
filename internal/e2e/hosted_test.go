package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
	"github.com/apv022/sol/internal/identity"
)

// No anchor, channel, local client install, Solnet port, or DNS setup.
func TestHostedAppDirectory(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHANNEL_TEST_BINARY", exe)
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	host := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Owner", Device: "desk"}, nil)
	client := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Join: true, Device: "phone"}, host)
	waitSession(t, client, host)
	waitSession(t, host, client)
	outsider := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Other", Device: "other"}, nil)
	type row struct {
		ID, Name, URL, Icon string
		Running             bool
	}
	list := func(d *sold.Daemon) []row {
		t.Helper()
		raw, err := act(d, "sol.apps.hosted", map[string]string{"device": host.DeviceID()})
		var got []row
		if err != nil || json.Unmarshal(raw, &got) != nil || got == nil {
			t.Fatalf("directory: %s %v", raw, err)
		}
		return got
	}
	if len(list(client)) != 0 {
		t.Fatal("expected empty host")
	}
	install := func(id, allow string) {
		t.Helper()
		dir := t.TempDir()
		files := map[string]string{
			"app.json": fmt.Sprintf(`{"id":%q,"name":%q,"version":"1.0.0","exec":"run","ui":"/start","paired_ui":%t,"android":["microphone","share-file"],"scopes":[]}`, id, id, id == "solcrypt" || id == "demo"),
			"run":      "#!/bin/sh\nexec \"$CHANNEL_TEST_BINARY\" -test.run '^TestChannelDemoProcess$'\n",
			"VERSION":  id,
		}
		if allow != "" {
			files["studio-config.json"] = fmt.Sprintf(`{"allow":%q}`, allow)
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := host.Host.Install(dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"demo", "git", "solcrypt", "localonly"} {
		install(id, "")
	}
	install("raytube", client.DeviceID())
	var apps []row
	eventually(t, "eligible hosts", func() bool {
		apps = list(client)
		return len(apps) == 1 && apps[0].ID == "demo" && apps[0].Running
	})
	suffix := fmt.Sprintf(".localhost:%d/start", client.UIPort())
	t.Run("Android client cannot serve its own local UI", func(t *testing.T) {
		t.Setenv("SOL_ANDROID_SHELL", "1")
		var found bool
		for _, app := range host.Apps() {
			if app.ID == "demo" && app.Running && len(app.Android) == 2 && app.Android[0] == "microphone" && app.Android[1] == "share-file" {
				found = true
			}
		}
		if !found || len(list(client)) != 0 || version(host, "demo") == "" {
			t.Fatal("phone must retain local app without offering it")
		}
	})
	// The app's own icon, asked for over the same path that opens it, and kept for later.
	cookie := map[string]string{"Cookie": signedIn(t, client)}
	icon := func(path string) (int, string) { return ui(t, client, "", "GET", path, "", "", cookie) }
	if code, b := icon(apps[0].Icon); code != 200 || b != demoIcon {
		t.Fatalf("icon %q: %d %s", apps[0].Icon, code, b)
	}
	if code, _ := ui(t, client, "", "GET", apps[0].Icon, "", "", nil); code == 200 {
		t.Fatal("icon without a sign-in")
	}
	for _, path := range []string{
		strings.Replace(apps[0].Icon, "/demo?", "/localonly?", 1),              // not offered to my other devices
		strings.Replace(apps[0].Icon, host.DeviceID(), outsider.DeviceID(), 1), // not my device
	} {
		if code, _ := icon(path); code != 404 {
			t.Errorf("icon %s: %d", path, code)
		}
	}
	var label string
	for _, a := range apps {
		if version(client, a.ID) != "" {
			t.Fatal("client received an install")
		}
		app, ok := strings.CutSuffix(strings.TrimPrefix(a.URL, "http://"), suffix)
		if !ok || !strings.HasPrefix(app, a.ID+".") {
			t.Fatal("bad app origin")
		}
		label = strings.TrimPrefix(app, a.ID)
		eventually(t, "open "+a.ID, func() bool { code, b := ui(t, client, app, "GET", "/", "", "", nil); return code == 200 && b == a.ID })
		for _, tc := range []struct {
			path     string
			code     int
			location string
		}{{"/start", 302, "/landing"}, {"/escape", 502, ""}, {"/landing", 200, ""}} {
			req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d%s", client.UIPort(), tc.path), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = fmt.Sprintf("%s.localhost:%d", app, client.UIPort())
			browser := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			resp, err := browser.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.code || resp.Header.Get("Location") != tc.location {
				t.Fatalf("navigation %s: %d %s", tc.path, resp.StatusCode, resp.Header.Get("Location"))
			}
		}
		for _, path := range []string{"/admin/v1/status", "/_sol/v1/actions/call", "/agent/", "/p/hosted-apps"} {
			if code, _ := ui(t, client, app, "GET", path, "", "", nil); code == 200 {
				t.Errorf("forwarded %s", path)
			}
		}
		if code, _ := ui(t, client, app, "POST", "/write", origin(client, "other"), "", nil); code == 200 {
			t.Fatal("accepted cross-origin write")
		}
	}
	if _, err := act(outsider, "sol.apps.hosted", map[string]string{"device": host.DeviceID()}); errCode(err) != "forbidden" {
		t.Fatalf("outsider: %v", err)
	}
	if code, _ := ui(t, outsider, "demo"+label, "GET", "/", "", "", nil); code == 200 {
		t.Fatal("outsider opened app")
	}
	// Pairing as a contact is not authorization to query the native directory
	// or open a sibling-only URL, even through a live authenticated session.
	pairNodes(t, host, outsider)
	waitSession(t, outsider, host)
	ref, err := identity.ParseID(host.DeviceID())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/p/hosted-apps", "/p/paired-app-ui/demo/"} {
		waitSession(t, outsider, host)
		session, ok := outsider.Sessions.Session(ref)
		if !ok {
			t.Fatal("missing contact session")
		}
		resp, err := session.HTTPClient().Get("http://peer" + path)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("unexpected response to contact on %s: %d", path, resp.StatusCode)
		}
	}
	for _, id := range []string{"solcrypt", "localonly", "raytube", "git"} {
		if code, _ := ui(t, client, id+label, "GET", "/", "", "", nil); code != 403 {
			t.Errorf("%s returned %d", id, code)
		}
	}

	if err := host.Sessions.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "offline app origin", func() bool { code, _ := ui(t, client, "demo"+label, "GET", "/start", "", "", nil); return code == 503 })
	for _, v := range []string{"1.0.0", "2.0.0"} { // the saved icon, also when a newer one can't be had
		if code, b := icon(strings.Replace(apps[0].Icon, "v=1.0.0", "v="+v, 1)); code != 200 || b != demoIcon {
			t.Errorf("icon while the host is away: %d", code)
		}
	}
	if _, err := act(client, "sol.apps.hosted", map[string]string{"device": host.DeviceID()}); errCode(err) != "unavailable" {
		t.Fatalf("offline discovery: %v", err)
	}
}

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
		ID, Name, URL string
		Running       bool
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
			"app.json": fmt.Sprintf(`{"id":%q,"name":%q,"version":"1.0.0","exec":"run","ui":"/","paired_ui":%t,"scopes":[]}`, id, id, id == "solcrypt"),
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
	for _, id := range []string{"ares", "git", "solcrypt", "localonly"} {
		install(id, "")
	}
	install("raytube", client.DeviceID())
	var apps []row
	eventually(t, "eligible hosts", func() bool {
		apps = list(client)
		return len(apps) == 3 && apps[0].ID == "ares" && apps[1].ID == "git" && apps[2].ID == "raytube" && apps[0].Running && apps[1].Running && apps[2].Running
	})
	suffix := fmt.Sprintf(".localhost:%d/", client.UIPort())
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
	if code, _ := ui(t, outsider, "ares"+label, "GET", "/", "", "", nil); code == 200 {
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
	for _, path := range []string{"/p/hosted-apps", "/p/paired-app-ui/ares/"} {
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
	// A previously discovered URL confers no permission after Studio revocation.
	if err := os.WriteFile(filepath.Join(host.Dir(), "apps", "raytube", "studio-config.json"), []byte(`{"allow":"another"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if len(list(client)) != 2 {
		t.Fatal("revoked Studio listed")
	}
	for _, id := range []string{"solcrypt", "localonly", "raytube"} {
		if code, _ := ui(t, client, id+label, "GET", "/", "", "", nil); code != 403 {
			t.Errorf("%s returned %d", id, code)
		}
	}
}

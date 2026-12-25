package e2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
)

// Two independent manual installs have identical IDs and no channel offers. Opening
// one device must never reach the other, even after the selected device goes away.
func TestAndroidShortcutHosts(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHANNEL_TEST_BINARY", exe)
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	phone := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Owner", Device: "phone"}, nil)
	install := func(name string) (*sold.Daemon, string) {
		t.Helper()
		host := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Join: true, Device: name}, phone)
		waitSession(t, phone, host)
		waitSession(t, host, phone)
		dir := t.TempDir()
		for file, body := range map[string]string{
			"app.json": `{"id":"thoth","name":"Thoth","version":"1.0.0","exec":"run","ui":"/library","paired_ui":true,"scopes":[]}`,
			"run":      "#!/bin/sh\nexec \"$CHANNEL_TEST_BINARY\" -test.run '^TestChannelDemoProcess$'\n",
			"VERSION":  name,
		} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := host.Host.Install(dir); err != nil {
			t.Fatal(err)
		}
		if len(host.Channels()) != 0 {
			t.Fatal("unexpected subscription")
		}
		var origin string
		eventually(t, "manual app on "+name, func() bool {
			raw, err := act(phone, "sol.apps.hosted", map[string]string{"device": host.DeviceID()})
			var rows []struct{ ID, URL string }
			if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || rows[0].ID != "thoth" {
				return false
			}
			u, err := url.Parse(rows[0].URL)
			if err != nil || u.Path != "/library" || !strings.HasSuffix(u.Hostname(), ".paired-app.localhost") {
				return false
			}
			origin = strings.TrimSuffix(u.Hostname(), ".localhost")
			code, body := ui(t, phone, origin, "GET", u.Path, "", "", nil)
			return code == 200 && body == name
		})
		return host, origin
	}
	first, a := install("Oak")
	_, b := install("Birch")
	if a == b {
		t.Fatal("shared shortcut origin")
	}
	if err := first.Sessions.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "no failover", func() bool {
		code, _ := ui(t, phone, a, "GET", "/library", "", "", nil)
		other, body := ui(t, phone, b, "GET", "/library", "", "", nil)
		return code == 503 && other == 200 && body == "Birch"
	})
}

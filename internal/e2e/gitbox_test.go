package e2e

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"

	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/internal/channels"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
	"github.com/apv022/sol/internal/identity"
)

// TestHostedGitbox takes the real Linux tar from Gitbox make release-linux.
// The publisher, later version numbers and repositories are disposable.
func TestHostedGitbox(t *testing.T) {
	path := os.Getenv("SOL_GITBOX_TAR")
	if path == "" {
		t.Skip("set SOL_GITBOX_TAR to Gitbox 0.3.0 release-linux archive")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bundle, err := os.ReadFile(path)
	must(err)
	unpack, err := channels.Unpack(bytes.NewReader(bundle), filepath.Join(t.TempDir(), "bundle"))
	must(err)
	ctx := context.Background()
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	publisher := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Publisher", Device: "Build"}, nil)
	// Hold the verified artifact until the requesting browser is gone.
	var downloads atomic.Int32
	ready := make(chan struct{})
	resume := make(chan struct{})
	var upgrade []byte
	mirror := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-ready
		downloads.Add(1)
		select {
		case <-resume:
			w.Write(upgrade)
		case <-r.Context().Done():
		case <-time.After(45 * time.Second):
		}
	}))
	defer mirror.Close()
	host := startChanNode(t, p, mirror.Client(), sold.InitOptions{Name: "Owner", Device: "Homelab"}, nil)
	on := true
	_, err = host.UpdateDevice(ctx, host.DeviceID(), sold.DevicePatch{Anchor: &on})
	must(err)
	client := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Join: true, Device: "Laptop"}, host)
	waitSession(t, client, host)
	waitSession(t, host, client)
	repo := t.TempDir()
	run := func(program string, args ...string) string {
		t.Helper()
		cmd := exec.Command(program, args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", program, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("git", "init", "-b", "main")
	must(os.WriteFile(filepath.Join(repo, "README.md"), []byte("disposable repository"), 0600))
	run("git", "add", ".")
	run("git", "-c", "user.email=test@example.invalid", "-c", "user.name=Tester", "commit", "-m", "Synthetic commit")
	hash := run("git", "rev-parse", "HEAD")
	run(filepath.Join(unpack, "ritbox"), "admin", "-data", filepath.Join(host.Dir(), "appdata", "git"), "import", "-name", "orchard", "-source", repo)
	key, err := channels.NewKey("testgit")
	must(err)
	dev, err := sold.Connect(publisher.Dir())
	must(err)
	seq := uint64(0)
	publish := func(ver, notes string, data []byte) {
		t.Helper()
		seq++
		sum := sha256.Sum256(data)
		r := identity.Release{Seq: seq, App: "git", Version: ver, Time: uint64(time.Now().Unix()), Notes: notes, Artifacts: []identity.Artifact{{Platform: sold.ThisPlatform, Kind: identity.KindSolApp, SHA256: sum[:], Size: uint64(len(data))}}}
		if ver == "0.3.1" && notes != "migration" {
			upgrade = data
			r.Artifacts[0].Mirrors = []string{mirror.URL + "/gitbox"}
			close(ready)
		} else {
			must(dev.Upload(ctx, "/admin/v1/channels/blobs", bytes.NewReader(data), nil))
		}
		must(r.Sign(key.Private()))
		if ver == "0.3.1" && notes != "migration" {
			bad := r
			bad.Notes = "forged"
			if err := dev.Do(ctx, "POST", "/admin/v1/channels/hosted", map[string]any{"name": "testgit", "record": bad.Marshal()}, nil); err == nil {
				t.Fatal("forged Gitbox offer accepted")
			}
		}
		must(dev.Do(ctx, "POST", "/admin/v1/channels/hosted", map[string]any{"name": "testgit", "record": r.Marshal()}, nil))
	}
	publish("0.3.0", "", bundle)
	var link string
	eventually(t, "test publisher", func() bool {
		h := publisher.Hosted()
		if len(h) == 1 {
			link = h[0].Link
		}
		return link != ""
	})
	_, err = act(host, "sol.apps.follow", map[string]string{"link": link})
	must(err)
	var offer sold.AvailableApp
	waitRelease := func() {
		eventually(t, "signed release", func() bool { offer, _ = available(host, "git"); return offer.Seq == seq })
	}
	waitRelease()
	_, err = act(host, "sol.apps.install", map[string]string{"id": "git", "channel": offer.Channel, "seq": "1"})
	must(err)
	type row struct {
		ID, URL, Progress, Version string
		Offer                      json.RawMessage
	}
	lookup := func() (row, error) {
		t.Helper()
		raw, err := act(client, "sol.apps.hosted", map[string]string{"device": host.DeviceID()})
		if err != nil {
			return row{}, err
		}
		var rows []row
		must(json.Unmarshal(raw, &rows))
		for _, a := range rows {
			if a.ID == "git" {
				return a, nil
			}
		}
		return row{}, nil
	}
	discover := func() row {
		t.Helper()
		a, err := lookup()
		must(err)
		return a
	}
	var label string
	eventually(t, "real Gitbox", func() bool {
		a := discover()
		if a.URL == "" {
			return false
		}
		label = strings.Split(strings.TrimPrefix(a.URL, "http://"), ".localhost:")[0]
		code, b := ui(t, client, label, "GET", "/orchard/commit/"+hash, "", "", nil)
		return code == 200 && strings.Contains(b, "Synthetic commit")
	})
	if version(client, "git") != "" {
		t.Fatal("client installed Gitbox")
	}
	browser := func(step string) {
		if driver := os.Getenv("SOL_GITBOX_BROWSER"); driver != "" {
			t.Log(run(driver, client.UIURL(), step, hash))
		}
	}
	browser("browse")
	candidate := func(v string, broken bool) []byte {
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		for _, name := range []string{"app.json", "ritbox", "icon.svg"} {
			data, err := os.ReadFile(filepath.Join(unpack, name))
			must(err)
			if name == "app.json" {
				var m map[string]any
				must(json.Unmarshal(data, &m))
				m["version"] = v
				m["paired_ui"] = true
				data, err = json.Marshal(m)
				must(err)
			}
			if broken && name == "ritbox" {
				data = []byte("#!/bin/sh\nexit 1\n")
			}
			must(w.WriteHeader(&tar.Header{Name: name, Mode: 0700, Size: int64(len(data))}))
			_, err = w.Write(data)
			must(err)
		}
		must(w.Close())
		return buf.Bytes()
	}
	// A published migration blob is still retrievable from the onion by
	// hash. Give it a distinct payload so the upgrade must use its mirror.
	migration := candidate("0.3.1", false)
	migration = append(migration, make([]byte, 512)...)
	publish("0.3.1", "migration", migration)
	waitRelease()
	if a := discover(); a.Offer != nil || !strings.Contains(a.Progress, "backup") {
		t.Fatalf("migration: %+v", a)
	}
	next := candidate("0.3.1", false)
	if file := os.Getenv("SOL_GITBOX_UPGRADE"); file != "" {
		next, err = os.ReadFile(file)
		must(err)
		root, err := channels.Unpack(bytes.NewReader(next), filepath.Join(t.TempDir(), "next"))
		must(err)
		manifest, err := os.ReadFile(filepath.Join(root, "app.json"))
		must(err)
		if !bytes.Contains(manifest, []byte(`"paired_ui"`)) || !bytes.Contains(manifest, []byte(`"updates"`)) {
			t.Fatal("missing declared capabilities")
		}
		unpack = root
		t.Logf("exact Gitbox upgrade %x", sha256.Sum256(next))
	}
	publish("0.3.1", "Sol-No-Data-Change-From: 0.3.0", next)
	waitRelease()
	api, err := sold.Connect(client.Dir())
	must(err)
	endpoint := "/admin/v1/devices/" + host.DeviceID() + "/channel-apps"
	choice := map[string]any{"app": "git", "channel": offer.Channel, "seq": seq, "target": host.DeviceID(), "from": "0.3.0", "to": "0.3.1", "update": true}
	if err := api.Do(ctx, "POST", endpoint, choice, nil); errCode(err) != "forbidden" {
		t.Fatalf("non-admin: %v", err)
	}
	_, err = host.UpdateDevice(ctx, client.DeviceID(), sold.DevicePatch{Admin: &on})
	must(err)
	waitSession(t, client, host)
	eventually(t, "authorized update", func() bool { return discover().Offer != nil })
	choice["app"] = "sol"
	if err := api.Do(ctx, "POST", endpoint, choice, nil); errCode(err) != "forbidden" {
		t.Fatalf("remote core update: %v", err)
	}
	choice["app"] = "git"
	choice["target"] = publisher.DeviceID()
	if err := api.Do(ctx, "POST", endpoint, choice, nil); err == nil {
		t.Fatal("wrong host accepted")
	}
	choice["target"] = host.DeviceID()
	choice["to"] = "0.3.9"
	if err := api.Do(ctx, "POST", endpoint, choice, nil); err == nil {
		t.Fatal("wrong version accepted")
	}
	choice["to"] = "0.3.1"
	browser("update")
	// Simulate concurrent retries after losing the HTTP result.
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- api.Do(ctx, "POST", endpoint, choice, nil) }()
	}
	must(<-results)
	must(<-results)
	eventually(t, "one download", func() bool { return downloads.Load() == 1 })
	ref, err := identity.ParseID(host.DeviceID())
	must(err)
	ss, ok := client.Sessions.Session(ref)
	if !ok {
		t.Fatal("session lost before disconnect")
	}
	must(ss.Close())
	eventually(t, "replacement session", func() bool { now, ok := client.Sessions.Session(ref); return ok && now != ss })
	close(resume)
	waitSession(t, client, host)
	waitSession(t, host, client)
	// The replacement can itself give way to a better connection while the
	// host recovers. Retry only discovery, never the update request.
	eventually(t, "healthy", func() bool {
		a, err := lookup()
		if errCode(err) == "unavailable" {
			return false
		}
		must(err)
		return a.Version == "0.3.1" && strings.HasPrefix(a.Progress, "Healthy")
	})
	if downloads.Load() != 1 {
		t.Fatalf("downloads: %d", downloads.Load())
	}
	browser("reopen")
	publish("0.3.3", "Sol-No-Data-Change-From: 0.3.1", candidate("0.3.3", true))
	waitRelease()
	must(api.Do(ctx, "POST", endpoint, discover().Offer, nil))
	eventually(t, "verified rollback", func() bool { a := discover(); return a.Version == "0.3.1" && strings.Contains(a.Progress, "restored") })
	if code, b := ui(t, client, label, "GET", "/orchard/commit/"+hash, "", "", nil); code != 200 || !strings.Contains(b, "Synthetic commit") {
		t.Fatal("commit lost")
	}
	must(host.RemoveDevice(client.DeviceID()))
	if code, _ := ui(t, client, label, "GET", "/", "", "", nil); code == 200 {
		t.Fatal("revoked URL opened")
	}
	t.Logf("verified Gitbox commit %s after rollback", hash)
}

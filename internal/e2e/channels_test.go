package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/sol/internal/channels"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
	"github.com/apv022/sol/internal/identity"
	solruntime "github.com/apv022/sol/internal/runtime"
	"github.com/apv022/sol/sdk/go/sol"
)

// startChanNode starts a device on clearnet and Tor (run by p) whose channel mirrors are
// fetched with mirror; with join it joins admin's person.
func startChanNode(t *testing.T, p solruntime.Provider, mirror *http.Client, o sold.InitOptions, admin *sold.Daemon) *sold.Daemon {
	t.Helper()
	dir := t.TempDir()
	o.Config = sold.Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "SolDrive"),
		Transports: []sold.TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}, {Name: "tor"}}}
	if err := sold.Init(dir, o); err != nil {
		t.Fatal(err)
	}
	d, err := sold.Start(sold.Options{Dir: dir, InProcessApps: true, TorProvider: p, MirrorClient: mirror,
		Log: testLog(o.Device), SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if admin != nil {
		link, err := admin.Invite(true)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := d.Pair(context.Background(), link); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

type tarFile struct{ name, body string }

// appTar is a sol-app artifact of app demo at version, plus extra entries.
func appTar(t *testing.T, version string, extra ...tarFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	w := tar.NewWriter(zw)
	files := append([]tarFile{
		{"app.json", `{"id":"demo","name":"Demo","version":"` + version + `","exec":"run","ui":"/","paired_ui":true,"updates":{"method":"sol-channel","publisher":"install","format":"sol-app"},"scopes":["people"]}`},
		{"run", "#!/bin/sh\nexec \"$CHANNEL_TEST_BINARY\" -test.run '^TestChannelDemoProcess$'\n"},
		{"VERSION", version},
	}, extra...)
	for _, f := range files {
		if err := w.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(f.body))
	}
	w.Close()
	zw.Close()
	return buf.Bytes()
}

// act runs a built-in action through d's admin API.
func act(d *sold.Daemon, action string, args any) (json.RawMessage, error) {
	c, err := sold.Connect(d.Dir())
	if err != nil {
		return nil, err
	}
	var b []byte
	if args != nil {
		b, _ = json.Marshal(args)
	}
	var out json.RawMessage
	err = c.Do(context.Background(), "POST", "/admin/v1/actions/call", sol.ActionCall{Action: action, Args: b}, &out)
	return out, err
}

func errCode(err error) string {
	var se *sol.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func available(d *sold.Daemon, app string) (sold.AvailableApp, bool) {
	out, err := act(d, "sol.apps.available", nil)
	if err != nil {
		return sold.AvailableApp{}, false
	}
	var as []sold.AvailableApp
	json.Unmarshal(out, &as)
	for _, a := range as {
		if a.ID == app {
			return a, true
		}
	}
	return sold.AvailableApp{}, false
}

func version(d *sold.Daemon, app string) string {
	if m, ok := d.Host.Manifest(app); ok {
		return m.Version
	}
	return ""
}

// demoIcon is what the demo app's page names as its icon.
const demoIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"/>`

// TestChannelDemoProcess serves the signed test bundle as a real child of the host.
func TestChannelDemoProcess(t *testing.T) {
	if os.Getenv("CHANNEL_TEST_BINARY") == "" || os.Getenv("SOL_APP_LISTEN") == "" {
		t.Skip("only runs inside the channel test bundle")
	}
	api, err := sol.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /write", func(w http.ResponseWriter, r *http.Request) {
		caller := sol.CallerOf(r)
		if !caller.Self || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("SOL_APP_DATA"), "saved"), []byte(caller.Device), 0600); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		fmt.Fprint(w, caller.Device)
	})
	mux.HandleFunc("GET /start", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/landing", http.StatusFound) })
	mux.HandleFunc("GET /escape", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "//example.invalid/", http.StatusFound)
	})
	mux.HandleFunc("GET /landing", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<link rel="icon" href="mark.svg">`)
	})
	mux.HandleFunc("GET /mark.svg", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, demoIcon) })
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		v, _ := os.ReadFile("VERSION")
		w.Write(v)
	})
	if err := sol.Serve(t.Context(), api, mux); err != nil {
		t.Fatal(err)
	}
}

// TestChannels: a developer publishes app releases on their node's public onion; Alice follows
// the channel from her laptop, which tells her phone through the internal feed while one of
// them holds the Tor stream; she installs the app, an update is pushed and installed
// automatically, rolled back, then asked for in the Inbox. Forged, older, tampered and
// path-traversing releases are refused, an Android app gets a notice, and a mirror serves the
// bytes once the onion is gone.
func TestChannels(t *testing.T) {
	exe, exeErr := os.Executable()
	if exeErr != nil {
		t.Fatal(exeErr)
	}
	t.Setenv("CHANNEL_TEST_BINARY", exe)
	sold.ChannelRetryMin, sold.ChannelRetryMax = 50*time.Millisecond, 500*time.Millisecond
	fake := faultnet.NewFakeTor(t.TempDir())
	p := fake.Provider()

	var mu sync.Mutex
	mirrored := map[string][]byte{}
	mirror := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		b, ok := mirrored[r.URL.Path]
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	defer mirror.Close()

	dev := startChanNode(t, p, mirror.Client(), sold.InitOptions{Name: "Dev", Device: "ci"}, nil)
	laptop := startChanNode(t, p, mirror.Client(), sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	phone := startChanNode(t, p, mirror.Client(), sold.InitOptions{Join: true, Device: "phone"}, laptop)
	waitSession(t, laptop, phone)
	waitSession(t, phone, laptop)

	key, err := channels.NewKey("demo")
	if err != nil {
		t.Fatal(err)
	}
	devc, err := sold.Connect(dev.Dir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seq := uint64(0)
	// publish signs a release of app with one artifact (uploaded to the dev node unless
	// mirrorOnly) and hosts it.
	publish := func(app, ver, platform, kind string, art []byte, mirrorOnly bool) identity.Release {
		t.Helper()
		seq++
		sum := sha256.Sum256(art)
		a := identity.Artifact{Platform: platform, Kind: kind, SHA256: sum[:], Size: uint64(len(art))}
		if mirrorOnly {
			path := "/" + app + "-" + ver
			mu.Lock()
			mirrored[path] = art
			mu.Unlock()
			a.Mirrors = []string{mirror.URL + path}
		} else if err := devc.Upload(ctx, "/admin/v1/channels/blobs", bytes.NewReader(art), nil); err != nil {
			t.Fatal(err)
		}
		r := identity.Release{Seq: seq, App: app, Version: ver, Time: uint64(time.Now().Unix()), Notes: "Notes of " + ver, Artifacts: []identity.Artifact{a}}
		if app == "demo" && ver == "0.6.0" {
			r.Notes = "Sol-No-Data-Change-From: 0.3.0"
		}
		if err := r.Sign(key.Private()); err != nil {
			t.Fatal(err)
		}
		if err := devc.Do(ctx, "POST", "/admin/v1/channels/hosted", map[string]any{"name": "demo", "record": r.Marshal()}, nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	plat := sold.ThisPlatform
	publish("demo", "0.1.0", plat, identity.KindSolApp, appTar(t, "0.1.0"), false)
	var link string
	eventually(t, "the channel's onion", func() bool {
		hs := dev.Hosted()
		if len(hs) == 1 && hs[0].Link != "" {
			link = hs[0].Link
		}
		return link != ""
	})

	// Following is one device's action; the phone follows too, through the feed.
	if _, err := act(laptop, "sol.apps.follow", map[string]string{"link": link}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*sold.Daemon{laptop, phone} {
		eventually(t, "the release reaches "+d.DeviceID()[:6], func() bool { a, ok := available(d, "demo"); return ok && a.Version == "0.1.0" && a.Installable })
	}
	streams := func() (live, via int) {
		for _, d := range []*sold.Daemon{laptop, phone} {
			for _, c := range d.Channels() {
				switch c.Stream {
				case "live":
					live++
				case "via my other devices":
					via++
				}
			}
		}
		return
	}
	eventually(t, "exactly one device holding the stream", func() bool { l, v := streams(); return l == 1 && v == 1 })

	// A stale review must not install a different signed release.
	staleOffer, _ := available(laptop, "demo")
	if _, err := act(laptop, "sol.apps.install", map[string]string{"id": "demo", "channel": staleOffer.Channel, "seq": fmt.Sprint(staleOffer.Seq + 1)}); errCode(err) != "conflict" || version(laptop, "demo") != "" {
		t.Fatalf("stale install: %v", err)
	}
	// A one-time install must leave automatic updates off.
	phoneAdmin, err := sold.Connect(phone.Dir())
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/admin/v1/devices/" + laptop.DeviceID() + "/channel-apps"
	if err = phoneAdmin.Do(ctx, "POST", endpoint, map[string]any{"app": "demo", "channel": "test", "seq": 1}, nil); errCode(err) != "forbidden" {
		t.Fatalf("non-admin phone managed a paired host: %v", err)
	}
	hostAdmin, err := sold.Connect(laptop.Dir())
	if err != nil {
		t.Fatal(err)
	}
	grantPath := "/admin/v1/devices/" + phone.DeviceID() + "/channel-app-grant"
	var hostOffers []sold.AvailableApp
	eventually(t, "paired host offers", func() bool {
		return phoneAdmin.Do(ctx, "GET", endpoint, nil, &hostOffers) == nil && len(hostOffers) == 1
	})
	offer := hostOffers[0]
	choice := map[string]any{"app": offer.ID, "channel": offer.Channel, "seq": offer.Seq}
	review := map[string]any{"app": offer.ID, "channel": offer.Channel, "seq": offer.Seq, "preview": true}
	var preview struct {
		ID, Version, Channel string
		Seq                  uint64
		Scopes               []string
	}
	if err = phoneAdmin.Do(ctx, "POST", endpoint, review, &preview); err != nil || preview.Channel != offer.Channel || preview.Seq != offer.Seq || preview.ID != "demo" || preview.Version != "0.1.0" || len(preview.Scopes) != 1 || preview.Scopes[0] != "people" || version(laptop, "demo") != "" {
		t.Fatalf("signed preview: %+v, %v", preview, err)
	}
	review["seq"] = offer.Seq + 1
	if err = phoneAdmin.Do(ctx, "POST", endpoint, review, nil); errCode(err) != "conflict" {
		t.Fatalf("stale preview: %v", err)
	}
	if err = phoneAdmin.Do(ctx, "POST", "/admin/v1/devices/"+laptop.DeviceID()+"/channel-app-grant", choice, nil); errCode(err) != "forbidden" {
		t.Fatalf("non-admin could issue a grant: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err = hostAdmin.Do(ctx, "POST", grantPath, choice, nil); err != nil {
			t.Fatal(err)
		}
		for _, wrong := range []map[string]any{
			{"app": offer.ID, "channel": offer.Channel, "seq": offer.Seq + 1},
			{"app": offer.ID, "channel": "different", "seq": offer.Seq},
			{"app": offer.ID, "channel": offer.Channel, "seq": offer.Seq, "update": true},
		} {
			if err = phoneAdmin.Do(ctx, "POST", endpoint, wrong, nil); errCode(err) != "forbidden" {
				t.Fatalf("wrong scope accepted: %v", err)
			}
		}
		if i == 0 {
			if err = hostAdmin.Do(ctx, "DELETE", grantPath, nil, nil); err != nil {
				t.Fatal(err)
			}
			if err = phoneAdmin.Do(ctx, "POST", endpoint, choice, nil); errCode(err) != "forbidden" {
				t.Fatalf("revoked grant accepted: %v", err)
			}
		}
	}
	var receipt struct{ Policy string }
	if err = phoneAdmin.Do(ctx, "POST", endpoint, choice, &receipt); err != nil || receipt.Policy != sold.PolicyOff {
		t.Fatalf("one-time install: %+v %v", receipt, err)
	}
	if _, err := act(laptop, "sol.apps.auto", map[string]string{"id": "demo", "policy": "auto"}); err != nil {
		t.Fatal(err)
	}
	if err = phoneAdmin.Do(ctx, "POST", endpoint, choice, nil); errCode(err) != "forbidden" {
		t.Fatalf("grant replay accepted: %v", err)
	}
	if v := version(phone, "demo"); v != "" {
		t.Fatalf("install copied the app to the initiating device: %q", v)
	}
	if v := version(laptop, "demo"); v != "0.1.0" {
		t.Fatalf("installed %q", v)
	}
	if _, err := act(laptop, "sol.apps.install", map[string]string{"id": "demo"}); errCode(err) != "conflict" {
		t.Fatalf("installing twice: %v", err)
	}

	if err = phoneAdmin.Do(ctx, "GET", endpoint, nil, &hostOffers); err != nil || len(hostOffers) != 1 || !hostOffers[0].OwnerUI {
		t.Fatalf("host launcher: %+v %v", hostOffers, err)
	}
	app, ok := strings.CutSuffix(strings.TrimPrefix(hostOffers[0].URL, "http://"), fmt.Sprintf(".localhost:%d/", phone.UIPort()))
	if !ok || !strings.HasPrefix(app, "demo.") {
		t.Fatalf("bad launch URL %q", hostOffers[0].URL)
	}
	openVersion := func(want string) {
		eventually(t, "phone opens host version "+want, func() bool {
			code, body := ui(t, phone, app, "GET", "/", "", "", nil)
			return code == 200 && body == want
		})
	}
	openVersion("0.1.0")
	code, body := ui(t, phone, app, "POST", "/write", origin(phone, app), "", map[string]string{"Cookie": "fixture=1", "Authorization": "Bearer fixture", "Sol-Device": "forged"})
	if code != 200 || body != phone.DeviceID() {
		t.Fatalf("host action: %d %q", code, body)
	}
	if code, _ := ui(t, phone, app, "POST", "/_sol/v1/actions/call", origin(phone, app), "{}", nil); code != 404 {
		t.Fatalf("bridge returned %d", code)
	}

	// An update is pushed and installed by itself.
	publish("demo", "0.2.0", plat, identity.KindSolApp, appTar(t, "0.2.0"), false)
	eventually(t, "the automatic update", func() bool { return version(laptop, "demo") == "0.2.0" })
	if version(phone, "demo") != "" {
		t.Fatal("the phone installed an app it never installed")
	}
	dirOf := func() string {
		b, _ := os.ReadFile(filepath.Join(laptop.Dir(), "apps", "demo", "VERSION"))
		return string(b)
	}
	if dirOf() != "0.2.0" {
		t.Fatalf("app directory holds %q", dirOf())
	}

	openVersion("0.2.0")

	// Rollback puts 0.1.0 back, and the update rolled back from is not reapplied.
	if _, err := act(laptop, "sol.apps.rollback", map[string]string{"id": "demo"}); err != nil {
		t.Fatal(err)
	}
	if version(laptop, "demo") != "0.1.0" || dirOf() != "0.1.0" {
		t.Fatalf("after rollback: %s / %s", version(laptop, "demo"), dirOf())
	}
	if out, err := act(laptop, "sol.apps.update", map[string]string{"id": "demo"}); err != nil || !strings.Contains(string(out), "up_to_date") {
		t.Fatalf("update after rollback: %s %v", out, err)
	}

	openVersion("0.1.0")
	saved, err := os.ReadFile(filepath.Join(laptop.Dir(), "appdata", "demo", "saved"))
	if err != nil || string(saved) != phone.DeviceID() {
		t.Fatalf("lost host data: %v", err)
	}

	// Ask: an Inbox approval; approving installs.
	if _, err := act(laptop, "sol.apps.auto", map[string]string{"id": "demo", "policy": "ask"}); err != nil {
		t.Fatal(err)
	}
	publish("demo", "0.3.0", plat, identity.KindSolApp, appTar(t, "0.3.0"), false)
	var item sol.InboxItem
	eventually(t, "the update approval", func() bool {
		for _, it := range laptop.API.InboxItems() {
			if it.Kind == "approval" && it.Title == "Demo 0.3.0 is ready" && it.Answer == "" {
				item = it
				return true
			}
		}
		return false
	})
	if item.Body != "Notes of 0.3.0" || version(laptop, "demo") != "0.1.0" {
		t.Fatalf("item %+v, version %s", item, version(laptop, "demo"))
	}
	if _, err := laptop.API.Answer(ctx, item.ID, true); err != nil {
		t.Fatal(err)
	}
	if version(laptop, "demo") != "0.3.0" {
		t.Fatalf("approved, still %s", version(laptop, "demo"))
	}
	if _, err := act(laptop, "sol.apps.auto", map[string]string{"id": "demo", "policy": "off"}); err != nil {
		t.Fatal(err)
	}

	// Refused records: signed by another key while naming the channel, an older seq, and a
	// channel not followed.
	importRec := func(r identity.Release) error {
		c, _ := sold.Connect(laptop.Dir())
		return c.Do(ctx, "POST", "/admin/v1/channels/records", map[string]any{"record": r.Marshal()}, nil)
	}
	mallory, _ := identity.NewKey()
	sum := sha256.Sum256([]byte("evil"))
	forged := identity.Release{Seq: 99, App: "demo", Version: "6.6.6", Artifacts: []identity.Artifact{{Platform: plat, Kind: identity.KindSolApp, SHA256: sum[:], Size: 4}}}
	forged.Sign(mallory)
	forged.Channel = key.Private().PublicKey() // claims to be the channel; the signature says otherwise
	if err := importRec(forged); errCode(err) != "forbidden" {
		t.Fatalf("forged record: %v", err)
	}
	other := forged
	other.Sign(mallory) // a well-signed record of a channel I don't follow
	if err := importRec(other); errCode(err) != "forbidden" {
		t.Fatalf("unfollowed channel: %v", err)
	}
	old := identity.Release{Seq: 1, App: "demo", Version: "0.0.9", Artifacts: forged.Artifacts}
	old.Sign(key.Private())
	if err := importRec(old); errCode(err) != "conflict" {
		t.Fatalf("older seq: %v", err)
	}
	if a, _ := available(laptop, "demo"); a.Version != "0.3.0" {
		t.Fatalf("available after refusals: %+v", a)
	}

	// A tampered blob is refused, and nothing changes.
	r4 := publish("demo", "0.4.0", plat, identity.KindSolApp, appTar(t, "0.4.0"), false)
	os.WriteFile(filepath.Join(dev.Dir(), "channels", "blobs", r4.Artifacts[0].Hash()), appTar(t, "6.6.6"), 0o600)
	eventually(t, "0.4.0 offered", func() bool { a, _ := available(laptop, "demo"); return a.Version == "0.4.0" })
	if _, err := act(laptop, "sol.apps.update", map[string]string{"id": "demo"}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("tampered blob: %v", err)
	}
	if version(laptop, "demo") != "0.3.0" {
		t.Fatalf("after a tampered update: %s", version(laptop, "demo"))
	}

	// A tar that climbs out of its directory is refused.
	publish("demo", "0.5.0", plat, identity.KindSolApp, appTar(t, "0.5.0", tarFile{"../../evil", "x"}), false)
	eventually(t, "0.5.0 offered", func() bool { a, _ := available(laptop, "demo"); return a.Version == "0.5.0" })
	if _, err := act(laptop, "sol.apps.update", map[string]string{"id": "demo"}); err == nil || !strings.Contains(err.Error(), "leaves the archive") {
		t.Fatalf("traversal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(laptop.Dir(), "channels", "evil")); err == nil {
		t.Fatal("the traversal wrote a file")
	}

	// An Android app connected to Sol gets a notice; an APK is not installed by the daemon.
	if _, err := laptop.RegisterExternal(&sol.Manifest{ID: "raypass", Name: "Raypass", Version: "0.0.1"}, "org.example.raypass",
		"aa00000000000000000000000000000000000000000000000000000000000001", nil); err != nil {
		t.Fatal(err)
	}
	publish("raypass", "0.1.0", "android", identity.KindAPK, []byte("PK fake apk"), false)
	eventually(t, "the update notice", func() bool {
		for _, it := range laptop.API.InboxItems() {
			if it.Kind == "notice" && it.Title == "Raypass 0.1.0 is available" {
				return true
			}
		}
		return false
	})
	if _, err := act(laptop, "sol.apps.update", map[string]string{"id": "raypass"}); errCode(err) != "not_implemented" {
		t.Fatalf("apk update: %v", err)
	}

	// The onion goes away; the mirror still serves the bytes, checked against the signed hash.
	publish("demo", "0.6.0", plat, identity.KindSolApp, appTar(t, "0.6.0"), true)
	eventually(t, "0.6.0 offered on both devices", func() bool {
		a, _ := available(laptop, "demo")
		b, _ := available(phone, "demo")
		return a.Version == "0.6.0" && b.Version == "0.6.0"
	})
	if err := devc.Do(ctx, "DELETE", "/admin/v1/channels/hosted/demo", nil, nil); err != nil {
		t.Fatal(err)
	}
	upgrade, _ := available(laptop, "demo")
	update := map[string]any{"app": "demo", "channel": upgrade.Channel, "seq": upgrade.Seq, "update": true}
	if err = hostAdmin.Do(ctx, "POST", grantPath, update, nil); err != nil {
		t.Fatal(err)
	}
	update["preview"] = true
	if err = phoneAdmin.Do(ctx, "POST", endpoint, update, &preview); err != nil || preview.Version != "0.6.0" || version(laptop, "demo") != "0.3.0" {
		t.Fatalf("mirror preview: %+v %v", preview, err)
	}
	delete(update, "preview")
	// A legacy update cannot bypass the no-migration check or spend a grant.
	if err = phoneAdmin.Do(ctx, "POST", endpoint, update, nil); errCode(err) != "forbidden" {
		t.Fatalf("legacy hosted update: %v", err)
	}
	args := map[string]string{"device": laptop.DeviceID(), "id": "demo", "from": "0.3.0", "to": "0.6.0", "channel": upgrade.Channel, "seq": fmt.Sprint(upgrade.Seq)}
	raw, _ := json.Marshal(args)
	if err = phoneAdmin.Do(ctx, "POST", "/admin/v1/actions/call", sol.ActionCall{Action: "sol.apps.update-hosted", DryRun: true, Args: raw}, nil); err != nil || version(laptop, "demo") != "0.3.0" {
		t.Fatalf("dry run: %v", err)
	}
	args["id"] = "uninstalled"
	if _, err = act(phone, "sol.apps.update-hosted", args); err == nil || version(laptop, "uninstalled") != "" {
		t.Fatal("wrong app accepted")
	}
	args["id"] = "demo"
	if _, err = act(phone, "sol.apps.update-hosted", args); err != nil {
		t.Fatalf("paired update from mirror: %v", err)
	}
	eventually(t, "verified update on non-Anchor", func() bool {
		raw, err := act(phone, "sol.apps.hosted", map[string]string{"device": laptop.DeviceID()})
		var rows []struct{ ID, Version, Progress string }
		return err == nil && json.Unmarshal(raw, &rows) == nil && len(rows) == 1 && rows[0].ID == "demo" && rows[0].Version == "0.6.0" && strings.HasPrefix(rows[0].Progress, "Healthy")
	})
	openVersion("0.6.0")
	if version(laptop, "demo") != "0.6.0" {
		t.Fatalf("from the mirror: %s", version(laptop, "demo"))
	}

	var health struct {
		Device, Version string
		Channels        int
	}
	if err = phoneAdmin.Do(ctx, "GET", endpoint+"/status", nil, &health); err != nil || health.Device != laptop.DeviceID() || health.Version != sold.Version || health.Channels < 1 {
		t.Fatalf("wrong paired host status: %+v %v", health, err)
	}
	var offers []sold.AvailableApp
	if err = phoneAdmin.Do(ctx, "GET", endpoint, nil, &offers); err != nil {
		t.Fatal(err)
	}
	matched := false
	for _, row := range offers {
		if row.ID == "demo" && row.Installed == "0.6.0" && row.Previous == "0.3.0" && row.Process == "running" {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("updated app status: %+v", offers)
	}
	// A later paired client gets the very same origin without installing the binary.
	secondLaptop := startChanNode(t, p, mirror.Client(), sold.InitOptions{Join: true, Device: "second-laptop"}, laptop)
	waitSession(t, laptop, secondLaptop)
	otherAdmin, err := sold.Connect(secondLaptop.Dir())
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "second laptop discovers the updated app", func() bool {
		var rows []sold.AvailableApp
		if otherAdmin.Do(ctx, "GET", endpoint, nil, &rows) != nil {
			return false
		}
		for _, row := range rows {
			if row.ID == "demo" && row.Installed == "0.6.0" && row.URL == origin(secondLaptop, app)+"/" {
				return true
			}
		}
		return false
	})
	code, body = ui(t, secondLaptop, app, "POST", "/write", origin(secondLaptop, app), "", nil)
	if code != 200 || body != secondLaptop.DeviceID() || version(secondLaptop, "demo") != "" {
		t.Fatalf("second laptop: %d %q", code, body)
	}

	// An update that asks for more access is not installed by itself, whatever the policy: the
	// Inbox names what is new, once, and approving installs that very release.
	if _, err := act(laptop, "sol.apps.auto", map[string]string{"id": "demo", "policy": "auto"}); err != nil {
		t.Fatal(err)
	}
	wider := bytes.Replace(gunzip(t, appTar(t, "0.7.0")), []byte(`"scopes":["people"]}`), []byte(`"scopes":["dial"]}  `), 1)
	if err := importRec(publish("demo", "0.7.0", plat, identity.KindSolApp, wider, true)); err != nil {
		t.Fatal(err)
	}
	asks := func() (out []sol.InboxItem) {
		for _, it := range laptop.API.InboxItems() {
			if it.Title == "Demo 0.7.0 asks for more access" {
				out = append(out, it)
			}
		}
		return out
	}
	eventually(t, "the question about more access", func() bool { return len(asks()) == 1 })
	if it := asks()[0]; it.Kind != "approval" || !strings.Contains(it.Body, "scope dial") || strings.Contains(it.Body, "people") {
		t.Fatalf("%+v", it)
	}
	if _, err := act(laptop, "sol.apps.update", map[string]string{"id": "demo"}); errCode(err) != "conflict" || version(laptop, "demo") != "0.6.0" || len(asks()) != 1 {
		t.Fatalf("a plain update: %v, version %s, %d questions", err, version(laptop, "demo"), len(asks()))
	}
	if _, err := laptop.API.Answer(ctx, asks()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if version(laptop, "demo") != "0.7.0" {
		t.Fatalf("approved, still %s", version(laptop, "demo"))
	}
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

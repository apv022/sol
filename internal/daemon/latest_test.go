package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestManualSelection(t *testing.T) {
	k, err := identity.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	old := publisher["sol"]
	publisher["sol"] = identity.ID(k.Ref())
	defer func() { publisher["sol"] = old }()
	r := identity.Release{App: "sol", Version: "0.3.10", Time: 1700000000, Seq: 2, Artifacts: []identity.Artifact{{Kind: identity.KindSolApp, Platform: "linux-amd64", Size: 10, SHA256: make([]byte, 32), Mirrors: []string{"https://example.org/sol"}}}}
	if err := r.Sign(k); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0.3.9", "v0.3.10-beta.11", "0.2.0-beta.9"} {
		if _, err := selectUpdate(r, "sol", "sol", v, "linux-amd64"); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []string{"0.3.10", "v0.3.11", "dev", "0.4.0-beta.1", "1.0.0", "0.03.2"} {
		if _, err := selectUpdate(r, "sol", "sol", v, "linux-amd64"); err == nil {
			t.Fatal(v)
		}
	}
	for _, args := range [][3]string{{"sol", "sol", "android-arm64"}, {"sol", "sol", "linux-arm64"}, {"sol", "raygent", "linux-amd64"}, {"sol-mobile", "sol", "linux-amd64"}} {
		if _, err := selectUpdate(r, args[0], args[1], "0.3.0", args[2]); err == nil {
			t.Fatal(args)
		}
	}
	r.Artifacts[0].SHA256[0]++
	if _, err := selectUpdate(r, "sol", "sol", "0.3.0", "linux-amd64"); err == nil {
		t.Fatal("changed digest")
	}
}

func TestDrillChannelOnlyInBetaBuilds(t *testing.T) {
	oldV, oldB, oldP := Version, updateBase, updatePins
	t.Cleanup(func() { Version, updateBase, updatePins = oldV, oldB, oldP })
	updateBase, updatePins = "https://drill.example/sol/", "sol-mobile=testpin, raygent = other"
	gh := "https://github.com/apv022/sol-mobile/releases/latest/download/sol-channel.bin"
	Version = "0.3.2"
	if releaseURL("sol-mobile") != gh || pinFor("sol-mobile") != publisher["sol-mobile"] {
		t.Fatal("a stable build used the drill channel")
	}
	Version = "0.3.2-beta.1"
	if got := releaseURL("sol-mobile"); got != "https://drill.example/sol/sol-mobile/sol-channel.bin" {
		t.Fatalf("drill url %q", got)
	}
	if pinFor("sol-mobile") != "testpin" || pinFor("raychat") != publisher["raychat"] {
		t.Fatal("drill pins wrong")
	}
	updateBase = "http://drill.example/"
	if releaseURL("sol-mobile") != gh {
		t.Fatal("a plain-http drill base was used")
	}
}

// A connected app can have no manifest version ("1") or an old one. Only
// the bound APK under the Android shell can supply its installed version.
func TestAndroidUpdateTargets(t *testing.T) {
	d := testDaemon(t)
	for _, id := range []string{"raygent", "raychat", "solcrypt"} {
		m := &sol.Manifest{ID: id, Name: id}
		if id == "raychat" {
			m.Version = "0.2.0"
		}
		if _, err := d.RegisterExternal(m, "app."+id, extCert, nil); err != nil {
			t.Fatal(err)
		}
	}
	original := d.updateTargets()
	if original["raygent"] != "1" || original["raychat"] != "0.2.0" {
		t.Fatal(original)
	}
	if _, err := versionOrder(original["raygent"]); err == nil {
		t.Fatal("placeholder accepted")
	}
	t.Setenv("SOL_ANDROID_SHELL", "1")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d.dir, "android-versions.json"), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(fmt.Sprintf(`{"app.raygent":{"cert":%q,"version":"0.3.2"},"app.raychat":{"cert":%q,"version":"0.3.0"},"app.solcrypt":{"cert":%q,"version":"0.3.0"},"app.sol":{"version":"9.9.9"}}`, extCert, extCert, extCert))
	got := d.updateTargets()
	if got["sol"] != Version || got["raygent"] != "0.3.2" || got["solcrypt"] != "0.3.0" || got["raychat"] != "0.3.0" {
		t.Fatal(got)
	}
	write(fmt.Sprintf(`{"app.raygent":{"cert":%q,"version":"0.3.3"},"app.raychat":{"cert":"wrong","version":"0.2.0"}}`, extCert))
	if got = d.updateTargets(); len(got) != 2 || got["raygent"] != "0.3.3" {
		t.Fatal(got)
	}
	write("{")
	if got = d.updateTargets(); len(got) != 1 {
		t.Fatal(got)
	}
}

func TestCLITrustPins(t *testing.T) {
	if publisher["sol"] != cliupdate.SolPublisher || publisher["raygent"] != cliupdate.RaygentPublisher {
		t.Fatal("CLI and daemon publisher trust diverged")
	}
}

func TestExpectedPackage(t *testing.T) {
	for id, want := range map[string]string{"raychat": "app.raychat", "ares": "io.solarae.ares"} {
		if got := expectedPackage(id); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
}

// Ares keeps the Android package it shipped with. Its whole update runs here on a test
// channel: check, offer, download, and the receipt Android's confirmation needs.
func TestAresAndroidUpdate(t *testing.T) {
	oldV, oldB, oldP := Version, updateBase, updatePins
	t.Cleanup(func() { Version, updateBase, updatePins = oldV, oldB, oldP })
	key, err := identity.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := identity.NewKey()
	apk := []byte("disposable Ares APK")
	sum := sha256.Sum256(apk)
	var record, body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ares/sol-channel.bin":
			w.Write(record)
		case "/ares.apk":
			w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	publish := func(k identity.PrivateKey, app, version string, seq uint64) {
		t.Helper()
		r := identity.Release{App: app, Seq: seq, Version: version, Time: 1700000000 + seq, Artifacts: []identity.Artifact{
			{Kind: identity.KindSolApp, Platform: ThisPlatform, Size: 1, SHA256: sum[:], Mirrors: []string{srv.URL + "/desktop"}},
			{Kind: identity.KindAPK, Platform: "android-" + runtime.GOARCH, Size: uint64(len(apk)), SHA256: sum[:], Mirrors: []string{srv.URL + "/ares.apk"}}}}
		if err := r.Sign(k); err != nil {
			t.Fatal(err)
		}
		record = r.Marshal()
	}
	Version, updateBase, updatePins = "0.3.29-beta.1", srv.URL+"/", "ares="+identity.ID(key.Ref())
	t.Setenv("SOL_ANDROID_SHELL", "1")
	d := testDaemon(t)
	d.chans.mu.Lock()
	d.chans.client = srv.Client()
	d.chans.mu.Unlock()
	src := githubLatest{srv.Client()}
	ctx := t.Context()
	installed := func(version, cert string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d.dir, "android-versions.json"), []byte(fmt.Sprintf(`{"io.solarae.ares":{"cert":%q,"version":%q}}`, cert, version)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	row := func() updateRow {
		t.Helper()
		for _, r := range d.checkLatest(ctx, src) {
			if r.ID == "ares" {
				return r
			}
		}
		return updateRow{}
	}
	if _, err := d.RegisterExternal(&sol.Manifest{ID: "ares", Name: "Ares"}, "io.solarae.ares", extCert, nil); err != nil {
		t.Fatal(err)
	}
	installed("0.1.39", "another signer")
	if r := row(); r.ID != "" {
		t.Fatalf("an APK from another signer is listed: %+v", r)
	}
	installed("0.1.39", extCert)
	for name, bad := range map[string]func(){
		"another key": func() { publish(other, "ares", "0.1.40", 2) },
		"another app": func() { publish(key, "raychat", "0.1.40", 2) },
		"older":       func() { publish(key, "ares", "0.1.38", 2) },
		"the same":    func() { publish(key, "ares", "0.1.39", 2) },
	} {
		if bad(); row().Offer != "" {
			t.Fatalf("%s was offered", name)
		}
	}
	publish(key, "ares", "0.1.40", 2)
	r := row()
	if r.Installed != "0.1.39" || r.Available != "0.1.40" || r.Offer == "" {
		t.Fatalf("no offer: %+v", r)
	}
	receipt := filepath.Join(d.dir, "android-install.json")
	body = []byte("disposable Ares apk")
	if _, err := d.installLatest(ctx, src, "ares", r.Offer); err == nil {
		t.Fatal("changed APK accepted")
	}
	if _, err := os.Stat(receipt); err == nil {
		t.Fatal("changed APK was handed to Android")
	}
	body = apk
	out, err := d.installLatest(ctx, src, "ares", r.Offer)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.(updateRow); got.Status != "confirm in Android" || got.APK != hex.EncodeToString(sum[:]) {
		t.Fatalf("handoff %+v", got)
	}
	var stage map[string]string
	if b, err := os.ReadFile(receipt); err != nil || json.Unmarshal(b, &stage) != nil || stage["app"] != "ares" ||
		stage["package"] != "io.solarae.ares" || stage["cert"] != extCert || stage["version"] != "0.1.40" {
		t.Fatal("wrong receipt", stage, err)
	}
	installed("0.1.40", extCert)
	if r := row(); r.Offer != "" || r.Status != "up to date" {
		t.Fatalf("after the update: %+v", r)
	}
}

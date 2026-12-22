package daemon

import (
	"fmt"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
	"os"
	"path/filepath"
	"testing"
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

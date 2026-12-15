package daemon

import (
	"github.com/apv022/sol/internal/identity"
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

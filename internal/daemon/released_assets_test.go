package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/apv022/sol/internal/identity"
)

// TestReleasedAssets exercises the manual updater against local copies of both
// public signed channels. No network, test signing keys or installation needed.
func TestReleasedAssets(t *testing.T) {
	root := os.Getenv("SOL_RELEASE_FIXTURE")
	if root == "" {
		t.Skip("set SOL_RELEASE_FIXTURE to a directory containing sol and sol-mobile release assets")
	}
	var apk, version string
	for _, repo := range []string{"sol", "sol-mobile"} {
		raw, err := os.ReadFile(filepath.Join(root, repo, "sol-channel.bin"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := identity.ParseRelease(raw)
		if err != nil {
			t.Fatal(err)
		}
		if version != "" && version != r.Version {
			t.Fatal("desktop and mobile versions differ")
		}
		version = r.Version
		platforms := []string{"android-arm64"}
		if repo == "sol" {
			platforms = append(platforms, "linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64")
		}
		for _, platform := range platforms {
			a, err := selectUpdate(r, repo, "sol", "0.3.5", platform)
			if err != nil {
				t.Fatalf("%s %s from 0.3.5: %v", repo, platform, err)
			}
			if _, err = selectUpdate(r, repo, "sol", version, platform); err == nil || err.Error() != "up to date" {
				t.Fatalf("%s %s reoffered %s", repo, platform, version)
			}
			if platform == "android-arm64" {
				if apk != "" && apk != a.Hash() {
					t.Fatal("different APK digests")
				}
				apk = a.Hash()
			}
			t.Log(repo, platform, version)
		}
	}
}

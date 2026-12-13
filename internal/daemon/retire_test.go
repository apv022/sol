package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/apv022/sol/internal/apphost"
)

// Upgrading from a build that bundled Raygent: its registration goes, so the separately
// installed Raygent can register under its id; its data (chats, settings) stays for it. An app
// the person installed under that id is never touched.
func TestRetiredBuiltinKeepsData(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "apps", "raygent")
	data := filepath.Join(dir, "appdata", "raygent", "agent", "sessions")
	for _, d := range []string{reg, data} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(reg, "app.json"), []byte(`{"id":"raygent","version":"0.1.0","exec":"builtin:raygent"}`), 0o600)
	_ = os.WriteFile(filepath.Join(data, "s1.jsonl"), []byte("synthetic chat\n"), 0o600)
	cfgDir := filepath.Join(dir, "appdata", "raygent", "config")
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"host":"dev-laptop"}`), 0o600)

	if err := syncBuiltins(dir, map[string]apphost.Builtin{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reg); !os.IsNotExist(err) {
		t.Fatalf("the bundled registration is still there: %v", err)
	}
	for _, f := range []string{filepath.Join(data, "s1.jsonl"), filepath.Join(cfgDir, "settings.json")} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("data lost: %v", err)
		}
	}
	// The separately installed app (an installed package or an Android APK's registration).
	if err := os.MkdirAll(reg, 0o700); err != nil {
		t.Fatal(err)
	}
	own := []byte(`{"id":"raygent","version":"0.2.0","exec":"external:android:app.raygent"}`)
	_ = os.WriteFile(filepath.Join(reg, "app.json"), own, 0o600)
	if err := syncBuiltins(dir, map[string]apphost.Builtin{}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(reg, "app.json")); err != nil || string(b) != string(own) {
		t.Fatalf("the separately installed registration changed: %s %v", b, err)
	}
}

package daemon

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/identity"
)

// TestUpgradeFromEd25519: a data directory of the Ed25519 era (testdata/ed25519-era, made by
// v0.2.0-beta.4) starts as a new post-quantum identity with the same names, its old identity
// kept in pre-pq/, my profile name signed again, and my app data copied with the old person
// ID inside entries replaced by the new one; a second start copies nothing again.
func TestUpgradeFromEd25519(t *testing.T) {
	dir := t.TempDir()
	if err := copyDir("testdata/ed25519-era", dir); err != nil {
		t.Fatal(err)
	}
	cfg := Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "files"),
		Transports: []TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}
	if err := prepareDir(dir, &cfg, nil); err != nil {
		t.Fatal(err)
	}
	if !Initialised(dir) {
		t.Fatal("an Ed25519-era directory is not seen as set up (it would start setup over it)")
	}
	cfgBefore, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if err := Init(dir, InitOptions{Name: "X", Device: "y"}); !errors.Is(err, ErrExists) {
		t.Fatalf("init over an Ed25519-era identity: %v", err)
	}
	if cfgAfter, _ := os.ReadFile(filepath.Join(dir, "config.json")); string(cfgAfter) != string(cfgBefore) {
		t.Fatal("init over an Ed25519-era identity rewrote config.json")
	}
	start := func() *Daemon {
		d, err := Start(Options{Dir: dir, InProcessApps: true, Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := start()
	const oldPerson = "gybimzge7imwkn5b5v3bo3j43aje7uyx6seux2gn3wtnyrjgv4dq"
	me, _ := d.me()
	if me == oldPerson || len(me) != identity.IDLen {
		t.Fatalf("person after the upgrade: %q", me)
	}
	if mi := d.Me(); mi.Name != "Ada L." || !mi.CanSign {
		t.Fatalf("profile after the upgrade: %+v", mi)
	}
	if b, _ := d.Keyring.Bundle(); b.Person.Name != "Ada" || b.Devices.Devices[0].Name != "laptop" {
		t.Fatalf("names after the upgrade: %q %q", b.Person.Name, b.Devices.Devices[0].Name)
	}
	if _, err := os.Stat(filepath.Join(dir, PrePQDir, "keys", identity.KeyringFile)); err != nil {
		t.Fatal("the old keyring was not kept in pre-pq/")
	}
	tasks := func() []string {
		var titles []string
		for _, f := range d.Store.Feeds() {
			if !strings.HasPrefix(f.Feed, me+"/tasks/") {
				continue
			}
			es, err := d.Store.Read(f.Feed, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range es {
				// Migration re-appends retained records locally. The new transport
				// author is the upgrading device, independent of prior input origin.
				if e.Device != d.DeviceID() {
					t.Fatal("migration did not use the upgrading device")
				}
				if strings.Contains(string(e.Body), oldPerson) {
					t.Fatalf("an entry still names the old person: %s", e.Body)
				}
				if strings.Contains(string(e.Body), `"key":"l.owner"`) && !strings.Contains(string(e.Body), me) {
					t.Fatalf("the list's owner is not me: %s", e.Body)
				}
				for _, w := range []string{"call mom", "file taxes"} {
					if strings.Contains(string(e.Body), `"`+w+`"`) {
						titles = append(titles, w)
					}
				}
			}
		}
		sort.Strings(titles)
		return titles
	}
	if got := tasks(); strings.Join(got, ",") != "call mom,file taxes" {
		t.Fatalf("tasks after the upgrade: %v", got)
	}
	if u := d.Upgrade(); !u.Upgraded || u.Copied == 0 || len(u.Redo) == 0 {
		t.Fatalf("upgrade info: %+v", u)
	}
	d.Close()

	d = start()
	defer d.Close()
	if got := tasks(); strings.Join(got, ",") != "call mom,file taxes" {
		t.Fatalf("after a second start: %v", got)
	}
}

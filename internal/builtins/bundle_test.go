package builtins

import (
	"github.com/apv022/sol/sdk/go/sol"
	"testing"
)

func TestDefaultApps(t *testing.T) {
	all := All()
	for _, id := range []string{"files", "notes", "calendar", "tasks"} {
		b := all[id]
		m, err := sol.ParseManifest(b.Manifest)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if m.ID != id || m.Exec != "builtin:"+id || b.Run == nil {
			t.Errorf("incomplete binding for %s", id)
		}
	}
}

// Raygent ships separately from beta 8: never bundled again (it would shadow its own APK and
// package under the same id).
func TestRaygentIsNotBundled(t *testing.T) {
	if _, ok := All()["raygent"]; ok {
		t.Fatal("raygent is bundled")
	}
}

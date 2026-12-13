package e2e

import (
	"testing"

	"github.com/apv022/sol/internal/builtins"
	sold "github.com/apv022/sol/internal/daemon"
)

// TestSiblingsWithoutManager checks that membership also yields a usable path.
func TestSiblingsWithoutManager(t *testing.T) {
	a := startNode(t, sold.InitOptions{Name: "Alice", Device: "manager"}, nil)
	b, c := joinNode(t, a, builtins.All()), joinNode(t, a, builtins.All())
	if b.Keyring.IsAdmin() || c.Keyring.IsAdmin() {
		t.Fatal("expected two non-managers")
	}
	eventually(t, "both signed lists", func() bool { return len(b.Devices()) == 3 && len(c.Devices()) == 3 })
	eventually(t, "direct sibling session", func() bool { return pathBetween(b, c) != "" })
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	syncs(t, b, c, "out.txt", "from laptop")
	// Restart one device with a new ephemeral port. It must redial the
	// surviving sibling from its persisted address, without the manager.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := sold.Start(sold.Options{Dir: b.Dir(), Builtins: builtins.All(), InProcessApps: true})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	waitSession(t, restarted, c)
	syncs(t, c, restarted, "back.txt", "from phone")
}

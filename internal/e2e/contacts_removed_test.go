package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
)

// TestRemovedContactIsForgotten: removing a contact on one of my devices ends what we share with
// each other, both ways, and every device of mine lets go of their certificate and addresses. A
// contact added again starts with nothing shared.
func TestRemovedContactIsForgotten(t *testing.T) {
	laptop := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	phone := joinNode(t, laptop, nil)
	bob := startNode(t, sold.InitOptions{Name: "Bob", Device: "desktop"}, nil)
	pairNodes(t, laptop, bob)
	waitSession(t, laptop, bob)
	waitSession(t, phone, bob)
	mine := []*sold.Daemon{laptop, phone}
	alice, bobID := laptop.PersonID(), bob.PersonID()
	pub, _ := identity.ParseID(bobID)

	share := func(d *sold.Daemon, name, to string) {
		t.Helper()
		if _, err := d.Store.Append("chat", name, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.Shares.Share("chat", name, []string{to}, feeds.ModeRead); err != nil {
			t.Fatal(err)
		}
	}
	share(laptop, "mine", bobID)
	share(bob, "his", alice)
	eventually(t, "the shares everywhere", func() bool {
		for _, d := range mine {
			if d.Shares.Mode("chat", "mine", bobID) == "" || d.Shares.Incoming(bobID, "chat", "his") == "" {
				return false
			}
		}
		return bob.Shares.Incoming(alice, "chat", "mine") != ""
	})

	if err := laptop.Unpair(context.Background(), bobID); err != nil {
		t.Fatal(err)
	}
	for _, d := range mine {
		eventually(t, "nothing of Bob on "+d.Dir(), func() bool {
			_, _, cached := d.Cache.Latest(pub)
			return !cached && !d.Contacts.IsContact(pub) && !inBook(t, d, pub) &&
				d.Shares.Mode("chat", "mine", bobID) == "" && len(d.Shares.IncomingAll(bobID)) == 0
		})
	}
	eventually(t, "Bob drops Alice", func() bool {
		return len(bob.People()) == 0 && bob.Shares.Mode("chat", "his", alice) == "" && len(bob.Shares.IncomingAll(alice)) == 0
	})

	// Added again: a contact like any new one.
	pairNodes(t, laptop, bob)
	waitSession(t, laptop, bob)
	share(bob, "new", alice)
	eventually(t, "the new share", func() bool { return laptop.Shares.Incoming(bobID, "chat", "new") != "" })
	if laptop.Shares.CanRead(bobID, alice+"/chat/mine") || laptop.Shares.Incoming(bobID, "chat", "his") != "" {
		t.Fatal("an old share came back with the contact")
	}
}

// inBook reports whether d keeps a bundle of person on disk.
func inBook(t *testing.T, d *sold.Daemon, person identity.Ref) bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(d.Dir(), "peers.json"))
	if err != nil {
		return false
	}
	var m map[string][]byte
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, v := range m {
		if b, err := identity.ParseBundle(v); err == nil && b.Person.Person.Equal(person) {
			return true
		}
	}
	return false
}

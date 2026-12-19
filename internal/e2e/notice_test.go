package e2e

import (
	"context"
	"net/http"
	"strings"
	"testing"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestAndroidNotice(t *testing.T) {
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	b := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Alice", Device: "phone"}, nil)
	a := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Join: true, Device: "desk"}, b)
	waitSession(t, a, b)
	waitSession(t, b, a)
	ctx := context.Background()
	c, err := sold.Connect(b.Dir())
	if err != nil {
		t.Fatal(err)
	}
	check := func(id string) (map[string]any, error) {
		var out map[string]any
		err := c.Do(ctx, "GET", "/admin/v1/inbox/"+id+"/android", nil, &out)
		return out, err
	}
	var last string
	for _, id := range []string{"raygent", "reader", "legacy"} {
		m := sol.Manifest{ID: id, Name: id, Scopes: []string{"inbox"}}
		if id == "reader" {
			m.Android = []string{"notice-thread"}
		}
		original := m
		sender, err := a.RegisterExternal(&m, "app."+id, strings.Repeat("a", 64), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = b.RegisterExternal(&original, "app."+id, strings.Repeat("b", 64), nil); err != nil {
			t.Fatal(err)
		}
		api, err := sol.New(sender.API, sender.Token)
		if err != nil {
			t.Fatal(err)
		}
		for _, thread := range []string{"../evil", "intent:abc", "https://other", "..", "room-7"} {
			notice, err := api.PostInbox(ctx, sol.InboxPost{Kind: "notice", To: "self", Device: b.DeviceID(), Title: "Test", Thread: thread})
			if err != nil {
				t.Fatal(err)
			}
			o, err := check(notice.ID)
			if thread != "room-7" || id == "legacy" {
				if err == nil {
					t.Fatal("unscoped", o)
				}
				continue
			}
			if err != nil || o["device"] != a.DeviceID() || o["thread"] != thread || o["app"] != id || o["legacy"] != (id == "raygent") {
				t.Fatal(o, err)
			}
			last = notice.ID
		}
	}
	if err = b.RemoveDevice(a.DeviceID()); err != nil {
		t.Fatal(err)
	}
	if _, err = check(last); err == nil {
		t.Fatal("revoked notice opened")
	}
}

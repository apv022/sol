package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestElectHolder(t *testing.T) {
	devs := []DeviceInfo{
		{ID: "c", Online: true},
		{ID: "a", Online: false, Anchor: true}, // an anchor that is down does not hold it
		{ID: "b", Online: true, This: true},
	}
	if h, ok := electHolder(devs); !ok || h.ID != "b" {
		t.Fatalf("lowest online: %+v", h)
	}
	devs[0].Anchor = true
	if h, _ := electHolder(devs); h.ID != "c" {
		t.Fatalf("anchor first: %+v", h)
	}
	devs[1].Online = true
	if h, _ := electHolder(devs); h.ID != "a" {
		t.Fatalf("lowest anchor: %+v", h)
	}
	if _, ok := electHolder([]DeviceInfo{{ID: "x"}}); ok {
		t.Fatal("a holder among devices that are all down")
	}
}

// TestChannelActionsNeedApprovalForAgents: what changes which code runs on this device, or
// whom it trusts for it, waits for the person when an agent asks.
func TestChannelActionsNeedApprovalForAgents(t *testing.T) {
	for _, name := range []string{"sol.apps.follow", "sol.apps.install", "sol.apps.update", "sol.apps.auto", "sol.apps.rollback"} {
		s, ok := solSpec(name)
		if !ok || s.Approval != "agents" {
			t.Errorf("%s: %+v", name, s)
		}
	}
	for _, name := range []string{"sol.apps.channels", "sol.apps.available", "sol.apps.updates"} {
		if s, ok := solSpec(name); !ok || s.Effect != "read" {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestPairedAppRequiresExactOffer(t *testing.T) {
	var d Daemon
	for _, c := range []pairedAppChoice{
		{},
		{App: "demo", Channel: "publisher"},
		{App: "demo", Seq: 1},
		{Channel: "publisher", Seq: 1},
	} {
		if _, err := d.applyPairedApp(t.Context(), c); err == nil {
			t.Fatalf("incomplete release should fail: %+v", c)
		}
	}
}

func TestPairedAppUnauthenticatedCannotReachHost(t *testing.T) {
	for _, handler := range []http.HandlerFunc{(&Daemon{}).peerApps, (&Daemon{}).peerAppsChanged, (&Daemon{}).servePairedAppUI} {
		func() {
			defer func() {
				if v := recover(); v != http.ErrAbortHandler {
					t.Fatalf("unpaired request should be aborted without response: %v", v)
				}
			}()
			handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "http://peer/p/channel-apps", nil))
		}()
	}
}

func TestPairedAppHostOrigin(t *testing.T) {
	for _, name := range []string{"demo.bad.paired-app", "demo.1234567890abcdef.paired-app.evil", "bad!.1234567890abcdef.paired-app"} {
		if pairedAppHostRE.MatchString(name) {
			t.Errorf("accepted invalid origin %q", name)
		}
	}
	if !pairedAppHostRE.MatchString("demo.1234567890abcdef.paired-app") {
		t.Fatal("valid host rejected")
	}
}

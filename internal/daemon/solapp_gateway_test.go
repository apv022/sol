package daemon

import (
	"encoding/json"
	"errors"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

func TestGatewayOwnerActions(t *testing.T) {
	d := testDaemon(t)
	admin := adminClient(t, d)
	ctx := t.Context()
	const path = "/admin/v1/actions/call"
	var status struct{ Device, Person string }
	if err := admin.Do(ctx, "POST", path, sol.ActionCall{Action: "sol.gateway.status"}, &status); err != nil || status.Device != d.DeviceID() || status.Person != d.PersonID() {
		t.Fatalf("owner status: %v", err)
	}
	var overview map[string]json.RawMessage
	if err := admin.Do(ctx, "POST", path, sol.ActionCall{Action: "sol.console.overview"}, &overview); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hosting", "gateway", "onions", "tunnels"} {
		if _, ok := overview[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
	k, pub, err := NewAgentKey("gate")
	if err != nil {
		t.Fatal(err)
	}
	info, err := d.IssueAgent("gate", pub, []string{"*"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	k.Cert = info.Cert
	p := filepath.Join(t.TempDir(), "gate.key")
	if err := k.Save(p); err != nil {
		t.Fatal(err)
	}
	agent, err := ConnectAgent(d.Dir(), p)
	if err != nil {
		t.Fatal(err)
	}
	var apps []ActionApp
	if err := agent.Do(ctx, "GET", "/agent/v1/actions?app=sol", nil, &apps); err != nil || len(apps) != 1 {
		t.Fatalf("agent listing: %v", err)
	}
	for _, a := range apps[0].Actions {
		if localHostingAction(a.Name) {
			t.Fatalf("advertised %s to an agent", a.Name)
		}
	}
	for _, s := range append(gatewayActions(), consoleActions()...) {
		call := sol.ActionCall{Action: s.Name, Args: json.RawMessage(`{}`), DryRun: true}
		var se *sol.Error
		if err := agent.Do(ctx, "POST", "/agent/v1/actions/call", call, nil); !errors.As(err, &se) || se.Code != "forbidden" {
			t.Fatalf("agent %s: %v", s.Name, err)
		}
		for _, dry := range []bool{false, true} {
			call.DryRun = dry
			if _, err := d.API.Call(ctx, "reader", call); !errors.As(err, &se) || se.Code != "not_found" {
				t.Fatalf("delegated %s dry=%v: %v", s.Name, dry, err)
			}
		}
	}
	if len(d.API.InboxItems()) != 0 {
		t.Fatal("filed a delegable request")
	}
	for _, call := range []sol.ActionCall{
		{Action: "sol.console.overview", Person: "remote"},
		{Action: "sol.console.overview", Args: json.RawMessage(`{"probe":true}`)},
		{Action: "sol.gateway.status", Person: "remote"},
		{Action: "sol.gateway.status", Args: json.RawMessage(`{"unknown":true}`)},
		{Action: "sol.gateway.set", Args: json.RawMessage(`{"domain":"web.example"}`)},
		{Action: "sol.gateway.set", Args: json.RawMessage(`{"role":"edge","peer":"peer","device":"device","service":"app","domain":"web.example","prefix":"/","mode":"read","confirm":"web.example","url":"http://localhost"}`)},
	} {
		var se *sol.Error
		if err := admin.Do(ctx, "POST", path, call, nil); !errors.As(err, &se) || se.Code != "bad_request" {
			t.Fatalf("%s: %v", call.Action, err)
		}
	}
}

func TestGatewayBrowserOwner(t *testing.T) {
	for _, same := range []bool{true, false} {
		d := testDaemonAs(t, func(_, _ netip.AddrPort) (bool, error) { return same, nil })
		host := "localhost:" + strconv.Itoa(d.UIPort())
		cookie := login(t, d)
		for _, action := range []string{"sol.gateway.status", "sol.console.overview"} {
			for _, site := range []string{"same-origin", "cross-site"} {
				resp := uiReq(t, d, "POST", host, "/admin/v1/actions/call", "http://"+host, cookie, `{"action":"`+action+`","args":{}}`, map[string]string{"Sec-Fetch-Site": site})
				want := 403
				if same && site == "same-origin" {
					want = 200
				}
				if resp.StatusCode != want || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
					t.Fatalf("%s same-user %v, %s: %d %s", action, same, site, resp.StatusCode, resp.Header.Get("Content-Type"))
				}
			}
		}
	}
}

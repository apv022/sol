package daemon

import (
	"context"
	"strings"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

func localHostingAction(s string) bool {
	return isGatewayAction(s) || strings.HasPrefix(s, "sol.console.")
}
func consoleActions() []sol.ActionSpec {
	str := &sol.Schema{Type: "string"}
	choice := func(v ...string) *sol.Schema { return &sol.Schema{Type: "string", Enum: enumOf(v)} }
	set := &sol.Schema{Type: "object", Required: []string{"id", "confirm", "network", "service", "prefix", "mode", "access"}, Properties: map[string]*sol.Schema{"id": str, "confirm": str, "network": choice("onion", "i2p"), "service": str, "address": str, "prefix": str, "mode": choice("read", "full", "nostr"), "access": choice("private", "public"), "limit": {Type: "integer"}, "rate": {Type: "integer"}}}
	id := &sol.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*sol.Schema{"id": str}}
	confirm := &sol.Schema{Type: "object", Required: []string{"id", "confirm"}, Properties: map[string]*sol.Schema{"id": str, "confirm": str}}
	return []sol.ActionSpec{
		{Name: "sol.console.node", Effect: sol.EffectDestructive, Input: &sol.Schema{Type: "object", Required: []string{"app", "operation", "confirm"}, Properties: map[string]*sol.Schema{"app": str, "confirm": str, "operation": choice("start", "stop", "status", "health")}}, Description: "Control an optional app node here. Repeat the app ID in confirm. No sharing or publication."},
		{Name: "sol.console.overview", Effect: sol.EffectRead, Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{}}, Description: "Inspect this device's services, app nodes, gateway, overlays, raw onions and tunnels. No probes or changes."},
		{Name: "sol.console.status", Effect: sol.EffectRead, Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{}}, Description: "Inspect local services, router instructions, route status and recent HTTP outcomes."},
		{Name: "sol.console.set", Effect: sol.EffectWrite, Input: set, Description: "Stage or edit a paused HTTP route. Repeat id in confirm. Omit address for initial router setup. Set limit in connections and rate in requests per minute."},
		{Name: "sol.console.check", Effect: sol.EffectRead, Input: id, Description: "Test local TCP reachability without contacting an overlay."},
		{Name: "sol.console.pause", Effect: sol.EffectWrite, Input: id, Description: "Disconnect visitors and stop accepting requests."},
		{Name: "sol.console.resume", Effect: sol.EffectDestructive, Input: confirm, Description: "Listen for the configured router. Public routes admit strangers. Repeat id in confirm."},
		{Name: "sol.console.rotate", Effect: sol.EffectDestructive, Input: confirm, Description: "Replace a paused private route credential. Repeat id in confirm."},
		{Name: "sol.console.remove", Effect: sol.EffectDestructive, Input: confirm, Description: "Revoke the route. Remove external router settings separately. Repeat id in confirm."},
	}
}

func (d *Daemon) operateNode(ctx context.Context, a map[string]string, dry bool) (any, error) {
	id, op := a["app"], a["operation"]
	if !sol.ValidAppID(id) || a["confirm"] != id || !d.serviceAdmin(d.Keyring.DevicePublic()) {
		return nil, sol.Errorf("forbidden", "local manager and exact app confirmation required")
	}
	app, ok := d.Host.App(id)
	if !ok || app.Manifest.Operator == nil || app.Manifest.Operator.Node == nil {
		return nil, sol.Errorf("not_found", "no installed node declaration")
	}
	port := app.Manifest.Operator.Node.Port
	if op == "start" || op == "stop" {
		if d.sealedPort(port) {
			return nil, sol.Errorf("forbidden", "reserved Sol endpoint")
		}
		for _, s := range d.ports.Services() {
			if s.Port == port {
				return nil, sol.Errorf("conflict", "remove service registrations on this port before starting or stopping the node")
			}
		}
		for _, s := range d.onions.List() {
			if s.Port == port {
				return nil, sol.Errorf("conflict", "review raw onion publication on this port first")
			}
		}
	}
	if dry {
		return map[string]any{"dry_run": true, "app": id, "operation": op, "port": port}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return d.API.OperateNode(ctx, id, op, port)
}

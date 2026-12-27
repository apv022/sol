package daemon

import (
	"strings"

	"github.com/apv022/sol/sdk/go/sol"
)

const gatewayPrefix = "sol.gateway."

func isGatewayAction(action string) bool { return strings.HasPrefix(action, gatewayPrefix) }

// gatewayActions is part of the local admin manifest only. Publication is never
// an app capability, a delegated agent scope or an approvable Inbox request.
func gatewayActions() []sol.ActionSpec {
	str := &sol.Schema{Type: "string"}
	domain := &sol.Schema{Type: "object", Required: []string{"domain"}, Properties: map[string]*sol.Schema{"domain": str}}
	set := &sol.Schema{Type: "object",
		Required: []string{"role", "domain", "peer", "device", "service", "prefix", "mode", "confirm"},
		Properties: map[string]*sol.Schema{
			"role":   {Type: "string", Enum: enumOf([]string{"origin", "edge"})},
			"mode":   {Type: "string", Enum: enumOf([]string{"read", "full", "nostr-public", "nostr-private"})},
			"domain": str, "peer": str, "device": str, "service": str,
			"prefix": str, "confirm": str, "listen": str, "access_hash": str,
		},
	}
	return []sol.ActionSpec{
		{Name: "sol.gateway.status", Effect: sol.EffectRead, Columns: []string{"role", "domain", "service", "prefix", "mode", "state", "active"}, Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{}},
			Description: "Inspect this device’s Public Gateway routes, registered services, contact IDs and certificate directory. Local owner only."},
		{Name: "sol.gateway.set", Effect: sol.EffectWrite, Input: set,
			Description: "Create or edit a paused Public Gateway route here. Use the opposite contact’s person ID for --peer and device ID for --device. Match the service name, domain, path prefix and mode at both ends. Repeat the domain in --confirm. Only the Linux edge takes --listen. Relay modes allow Nostr reads and writes at exactly the path. For nostr-private match --access-hash on both devices. The service must enforce its own login."},
		{Name: "sol.gateway.check", Effect: sol.EffectRead, Input: domain,
			Description: "Check this device’s route for one exact domain without changing it."},
		{Name: "sol.gateway.pause", Effect: sol.EffectWrite, Input: domain,
			Description: "Stop serving or granting access to this domain here. Keep its settings."},
		{Name: "sol.gateway.resume", Effect: sol.EffectDestructive, Input: domain,
			Description: "Enable this route here. Once both sides are enabled, anyone who can reach the edge can send requests to this service."},
		{Name: "sol.gateway.remove", Effect: sol.EffectDestructive, Input: domain,
			Description: "Revoke this device’s route and forget its settings. Remove the opposite route separately."},
	}
}

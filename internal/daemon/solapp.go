package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// SolAppID is the id of the built-in "sol" pseudo-app: the actions of Sol itself (appearance
// today) that agents reach through the same `sol do` and /agent/v1/actions as any app's. It has
// no process and no manifest file; the daemon lists and runs its actions directly, and the
// agent's scopes ("sol.*", "sol.theme.list") apply to them like to any other action.
const SolAppID = "sol"

func enumOf(vals []string) []json.RawMessage {
	var out []json.RawMessage
	for _, v := range vals {
		b, _ := json.Marshal(v)
		out = append(out, b)
	}
	return out
}

func solActions() ActionApp {
	props := map[string]*sol.Schema{}
	for k, vals := range ThemeSettingValues {
		s := &sol.Schema{Type: "string"}
		if vals != nil {
			s.Enum = enumOf(append([]string{}, vals...))
		}
		props[k] = s
	}
	name := func(names []string) *sol.Schema {
		return &sol.Schema{Type: "object", Required: []string{"name"}, Properties: map[string]*sol.Schema{
			"name": {Type: "string", Enum: enumOf(names)}}}
	}
	app := ActionApp{ID: SolAppID, Name: "Sol", Description: "Sol itself: my profile, appearance, transports, people's privacy, opening apps and installing them from channels", Actions: []sol.ActionSpec{
		{Name: "sol.profile.show", Description: "Show my profile: the name and picture my devices and contacts see", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}},
		{Name: "sol.profile.set", Description: "Change my name, on all my devices and for my contacts (an empty name shows the name I started with)",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"name"}, Properties: map[string]*sol.Schema{
				"name": {Type: "string"}}}},
		{Name: "sol.profile.avatar", Description: "Change my picture: a square JPEG, PNG or WebP of at most 64 KiB, as base64 data or the absolute path of a file on this computer. Anonymous contacts never see it",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{
				"data": {Type: "string"},
				"path": {Type: "string"}}}},
		{Name: "sol.profile.clear_avatar", Description: "Remove my picture (the letter shows again)",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object"}},
		{Name: "sol.transports.list", Description: "List the transports, whether each is on and how it is doing", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}, Columns: []string{"name", "enabled", "state", "detail"}},
		{Name: "sol.transports.enable", Description: "Turn a transport on (wg, direct, tor), now and after restarts", Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: name(KnownTransports)},
		// clearnet (tests, LAN experiments) can be turned off, never on from here.
		{Name: "sol.transports.disable", Description: "Turn a transport off; the last one stays on", Effect: sol.EffectWrite, Approval: sol.ApprovalAgents,
			Input: name(append(slices.Clone(KnownTransports), "clearnet"))},
		{Name: "sol.people.set", Description: "Make a contact anonymous (Tor only both ways; they only learn your onion) or a buddy (every transport), and show or hide your devices (names and which are online) from them; by default they see only you",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"person"}, Properties: map[string]*sol.Schema{
				"person":  {Type: "string"},
				"privacy": {Type: "string", Enum: enumOf([]string{"anonymous", "buddy"})},
				"devices": {Type: "string", Enum: enumOf([]string{"shown", "hidden"})}}}},
		{Name: "sol.inbox.dismiss", Description: "Remove a notice, or an approval already answered, from the Inbox on this device (an open approval is approved or denied instead)",
			Effect: sol.EffectWrite, Input: &sol.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*sol.Schema{"id": {Type: "string"}}}},
		{Name: "sol.inbox.clear", Description: "Remove every notice and answered approval from the Inbox on this device; open approvals, and approved ones whose result the asker has not collected yet, stay",
			Effect: sol.EffectWrite, Input: &sol.Schema{Type: "object"}},
		{Name: "sol.devices.list", Description: "List my devices: name, id, online, admin (holds the person key, can manage Sol), anchor, last seen",
			Effect: sol.EffectRead, Input: &sol.Schema{Type: "object"}, Columns: []string{"name", "id", "online", "admin", "anchor", "last_seen"}},
		{Name: "sol.solnet.status", Description: "Show this device's Solnet: routing (off, user, system), the SOCKS5 proxy, the shared services my devices reach over it, and every listed device with its address, .sol name and whether it is reachable",
			Effect: sol.EffectRead, Input: &sol.Schema{Type: "object"}},
		{Name: "sol.solnet.services", Description: "List the Solnet registrations of one of my paired devices by device ID", Effect: sol.EffectRead, Input: &sol.Schema{Type: "object", Required: []string{"device"}, Properties: map[string]*sol.Schema{"device": {Type: "string"}}}},
		{Name: "sol.solnet.share", Description: "Register or remove a private loopback service on one of my Solnet devices by ID. Remote changes require an admin device.", Effect: sol.EffectDestructive, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"device", "name", "port", "protocol", "operation"}, Properties: map[string]*sol.Schema{
			"device": {Type: "string"}, "name": {Type: "string"}, "port": {Type: "integer"}, "protocol": {Type: "string", Enum: enumOf([]string{"tcp", "http"})}, "operation": {Type: "string", Enum: enumOf([]string{"add", "remove"})}}}},
		{Name: "sol.solnet.set", Description: "Turn Solnet (my devices' private network) on or off on this device, set the port of its SOCKS5 proxy on 127.0.0.1 (0 turns the proxy off), and turn system routing on or off (an interface for only my /48 and a .sol resolver, so every program reaches my devices by name; it needs the OS's permission once). Turning it on exposes nothing new: my devices reach only the ports of my shared services (sol service)",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents,
			Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{
				"state":  {Type: "string", Enum: enumOf([]string{"on", "off"})},
				"proxy":  {Type: "integer"},
				"system": {Type: "string", Enum: enumOf([]string{"on", "off"})}}}},
		{Name: "sol.solnet.resolve", Description: "Look up a listed Solnet device by its host name, address, or device ID",
			Effect: sol.EffectRead, Input: &sol.Schema{Type: "object", Required: []string{"device"}, Properties: map[string]*sol.Schema{
				"device": {Type: "string"}}}},
		// Destructive: an admin device can add and remove devices and sign for me, so an agent
		// needs the person's approval to make one.
		{Name: "sol.devices.set", Description: "Change one of my devices (by name or id): rename it, make it an anchor (on|off), or make it an admin that can manage Sol (on|off; it gets the person key over an end-to-end encrypted session, so it must be online). Run on an admin device",
			Effect: sol.EffectDestructive, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"device"}, Properties: map[string]*sol.Schema{
				"device": {Type: "string"},
				"name":   {Type: "string"},
				"anchor": {Type: "string", Enum: enumOf([]string{"on", "off"})},
				"admin":  {Type: "string", Enum: enumOf([]string{"on", "off"})}}}},
		{Name: "sol.theme.list", Description: "List the themes, the active one and the appearance settings", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}, Columns: []string{"name", "title", "author", "builtin"}},
		{Name: "sol.theme.set", Description: "Make a theme the active one on every app and device", Effect: sol.EffectWrite,
			Input: &sol.Schema{Type: "object", Required: []string{"name"}, Properties: map[string]*sol.Schema{"name": {Type: "string"}}}},
		{Name: "sol.theme.settings", Description: "Show or change appearance settings (an empty value resets one; no arguments shows them)", Effect: sol.EffectWrite,
			Input: &sol.Schema{Type: "object", Properties: props}},
		{Name: "sol.apps.open", Description: "Open an app's UI in this computer's browser (an Android app connected to Sol opens from Sol's Apps grid on the phone)",
			Effect: sol.EffectWrite, Input: &sol.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*sol.Schema{"id": {Type: "string"}}}},
		{Name: "sol.apps.follow", Description: "Follow an app channel (a sol://channel?k=...&o=... link) on all my devices: its releases arrive as they are published, and its apps can be installed",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"link"}, Properties: map[string]*sol.Schema{"link": {Type: "string"}}}},
		{Name: "sol.apps.unfollow", Description: "Stop following an app channel on all my devices (apps installed from it stay)",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"channel"}, Properties: map[string]*sol.Schema{"channel": {Type: "string"}}}},
		{Name: "sol.apps.update-hosted", Description: "Request one exact verified native app upgrade on your paired host", Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"id", "device", "channel", "seq", "from", "to"}, Properties: map[string]*sol.Schema{"id": {Type: "string"}, "device": {Type: "string"}, "channel": {Type: "string"}, "seq": {Type: "string"}, "from": {Type: "string"}, "to": {Type: "string"}, "digest": {Type: "string"}}}},
		{Name: "sol.apps.hosted", Description: "List installed apps available to open on one of your other devices", Effect: sol.EffectRead, Input: &sol.Schema{Type: "object", Required: []string{"device"}, Properties: map[string]*sol.Schema{"device": {Type: "string"}}}},
		{Name: "sol.apps.host", Description: "Read a paired app host’s running Sol version and followed-channel count", Effect: sol.EffectRead, Input: &sol.Schema{Type: "object", Required: []string{"device"}, Properties: map[string]*sol.Schema{"device": {Type: "string"}}}},
		{Name: "sol.apps.channels", Description: "List the app channels I follow, their apps and how this device gets their releases", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}, Columns: []string{"channel", "apps", "stream"}},
		{Name: "sol.apps.available", Description: "List the apps of the channels I follow: the latest release of each, and the version installed here", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}, Columns: []string{"id", "version", "installed", "installable", "channel"}},
		{Name: "sol.apps.install", Description: "Install an app from a followed channel (channel: which one, when several offer it); its channel key is pinned for updates (optional seq pins an exact reviewed release and requires channel)",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*sol.Schema{
				"id": {Type: "string"}, "channel": {Type: "string"}, "seq": {Type: "string"}}}},
		{Name: "sol.apps.updates", Description: "List the apps installed from channels that have a newer release", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}, Columns: []string{"id", "installed", "version", "policy"}},
		{Name: "sol.apps.update", Description: "Update an app installed from a channel to its newest release (the version it replaces is kept for rollback). One that asks for more access than the installed version waits in the Inbox, unless accept_access is true (optional seq pins an exact reviewed release and requires channel)",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*sol.Schema{
				"id": {Type: "string"}, "channel": {Type: "string"}, "seq": {Type: "string"}, "accept_access": {Type: "boolean"}}}},
		{Name: "sol.apps.auto", Description: "Set how an app's updates are applied: auto (installed as they arrive), ask (an Inbox item to approve) or off",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"id", "policy"}, Properties: map[string]*sol.Schema{
				"id": {Type: "string"}, "policy": {Type: "string", Enum: enumOf([]string{PolicyAuto, PolicyAsk, PolicyOff})}}}},
		{Name: "sol.apps.rollback", Description: "Put back the version of an app its last update replaced",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*sol.Schema{"id": {Type: "string"}}}},
		{Name: "sol.onions.list", Description: "List the public onion services: local ports anyone with the .onion address can reach", Effect: sol.EffectRead,
			Input: &sol.Schema{Type: "object"}, Columns: []string{"name", "port", "onion_port", "address"}},
		{Name: "sol.onions.host", Description: "Publish a local port as a public Tor onion service (anyone with the address can connect; the service must do its own login). Tor must be on.",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"name", "port"}, Properties: map[string]*sol.Schema{
				"name":       {Type: "string"},
				"port":       {Type: "integer"},
				"onion_port": {Type: "integer"}}}},
		{Name: "sol.onions.remove", Description: "Stop a public onion service and delete its key: its .onion address is gone for good",
			Effect: sol.EffectDestructive, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Required: []string{"name"}, Properties: map[string]*sol.Schema{"name": {Type: "string"}}}},
		{Name: "sol.notifications", Description: "Show or set desktop notifications for Inbox items on this device (desktop: on|off; no arguments shows the state)", Effect: sol.EffectWrite,
			Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{"desktop": {Type: "string", Enum: enumOf([]string{"on", "off"})}}}},
		{Name: "sol.nearby", Description: "Show or set LAN discovery: private beacons that let my devices and my buddies' devices on the same network find each other without the internet (state: on|off), and on Android Wi-Fi Direct, which links two phones with no network at all (wifi_direct: on|off; Android asks for the Nearby devices permission), and on Android Bluetooth LE, which finds nearby devices with Wi-Fi off and carries small syncs when no network link can be made (ble: on|off; Android asks for the Bluetooth permissions); no arguments shows all three",
			Effect: sol.EffectWrite, Approval: sol.ApprovalAgents, Input: &sol.Schema{Type: "object", Properties: map[string]*sol.Schema{
				"state":       {Type: "string", Enum: enumOf([]string{"on", "off"})},
				"wifi_direct": {Type: "string", Enum: enumOf([]string{"on", "off"})},
				"ble":         {Type: "string", Enum: enumOf([]string{"on", "off"})}}}},
	}}
	app.Actions = append(app.Actions, exitActions()...)
	app.Actions = append(app.Actions, gatewayActions()...)
	app.Actions = append(app.Actions, consoleActions()...)
	return app
}

// solSpec is the app API lookup. A local-only action has no delegated spec.
func solSpec(action string) (sol.ActionSpec, bool) {
	if localHostingAction(action) {
		return sol.ActionSpec{}, false
	}
	for _, s := range solActions().Actions {
		if s.Name == action {
			return s, true
		}
	}
	return sol.ActionSpec{}, false
}

// callSol runs a built-in action. handled is false when the action is not Sol's own.
func (d *Daemon) callSol(ctx context.Context, c sol.ActionCall) (out json.RawMessage, handled bool, err error) {
	if !strings.HasPrefix(c.Action, SolAppID+".") {
		return nil, false, nil
	}
	if c.Person != "" && c.Person != d.PersonID() {
		return nil, true, sol.Errorf("bad_request", "sol actions run on this device only")
	}
	var spec *sol.ActionSpec
	for _, s := range solActions().Actions {
		if s.Name == c.Action {
			spec = &s
		}
	}
	if spec == nil {
		return nil, true, sol.Errorf("not_found", "no action "+c.Action)
	}
	if err := spec.Input.Validate(c.Args); err != nil {
		return nil, true, err
	}
	// Every built-in action takes flat scalar arguments (the schema checked them above).
	var raw map[string]any
	if len(c.Args) > 0 {
		if err := json.Unmarshal(c.Args, &raw); err != nil {
			return nil, true, sol.Errorf("bad_request", "args are not a JSON object")
		}
	}
	if localHostingAction(c.Action) && len(c.Args) > 0 {
		// The schema has already checked the object. Count each raw field too
		// so that a repeated access or confirmation can never override another.
		dec := json.NewDecoder(bytes.NewReader(c.Args))
		_, _ = dec.Token()
		fields := 0
		for dec.More() {
			_, _ = dec.Token()
			var discard json.RawMessage
			if dec.Decode(&discard) != nil {
				return nil, true, sol.Errorf("bad_request", "invalid hosting argument")
			}
			fields++
		}
		if fields != len(raw) {
			return nil, true, sol.Errorf("bad_request", "duplicate hosting argument")
		}
	}
	args := map[string]string{}
	for k, v := range raw {
		switch v := v.(type) {
		case string:
			args[k] = v
		case float64, bool:
			args[k] = fmt.Sprint(v)
		default:
			return nil, true, sol.Errorf("bad_request", "argument "+k+" must be a string, number or boolean")
		}
	}
	var res any
	switch c.Action {
	case "sol.profile.show":
		res = d.Me()
	case "sol.profile.set":
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_set": map[string]string{"name": strings.TrimSpace(args["name"])}}
		} else if res, err = d.SetName(ctx, args["name"]); err != nil {
			return nil, true, err
		}
	case "sol.profile.avatar":
		if c.DryRun && args["path"] != "" {
			// Agents and apps may dry-run without approval, so it must not open the file: the
			// answer would tell them what is on this computer.
			res = map[string]any{"dry_run": true, "would_set": map[string]any{"avatar_from": args["path"]}}
			break
		}
		b, err := avatarArg(args)
		if err != nil {
			return nil, true, err
		}
		if _, err := identity.AvatarType(b); err != nil {
			return nil, true, sol.Errorf("bad_request", strings.TrimPrefix(err.Error(), "identity: invalid object: "))
		}
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_set": map[string]any{"avatar": identity.AvatarHash(b), "size": len(b)}}
		} else if res, err = d.SetAvatar(ctx, b); err != nil {
			return nil, true, err
		}
	case "sol.profile.clear_avatar":
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_clear": "avatar"}
		} else if res, err = d.ClearAvatar(ctx); err != nil {
			return nil, true, err
		}
	case "sol.theme.list":
		res = d.Themes()
	case "sol.theme.set":
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_set": args["name"]}
		} else if err := d.SetTheme(args["name"]); err != nil {
			return nil, true, err
		} else {
			res = map[string]string{"active": args["name"]}
		}
	case "sol.transports.list":
		res = d.Transports()
	case "sol.transports.enable", "sol.transports.disable":
		on := c.Action == "sol.transports.enable"
		if c.DryRun {
			res = map[string]any{"dry_run": true, "name": args["name"], "enabled": on}
		} else if res, err = d.SetTransport(args["name"], on); err != nil {
			return nil, true, err
		}
	case "sol.people.set":
		id := d.resolvePerson(args["person"])
		privacy, devices := args["privacy"], args["devices"]
		if privacy == "" && devices == "" {
			return nil, true, sol.Errorf("bad_request", "nothing to change: give privacy (anonymous, buddy) or devices (shown, hidden)")
		}
		anon, show := privacy == "anonymous", devices == "shown"
		switch {
		case c.DryRun:
			out := map[string]any{"dry_run": true, "person": id}
			if privacy != "" {
				out["anonymous"] = anon
				if anon {
					out["warning"] = AnonymousWarning
				}
			}
			if devices != "" {
				out["show_devices"] = show
				if show {
					out["note"] = ShowDevicesNote
				}
			}
			res = out
		default:
			var p PersonInfo
			var err error
			if privacy != "" {
				if p, err = d.SetAnonymous(id, anon); err != nil {
					return nil, true, err
				}
			}
			if devices != "" {
				if p, err = d.SetShowDevices(id, show); err != nil {
					return nil, true, err
				}
			}
			res = p
		}
	case "sol.inbox.dismiss":
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_dismiss": args["id"]}
		} else if err := d.dismissInbox(args["id"]); err != nil {
			return nil, true, err
		} else {
			res = map[string]string{"dismissed": args["id"]}
		}
	case "sol.inbox.clear":
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_clear": "every notice and answered approval"}
		} else if res, err = d.clearInbox(); err != nil {
			return nil, true, err
		}
	case "sol.devices.list":
		res = d.Devices()
	case "sol.console.overview", "sol.console.node", "sol.console.status", "sol.console.set", "sol.console.check", "sol.console.pause", "sol.console.resume", "sol.console.remove", "sol.console.rotate":
		for k := range args {
			if spec.Input.Properties[k] == nil {
				return nil, true, sol.Errorf("bad_request", "unknown hosting option")
			}
		}
		if c.Action == "sol.console.overview" {
			// Snapshot each component independently. Never hold the two route locks together.
			hosting, e := d.consoleAction("status", nil, c.DryRun)
			if e != nil {
				return nil, true, e
			}
			gateway, e := d.GatewayAction(ctx, "status", GatewayRoute{}, c.DryRun)
			snapshot := map[string]any{"hosting": hosting, "gateway": gateway, "onions": d.onions.List(), "tunnels": d.ports.Tunnels()}
			if e != nil {
				snapshot["gateway_error"] = e.Error()
			}
			res = snapshot
		} else if c.Action == "sol.console.node" {
			res, err = d.operateNode(ctx, args, c.DryRun)
		} else {
			res, err = d.consoleAction(strings.TrimPrefix(c.Action, "sol.console."), args, c.DryRun)
		}
		if err != nil {
			return nil, true, err
		}
	case "sol.gateway.status", "sol.gateway.set", "sol.gateway.resume", "sol.gateway.pause", "sol.gateway.remove", "sol.gateway.check":
		// The general schema allows extensions. Never silently drop an
		// unknown restriction from a public service grant.
		for key := range args {
			if spec.Input.Properties[key] == nil {
				return nil, true, sol.Errorf("bad_request", "unknown Public Gateway option")
			}
		}
		route := GatewayRoute{
			Role: args["role"], Domain: args["domain"], Person: args["peer"],
			Device: args["device"], Service: args["service"], Prefix: args["prefix"],
			AccessHash: args["access_hash"], Mode: args["mode"], Listen: args["listen"], Confirm: args["confirm"],
		}
		if res, err = d.GatewayAction(ctx, strings.TrimPrefix(c.Action, gatewayPrefix), route, c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.solnet.status":
		res = d.solnetStatus()
	case "sol.solnet.services":
		res = d.readDirectory(ctx, args["device"])
	case "sol.solnet.share":
		port, _ := strconv.Atoi(args["port"])
		change := serviceChange{args["device"], args["name"], port, args["protocol"], args["operation"]}
		if err := d.changeService(ctx, change, c.DryRun); err != nil {
			return nil, true, err
		}
		res = map[string]any{"dry_run": c.DryRun, "change": change}
	case "sol.solnet.exit":
		if res, err = d.changeExit(ctx, args, c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.solnet.set":
		var on *bool
		var proxy *int
		if v, ok := args["state"]; ok {
			b := v == "on"
			on = &b
		}
		if v, ok := args["proxy"]; ok {
			n, perr := strconv.Atoi(v)
			if perr != nil {
				return nil, true, sol.Errorf("bad_request", "proxy must be a port number")
			}
			proxy = &n
		}
		var system *bool
		if v, ok := args["system"]; ok {
			b := v == "on"
			system = &b
		}
		if res, err = d.setSolnet(on, proxy, system, c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.solnet.resolve":
		if res, err = d.resolveSolnet(args["device"]); err != nil {
			return nil, true, err
		}
	case "sol.devices.set":
		id := args["device"]
		var named []string
		for _, dv := range d.Devices() {
			if strings.EqualFold(dv.Name, args["device"]) {
				named = append(named, dv.ID)
			}
		}
		switch {
		case len(named) == 1:
			id = named[0]
		case len(named) > 1: // never guess which one gets the person key
			return nil, true, sol.Errorf("bad_request", "several devices are called "+args["device"]+"; pass one of their IDs: "+strings.Join(named, ", "))
		}
		var p DevicePatch
		if v, ok := args["name"]; ok {
			p.Name = &v
		}
		onOff := func(k string) *bool {
			if v, ok := args[k]; ok {
				b := v == "on"
				return &b
			}
			return nil
		}
		p.Anchor, p.Admin = onOff("anchor"), onOff("admin")
		if c.DryRun {
			res = map[string]any{"dry_run": true, "device": id, "would_set": p}
		} else if res, err = d.UpdateDevice(ctx, id, p); err != nil {
			return nil, true, err
		}
	case "sol.apps.open":
		if res, err = d.openAppAction(args["id"], c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.apps.follow":
		if res, err = d.chans.Follow(args["link"], c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.apps.unfollow":
		if res, err = d.chans.Unfollow(args["channel"], c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.apps.update-hosted":
		seq, e := strconv.ParseUint(args["seq"], 10, 64)
		if e != nil || !sol.ValidAppID(args["id"]) || args["id"] == "sol" || seq == 0 || args["device"] == "" || args["to"] == "" || args["from"] == "" || args["channel"] == "" {
			return nil, true, sol.Errorf("bad_request", "choose the exact hosted app offer")
		}
		choice := pairedAppChoice{Digest: args["digest"], App: args["id"], Update: true, Seq: seq, Target: args["device"], From: args["from"], To: args["to"], Channel: args["channel"]}
		if c.DryRun {
			rows, e := d.queryPairedApps(ctx, choice.Target, nil, true)
			if e != nil {
				return nil, true, e
			}
			for _, row := range rows.([]hostedApp) {
				if row.ID == choice.App && row.Offer != nil && *row.Offer == choice {
					res = map[string]any{"dry_run": true, "would_update": choice}
				}
			}
			if res == nil {
				return nil, true, sol.Errorf("conflict", "no matching authorized hosted app offer")
			}
		} else if res, err = d.pairedApps(ctx, choice.Target, &choice); err != nil {
			return nil, true, err
		}
	case "sol.apps.hosted":
		if res, err = d.queryPairedApps(ctx, args["device"], nil, true); err != nil {
			return nil, true, err
		}
	case "sol.apps.host":
		if res, err = d.pairedApps(ctx, args["device"], &pairedAppChoice{Status: true}); err != nil {
			return nil, true, err
		}
	case "sol.apps.channels":
		res = d.chans.Channels()
	case "sol.apps.available":
		res = d.chans.Available()
	case "sol.apps.install":
		seq, err := reviewedSeq(args)
		if err != nil {
			return nil, true, err
		}
		if res, err = d.chans.installExpected(ctx, args["id"], args["channel"], seq, c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.apps.updates":
		res = d.chans.Updates()
	case "sol.apps.update":
		seq, err := reviewedSeq(args)
		if err != nil {
			return nil, true, err
		}
		if res, err = d.chans.updateExpected(ctx, args["id"], args["channel"], seq, c.DryRun, args["accept_access"] == "true"); err != nil {
			return nil, true, err
		}
	case "sol.apps.auto":
		if res, err = d.chans.SetPolicy(args["id"], args["policy"], c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.apps.rollback":
		if res, err = d.chans.Rollback(args["id"], c.DryRun); err != nil {
			return nil, true, err
		}
	case "sol.onions.list":
		res = d.onions.List()
	case "sol.onions.host":
		port, _ := strconv.Atoi(args["port"])
		oport, _ := strconv.Atoi(args["onion_port"])
		ps := PublicService{Name: args["name"], Port: port, OnionPort: oport}
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_host": ps, "warning": PublicOnionWarning}
		} else if res, err = d.onions.Add(ps); err != nil {
			return nil, true, err
		}
	case "sol.onions.remove":
		if c.DryRun {
			res = map[string]any{"dry_run": true, "would_remove": args["name"], "warning": "its .onion address is gone for good"}
		} else if err := d.onions.Remove(args["name"]); err != nil {
			return nil, true, err
		} else {
			res = map[string]string{"removed": args["name"]}
		}
	case "sol.notifications":
		switch {
		case args["desktop"] == "":
			res = d.Notifications()
		case c.DryRun:
			res = map[string]any{"dry_run": true, "would_set": args["desktop"]}
		default:
			if res, err = d.SetNotifications(args["desktop"] == "on"); err != nil {
				return nil, true, err
			}
		}
	case "sol.nearby":
		switch {
		case args["state"] == "" && args["wifi_direct"] == "" && args["ble"] == "":
			res = d.Nearby()
		case args["wifi_direct"] != "" && !AndroidShell():
			return nil, true, errNoWifiDirect()
		case args["ble"] != "" && !AndroidShell():
			return nil, true, errNoBLE()
		case c.DryRun:
			m := map[string]any{"dry_run": true, "would_set": args["state"]}
			if args["wifi_direct"] != "" {
				m["would_set_wifi_direct"] = args["wifi_direct"]
			}
			if args["ble"] != "" {
				m["would_set_ble"] = args["ble"]
			}
			res = m
		default:
			if args["state"] != "" {
				if res, err = d.SetNearby(args["state"] == "on"); err != nil {
					return nil, true, err
				}
			}
			if args["wifi_direct"] != "" {
				if res, err = d.SetWifiDirect(args["wifi_direct"] == "on"); err != nil {
					return nil, true, err
				}
			}
			if args["ble"] != "" {
				if res, err = d.SetBLE(args["ble"] == "on"); err != nil {
					return nil, true, err
				}
			}
		}
	case "sol.theme.settings":
		switch {
		case len(args) == 0:
			res = d.themeSettings()
		case c.DryRun:
			res = map[string]any{"dry_run": true, "would_set": args}
		default:
			cur, err := d.UpdateThemeSettings(args)
			if err != nil {
				return nil, true, err
			}
			res = cur
		}
	}
	b, err := json.Marshal(res)
	return b, true, err
}

// openAppAction is sol.apps.open: an app with a UI opens in the default browser of this
// computer (what `sol open <app>` does). The daemon has no channel to the Android shell, so on
// Android, and for an external app (a native program, M5), it answers not_implemented and says
// where the app opens instead: the shell's Apps grid launches a connected Android app itself.
func (d *Daemon) openAppAction(id string, dry bool) (any, error) {
	var app *AppInfo
	for _, a := range d.Apps() {
		if strings.EqualFold(a.ID, id) || strings.EqualFold(a.Name, id) {
			app = &a
			break
		}
	}
	switch {
	case app == nil:
		return nil, sol.Errorf("not_found", "no app "+id)
	case app.External && app.Package != "":
		return nil, sol.Errorf("not_implemented", app.Name+" is an Android app: open it from Sol's Apps grid on the phone it is connected on")
	case app.External:
		return nil, sol.Errorf("not_implemented", app.Name+" runs outside Sol and has no UI Sol can open")
	case app.URL == "":
		return nil, sol.Errorf("bad_request", app.Name+" has no UI to open")
	case isAndroid():
		return nil, sol.Errorf("not_implemented", "on Android, open "+app.Name+" from Sol's Apps grid")
	case dry:
		return map[string]any{"dry_run": true, "id": app.ID, "url": app.URL}, nil
	}
	return map[string]any{"id": app.ID, "url": app.URL, "opened": openURL(app.URL)}, nil
}

// reviewedSeq reads the optional seq that pins the exact release a person reviewed (0: the newest).
func reviewedSeq(args map[string]string) (uint64, error) {
	if args["seq"] == "" {
		return 0, nil
	}
	seq, err := strconv.ParseUint(args["seq"], 10, 64)
	if err != nil || seq == 0 || args["channel"] == "" {
		return 0, sol.Errorf("bad_request", "a reviewed release needs its channel and positive sequence number")
	}
	return seq, nil
}

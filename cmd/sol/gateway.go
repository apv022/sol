package main

import (
	"fmt"
	"os"

	"github.com/apv022/sol/internal/cli"
)

const gatewayUsage = `Sol Public Gateway

  sol gateway credential --output NEW_DIRECTORY [--json]  (offline, prints digest and path only)
  sol gateway status [--json]
  sol gateway set --role origin|edge --domain DOMAIN --confirm DOMAIN
      --peer PERSON_ID --device DEVICE_ID --service NAME --prefix / --mode read|full|nostr-public|nostr-private
      [--listen :443] [--access-hash SHA256_HEX]
  sol gateway check|pause|resume|remove --domain DOMAIN

Start Sol separately on the home computer and Linux gateway. Pair as contacts,
never as another device on your own identity. Run sol gateway status
on each for the IDs. At home, run sol service add NAME PORT --http.
Do not share the raw port with the gateway. Set the same domain, service, prefix
and mode on each side, naming the opposite contact and device. Only the edge
requires --listen. Install fullchain.pem and privkey.pem in its certificate
directory under DOMAIN. Protect the key with mode 0600.
Manage public DNS and firewall rules separately.

Review the paused routes, then resume and check both sides. Anyone reaching the
gateway can request the allowed paths. Read mode permits GET, HEAD and Git
fetch. Full mode permits writes. The gateway can see the traffic it terminates.
Keep authentication enabled on the service.
Nostr modes enable WebSockets for reads AND writes only on the exact path.
Public allows strangers. Private requires the same SHA-256 digest of a random
64-hex X-Sol-Access token on each side. Never put the token on the command line.
Relay authorization remains separate. Ordinary HTTP routes reject upgrades.
Pause before editing. Remove the origin grant to revoke access at the source.

Except for offline credential generation, local owner commands use sol do sol.gateway.<action> and accept --dir DIR,
--json and --dry-run. Run sol gateway set --help for the daemon's schema.`

func gatewayCmd(args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(gatewayUsage)
		return cli.ExitOK
	}
	switch args[0] {
	case "credential":
		return credentialCmd(args[1:], os.Stdout, os.Stderr)
	case "status", "set", "check", "pause", "resume", "remove":
		return doCmd(append([]string{"sol.gateway." + args[0]}, args[1:]...))
	}
	fmt.Fprintln(os.Stderr, gatewayUsage)
	return cli.ExitUsage
}

func consoleCmd(args []string) int {
	const usage = `sol console overview [--json]     local services, nodes, gateway, overlays, raw onions and tunnels
sol console status | check --id NAME
sol console set --id NAME --network onion|i2p --service WEB --prefix / --mode read|full|nostr --access private|public --confirm NAME [--address HOST] [--limit 8] [--rate 60]
sol console resume|rotate|remove --id NAME --confirm NAME
sol console pause --id NAME
sol console node --app APP --operation status|health|start|stop --confirm APP

Register with sol service add WEB PORT --http. Save a paused route first.
Inspect status for router instructions. Pin its exact hostname with set before
resume. Private requires X-Sol-Access from token_file. Rotate while paused.
Public allows strangers. Keep application authentication enabled. Read allows
Git fetch. Full permits writes. Nostr allows relay reads and writes on one exact path. Limit counts connections, rate requests/minute.
Listening only confirms a local Unix socket. Check tests local TCP reachability.
For HTTPS via an independent edge run sol gateway --help and sol gateway status.
Local owner only. Supports --dir DIR, --json, --dry-run and set --help.`
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return cli.ExitOK
	}
	switch args[0] {
	case "overview", "node", "status", "check", "set", "resume", "pause", "rotate", "remove":
		return doCmd(append([]string{"sol.console." + args[0]}, args[1:]...))
	}
	fmt.Fprintln(os.Stderr, usage)
	return cli.ExitUsage
}

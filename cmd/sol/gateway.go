package main

import (
	"fmt"
	"os"

	"github.com/apv022/sol/internal/cli"
)

const gatewayUsage = `Sol Public Gateway

  sol gateway status [--json]
  sol gateway set --role origin|edge --domain DOMAIN --confirm DOMAIN
      --peer PERSON_ID --device DEVICE_ID --service NAME --prefix / --mode read|full
      [--listen :443]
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
Pause before editing. Remove the origin grant to revoke access at the source.

These local owner commands use sol do sol.gateway.<action> and accept --dir DIR,
--json and --dry-run. Run sol gateway set --help for the daemon's schema.`

func gatewayCmd(args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(gatewayUsage)
		return cli.ExitOK
	}
	switch args[0] {
	case "status", "set", "check", "pause", "resume", "remove":
		return doCmd(append([]string{"sol.gateway." + args[0]}, args[1:]...))
	}
	fmt.Fprintln(os.Stderr, gatewayUsage)
	return cli.ExitUsage
}

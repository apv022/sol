# Sol Console from the terminal

Use the owner account on each machine running Sol. Start with `sol console overview --json`.
Use `--dir DIR` to select its profile. The snapshot includes local registrations,
operator hints, overlay routes, the gateway, direct public Tor ports and tunnels.
Inspect `hosting.issue` and `gateway_error` before treating an empty section as
zero configured routes. Status never proves that a public client can reach a site.

## Action reference

Except for log output, each command accepts `--json` for the success result. Check the exit status
before consuming stdout. Use `--help` on a group for offline instructions.
With the daemon running, `sol console`, `sol gateway` and `sol onion` actions
(except offline credential generation) also accept `--dry-run` and generated action `--help`. These use the
`sol.console.*`, `sol.gateway.*` and `sol.onions.*` actions respectively.
Service and tunnel commands use the same authenticated local admin APIs as
the UI. They apply immediately and reject unsupported flags.

| Console operation | Command |
| --- | --- |
| Overview | `sol console overview` |
| Inspect services and contact IDs | `sol service list`, `sol people --json` (inspect `shares_with_me` and `i_share`) |
| Register a loopback port | `sol service add NAME PORT [--http] [--with PERSON ...]` |
| Change target, protocol or contact list | `sol service edit NAME [--port PORT] [--http=true\|false] [--with PERSON ...]` |
| Revoke all contact grants | `sol service edit NAME --clear-people` |
| Deregister | `sol service remove NAME` |
| Reach a contact's service locally | `sol tunnel open PERSON SERVICE [--port PORT]` |
| Inspect and close local listeners | `sol tunnel list`, `sol tunnel close ID` |
| Discover and control SDK nodes | `sol console status`, `sol console node --app APP --operation status\|health\|start\|stop --confirm APP` |
| Inspect overlays and router settings | `sol console status` |
| Stage or edit a paused overlay | `sol console set --id ID --confirm ID --network onion\|i2p --service NAME --prefix PATH --mode read\|full\|nostr --access private\|public [--address HOST] [--limit N] [--rate N]` |
| Check local service or disconnect | `sol console check\|pause --id ID` |
| Enable, rotate a paused credential or revoke | `sol console resume\|rotate\|remove --id ID --confirm ID` |
| Generate a private relay credential offline | `sol gateway credential --output NEW_DIRECTORY [--json]` |
| Inspect HTTPS grants, peers and certificate path | `sol gateway status` |
| Stage or edit each paused HTTPS grant | `sol gateway set --role origin\|edge --domain HOST --confirm HOST --peer PERSON_ID --device DEVICE_ID --service NAME --prefix PATH --mode read\|full\|nostr-public\|nostr-private [--listen :443] [--access-hash SHA256_HEX]` |
| Check, enable, pause or revoke a grant | `sol gateway check\|resume\|pause\|remove --domain HOST` |
| Inspect direct public Tor ports | `sol onion list` |
| Publish a raw port to anyone with the address | `sol onion host --name NAME --port PORT [--onion-port N]` |
| Permanently destroy the direct onion address | `sol onion remove --name NAME` |

The node manifest owns its port, identity and volume names, capacity and
app-reported limits. Neither surface edits them. Sol cannot restart an
unmanaged external process or retrieve its private logs. The app handles
its own updates and domain policy. Console's request history covers scoped
overlay routes. The gateway reports current state and activity. Copy and
Open use the returned listener address or the configured domain, port and
path. No action silently changes the public DNS record or router.

## Credentials and logs

Run `sol gateway credential --output "$HOME/relay-private" --json` in a trusted,
unsynced location. This works without a daemon. It creates a fresh 0700 directory
and a 0600 file named `access`. The two output fields are `token_file` and
`access_hash`. Pass the bare 64-character hex digest to `--access-hash` on each
grant. The UI may display it with a `sha256:` label. Clients send the private
file contents as the `X-Sol-Access` header over the protected connection.
Keep that file and header out of terminals, command lines and logs. To rotate,
pause both grants, generate in a new directory, set the matching new digest
on each side, deliver the replacement securely and resume after review.

Use `sol console status --json` for recent local overlay request times and
status codes in each route's `events`. Inspect `sol gateway status --json`
for grant state and active connections. For a daemon started with `sol start`,
read `sol logs -n 40` or follow with `sol logs -f`. Foreground `sol run`
prints to its terminal. Treat logs as private.

## Paired device services

When the UI offers **Turn on Solnet and share**, the corresponding explicit
local step before registration is `sol do sol.solnet.set --state on --json`.
Review existing registrations first because they become reachable from
your devices. A service registration by itself does not enable Solnet.
Inspect your own devices with `sol do sol.devices.list --json` and
`sol do sol.solnet.status --json`. From a current admin device, use a paired
device ID and inspect the exact registration before removal.

```sh
sol do sol.solnet.services --device "$DEVICE" --json
sol do sol.solnet.share --device "$DEVICE" --operation add --name demo --protocol http --port 8080 --dry-run --json
sol do sol.solnet.share --device "$DEVICE" --operation remove --name demo --protocol http --port 8080 --dry-run --json
```

Remove `--dry-run` only for the selected change. No contact, node lifecycle
or public grant is created by a registration. Edit contact access locally.

## Safe sequence

1. Register a service on its host. On edit, type the exact existing service
   name. Omitted fields stay unchanged. The CLI reads the current record and
   includes it as an edit precondition. Review the list again on conflict.
   Each repeated `--with` supplies one contact ID or petname. Together they
   replace the whole contact list. Removing contacts leaves paired-device
   access and independent publication grants separate. Check those grants
   before retargeting. Existing connections may be interrupted.
2. For a private tunnel, use the *other* contact's machine to open it.
   Test the returned loopback address with the service's usual login.
   Inspect tunnel state and close by ID. Service add/edit return the complete
   service in JSON, removal returns `removed`, and tunnel close returns `closed`.
3. For [managed hosting](CONSOLE.md), start paused. Configure the router
   separately and pin the exact address before resuming an overlay. Protect
   the private token file. For HTTPS, use matching grants on two independent
   contacts. Supply the listen address only at the Linux edge. Authenticate
   at the application too. Revoke at the origin before decommissioning an edge.
4. [Relay modes](CONSOLE_RELAYS.md) allow reads and writes on an exact path.
   Private HTTPS relay grants use the same access digest on both sides. Never
   put the access token in argv. Direct public Tor ports bypass these controls.
   [Node declarations](CONSOLE_NODES.md) grant no automatic publication.

## Reproduce with temporary profiles

Run from the repository root with a fresh build. The first drill uses two
loopback daemons and two marker HTTP servers. It tests real contact access,
retargeting, persistence, revocation and cleanup. It checks direct Tor commands
by dry run and Tor-off rejection only. The other drills exercise owner-only node
actions, local router clients, paired HTTPS and relays respectively.

```sh
make build
python3 -B test/console/parity.py ./bin/sol
python3 -B test/console/cli.py ./bin/sol
python3 -B test/gateway/cli.py ./bin/sol
sh test/console/relay.sh --nip11 ./bin/sol
```

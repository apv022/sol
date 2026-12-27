# Hosting on your own computer

Open **Console** in the sidebar or phone tab bar on the host as the local
owner. Run `sol console overview --json` for the same snapshot and see
the [CLI reference](CONSOLE_CLI.md) for every control. Hosting is a role of this device. A laptop can still
be a personal client. Neither storage size nor installing an app makes it a node.

| Intent | Decision | Who gets access |
| --- | --- | --- |
| Private Share | In an app or People, grant access to an object. In Console → Services, share a port. | The selected Sol identity, over authenticated private transport. |
| Host | Register a dedicated HTTP endpoint and enable each reviewed route independently. | The route's audience, subject to the app's own authorization. |
| Publish | In a supporting app, review the exact event, signing identity, audience, relays and media source. | A relay may retain and redistribute the event. This is unavailable in Console. |

An address anyone can open is distinct from announcing content. Creating a
route does not send an event. Never include private links, contact lists,
Sol IDs or credentials in a public event. Private relays alone do not encrypt
content end to end. See [decisions and interoperability](CONSOLE_DECISIONS.md).

## Find a service or route

**Overview** shows this device only. Select a route to jump to its controls.
Ready and listening describe local state. Refresh to sample connection
counts. Verify reachability from a separate client. Service and grant
changes arrive through Sol events. The screen never polls an app for health
or sends a probe just because the dashboard is open.

- **Services** lists device and contact access and your local tunnels.
  Choose **Edit** to review and confirm a new port, protocol or recipient
  list. If the original registration has changed, reopen it. A changed
  registration can revoke route bindings. Review or recreate grants before
  enabling them again. Keep personal files and contact sharing in their apps.
- **Nodes** offers status, health and start/stop only for apps declaring
  those operations. Check status before trying to start or stop a node.
- **Gateway** separates the service host's grant from the VM's public
  HTTPS or WebSocket listener. Open setup for certificate and DNS steps.
- **Tor & I2P** manages scoped router handoffs, including rate limits and
  recent request times and response codes. A direct public Tor port is a
  separate choice that bypasses all managed route rules.

Existing links to `#/sharing`, `#/services`, `#/settings/hosting` and
`#/settings/gateway` open Services, Services, Overview and Gateway
respectively. No profile migration is required. Returning to the previous
Console build restores the prior navigation. Revoke any unwanted grants
before rolling back because navigation changes do not turn off listeners.

## Prepare the service

Use a dedicated non-admin service account, listener, data directory and
identity. A container can expose one HTTP listener on host loopback.
The service must enforce login, authorization, safe HTTP methods and CSRF
itself, including for requests arriving from localhost. Do not select
personal dashboards, forward proxies or internal control sockets. Check
redirects, HTML, error messages and absolute links under each external Host.
A shared backend may link identities across networks. For stronger isolation
use separate backends, accounts, storage, application secrets and profiles.

External HTTP services need no SDK. Start them with their ordinary supervisor.
A [native app node](CONSOLE_NODES.md) can instead offer status, health and
start/stop in the same screen. App hints are advisory. Storage, client and
bandwidth declarations describe app policy. Sol does not provision volumes,
schedule backups or enforce those quotas. Use the app's own export, restore
and update procedures. Install the compatible host first. With a node-capable
app such as the disposable gallery fixture, check its declared port and run

```sh
sol console node --app gallery --operation status --confirm gallery --json
sol console node --app gallery --operation start --confirm gallery
sol console node --app gallery --operation health --confirm gallery
```

Register only after verifying which process owns the port. This example
assumes an ordinary HTTP service named docs listening on 127.0.0.1:8040.

```sh
sol service add docs 8040 --http
sol service list
sol console status --json
sol gateway status --json
```

The registration uses the existing Sol service model, including its normal
own-device reachability. Review any raw grants separately. A private share
can bypass the public route's restrictions. No public route is created.
An app ID, registered service name, route ID, router identity and remote
gateway device are different identifiers. A declaration cannot confer
ownership of a port. Replacing a process on a still-registered port can
expose the replacement. Remove the registration before doing so.

## Choose zero or more routes for docs

* **HTTPS** uses the existing [Public Gateway](PUBLIC_GATEWAY.md). A Linux
  VM on Google Cloud, Azure or another owner-operated server can be the edge.
  Pair as a separate contact. Match origin and edge grants for one domain,
  service, device, path and mode. Supply the edge certificate. Check locally
  with a test certificate and explicit client address mapping first. Only
  when deliberately deploying, point DNS A and, if reachable, AAAA at the
  edge's public IP and open the chosen HTTPS port there. No Cloudflare,
  home port forward, automatic DNS or firewall action. Pause either end to
  interrupt traffic and remove the origin grant to revoke. Check both ends.
* **Tor v3** and **I2P** use local HTTP over distinct Unix sockets. Stage
  each separately on Linux. Tor can also use a suitable macOS profile.
  The i2pd bridge requires isolated Linux networking. Sol never starts a
  router, contacts an overlay or generates replacement router keys.

```sh
sol console set --id notes-tor --network onion --service docs --prefix /manual --mode read --access private --confirm notes-tor
sol console set --id docs-i2p --network i2p --service docs --prefix /manual --mode read --access private --confirm docs-i2p
sol console status --json
```

Read the generated router plans. Follow [offline identity setup, key checks
and isolation](CONSOLE_ROUTERS.md). Do not run a live router for testing.
Pin the verified host without scheme, port or path. Repeat for I2P using
its own route ID and b32.i2p name. With the router still offline, test
the local socket only. Example for a shell with a verified ONION value

```sh
sol console set --id notes-tor --network onion --service docs --prefix /manual --mode read --access private --address "$ONION" --limit 8 --rate 60 --confirm notes-tor
sol console check --id notes-tor --json
sol console resume --id notes-tor --confirm notes-tor
sol console status --json
```

Setup needs a hostname. Paused means the socket is closed. Listening means
the local socket is accepting, with no assertion of router reachability.
Blocked requires review. Check attempts only a local TCP connection. For an
HTTP check, take SOCKET and TOKEN_FILE from the local status response. Never
share the status output indiscriminately. Disable shell tracing and keep
the token out of arguments and logs.

```sh
{ printf 'X-Sol-Access: '; cat "$TOKEN_FILE"; printf '\n'; } |
  curl -q --noproxy '*' --unix-socket "$SOCKET" --header @- "http://$ONION/manual"
```

**Private** here is one shared route credential, distinct from Private Share.
Distribute it securely only to authorized clients that can send this header.
It is consumed before forwarding. It does not sign anyone into the application.
Consider Tor client authorization as an additional router barrier. **Public**
admits strangers without a route credential. Both modes require application
access controls. Read permits GET, HEAD and Git fetch. Full permits writes.
A route cannot guarantee that a GET is side-effect free. Avoid method
overrides and unsafe endpoints. Ordinary HTTP grants reject WebSockets. The separate
[Nostr route](CONSOLE_RELAYS.md) supports exact-path upgrades. HTTP inside the overlay does not provide browser HTTPS
features or protect traffic from a compromised router.

Each overlay listener limits concurrent connections and requests per minute
in fixed windows. Excess connections close and excess requests receive 429.
The 20 most recent outcomes contain UTC time and status only. Refresh to
inspect listener start time, completed requests and response body bytes.
Counters reset on resume or restart. All clients share a route budget.
Reaching a limit may deny legitimate traffic. Private names and timings
are still sensitive.

## Revoke, change or recover

```sh
sol console pause --id notes-tor
sol console rotate --id notes-tor --confirm notes-tor
sol console remove --id notes-tor --confirm notes-tor
sol console remove --id docs-i2p --confirm docs-i2p
sol service remove docs
```

Pause before editing or rotating. Redistribute the new credential before
resuming. Changing private scope can also replace it. A pinned name cannot
move to another registration. Removing and recreating a registration
invalidates its routes. Use a new identity for a different service to avoid
browser credential reuse. Stop and remove router mappings separately. Legacy
raw public onions remain independent and bypass these controls. Review them
in **Console → Tor & I2P → Direct public Tor ports**. Revoke every grant and unregister the port before stopping a node.

Enabled routes resume on clean restart if still valid. Keep a protected
backup of the private profile including service revisions, console.json,
console-*.token, router keys and the app's consistent data and identity.
After a crash, stop both processes and verify no live listener before
removing a stale socket. Never delete keys to clear an error. Restore the
same identity or leave it disabled. For an upgrade pause routes, stop
routers, back up, install a compatible verified version and recheck locally.
Before rollback remove grants and disable node roles. Older hosts do not
understand reserved node actions. Restore compatible app versions and data
together. Do not let stale enabled settings resume inadvertently.

## Verification

Run from the checkout with disposable local profiles and no production keys.

```sh
make check
make browser-test
make build
python3 test/console/parity.py ./bin/sol
python3 test/console/relay_browser.py ./bin/sol
python3 test/console/cli.py ./bin/sol
python3 test/console/browser.py ./bin/sol
python3 test/gateway/cli.py ./bin/sol
bash test/gateway/netns.sh ./bin/sol
SOL_TEST_TOR="$(command -v tor)" SOL_TEST_SOCAT="$(command -v socat)" go test -race -count=1 -v ./internal/hosting
sh test/console/publish.sh /path/to/solcrypt
```

Browser and namespace prerequisites are in the test headers. The last
check uses an archived SolCrypt revision and cached dependencies. The
isolated event receiver is a test fixture, never a public service.

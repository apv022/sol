# Operate a Nostr relay with Sol

Run a maintained relay as its own unprivileged service. Configure its data
volume, backups, moderation, retention, request cost and NIP-42 policies
there. Sol connects a reviewed HTTP listener to one exact WebSocket path.
Sol does not install the relay or sign, mirror, advertise or pay for events.
These routes are independent of personal Sol contacts, files and identities.

## Try locally first

Use a separate profile and synthetic data. In **Settings → Hosting** add
the relay's HTTP website (for example, `relay` on 7447). Use a dedicated
127.0.0.1 listener. An unprivileged container may map just this port.
Anyone able to replace the process at this port can impersonate the relay.
Never point at an admin/API listener or service that trusts local requests.
Disable all other publication, including raw public onion and port grants.

* For WSS use **Public Gateway**. Pair a separate Linux VM identity as a
  contact only. Match the service, exact path, domain and Nostr access mode
  on both devices. Install a certificate on the VM. Review each paused grant.
* For a private WSS route, generate the credential once on the first side.
  Store it in a password manager, clear clipboard history, then copy the
  **digest** to the other side. The raw credential cannot be recovered
  from the digest. Only the digest goes into the route configuration.
* For onion or I2P choose a router and the Nostr mode. Start with private
  access. Follow the [router setup](CONSOLE_ROUTERS.md), pin the verified
  name and use the route's private token file. No cloud VM is required.
* Resume only when you intend the route to be reachable. **Check** confirms
  a local TCP connection and, at the edge, the matching origin grant.
  Validate the handshake and a subscription separately with a real client.
  Pausing or removing either grant closes active sessions. Stopping an app
  or editing a token file is not a substitute for revocation.

## CLI equivalent

These are example commands for two isolated test profiles. The [gateway
guide](PUBLIC_GATEWAY.md) covers contact IDs, test certificates and VM
planning. No external DNS or firewall change is required for local testing.
Use a dedicated free port and replace the example values. First on the host

```sh
sol service add relay 7447 --http
sol gateway status --json
sol gateway set --role origin --domain relay.example.test --confirm relay.example.test \
  --service relay --peer "$EDGE_PERSON" --device "$EDGE_DEVICE" --prefix / --mode nostr-public
```

On the separate, paired test edge

```sh
sol gateway set --role edge --domain relay.example.test --confirm relay.example.test \
  --service relay --peer "$HOME_PERSON" --device "$HOME_DEVICE" --prefix / \
  --mode nostr-public --listen 127.0.0.1:8443
```

For private WSS **instead** generate a 32-byte random credential once in
owner-only storage. Do not use shell tracing. The following prints only a
SHA-256 digest of the exact 64 lowercase hex characters, without a newline.

```sh
umask 077
keydir=$(mktemp -d "$HOME/.sol-relay.XXXXXXXX")
openssl rand -hex 32 | tr -d '\n' > "$keydir/access"
test "$(wc -c < "$keydir/access")" -eq 64 && sha256sum "$keydir/access"
```

Use `--mode nostr-private --access-hash "$DIGEST"` on **both** grants,
where DIGEST is only the 64 hex characters in the hash result. Never use the
credential itself as the digest. To rotate, pause both ends and set both
again with a fresh digest. To test locally with the certificate and app
policies ready, on each device

```sh
sol gateway resume --domain relay.example.test
sol gateway check --domain relay.example.test --json
# Test using a disposable client, then revoke.
sol gateway pause --domain relay.example.test
sol gateway remove --domain relay.example.test
```

An independent overlay example, initially disabled and without a router

```sh
sol console set --id music --network onion --service relay --prefix / \
  --mode nostr --access private --limit 8 --rate 60 --confirm music
sol console status --json
```

Repeat set with the verified `--address` before resuming. Use separate IDs,
keys and approvals for each network. Reusing a relay database, event or
operator public key across routes can make those routes linkable.

## Client contract and trust

Use the exact `wss://relay.example.test:8443/` or routed
`ws://<pinned-host>/` URL, with no query, fragment, redirect or subpath.
Use a trusted CA and explicit isolated router transport. Never retry a failed
private route through public DNS, browser proxies or other relays.

* **Public** requires no Sol enrollment. Everyone reaching it can attempt
  reads and writes. Application policies still apply. The operator must
  decide which identities can publish, subscribe, store or moderate.
* **Private** requires `X-Sol-Access` on the opening GET, including relay
  information requests. Send only to the intended route over a protected
  transport. Never put it in URLs or events. This is one shared credential,
  visible to the TLS edge. It is consumed before reaching the relay.
  Standard browser WebSockets cannot set it. Use a compatible native client.
* Native clients may omit Origin. Browser clients must be same-origin.
  Arbitrary public web clients on unrelated origins are refused. No cookies,
  forwarded identity, extensions, subprotocols or arbitrary authorization
  headers are negotiated with the backend. Both Sol peers independently
  validate the handshake, grant and token. A compromised edge can still
  observe or change traffic and reuse credentials. Keep application auth.
* RFC 6455 HTTP/1.1 text frames carry UTF-8 JSON arrays. Messages are
  reassembled and remasked where required. The relay validates NIP-01
  signatures, subscriptions and NIP-42 challenges. A route credential is
  never a Nostr identity. A private relay alone does not encrypt stored
  events. NIP-11 requires the same exact GET with
  `Accept: application/nostr+json` and returns a JSON object up to 64 KiB.
  Audit its metadata for sensitive URLs, keys and operator contact details.
* Both directions enforce 256 KiB per message, 128 frames per one-second
  window and 64 MiB of payload per connection direction. Each read has a
  two-minute frame deadline, writes 15 seconds and sessions 15 minutes.
  Use pings and reconnect with backoff. Invalid or oversized frames can
  terminate the stream without a closing handshake. Gateway reservations
  are capped at 48 concurrent and 120 per minute per route on each side,
  including probes. Existing edge source limits and configured overlay
  limits also apply. Counters cover the handshake, not individual events.
  Neither disk quotas nor server-wide bandwidth limits are provided.

## Reproduce the checks

From a disposable Linux checkout with Go, Git, Python, OpenSSL and curl

```sh
make build
test/console/relay.sh --nip11 ./bin/sol /path/to/solcrypt
python3 test/console/relay_browser.py ./bin/sol
bash test/console/adapters.sh /path/to/ares /path/to/raytube
go test -race ./internal/gateway ./internal/daemon -run 'Relay|Gateway|Console'
```

See [test-only relay dependencies](../test/console/relay/README.md).
The browser test requires Chromium, Python Playwright and websockets 16.
The test relay database is memory-only. Restart checks restart Sol, not
the relay. No user keys, production profiles or external relay are needed.

For the separate Tor lab use a clean checkout of
[Chutney](https://gitlab.torproject.org/tpo/core/chutney/-/tree/379b689e3b6cea2b43cb451c116c3c7b79a0e5c8)
with Python dependencies installed, Tor, tor-gencert, socat, iproute2,
util-linux and user/network namespaces available. Run as an ordinary user.

```sh
bash test/console/tor_lab.sh ./bin/sol /path/to/chutney
```

The script requires an empty network namespace with only loopback. It points
a disposable copy of Chutney's hs-v3-min template at Sol's own Unix socket.
A real nine-node Tor network carries a synthetic REQ and EOSE exchange,
credential failure and revocation. A second check exercises the generated
socat bridge with an emulated i2pd connection. There is no real I2P swarm
or Internet reachability proof. Test the operator's router and policies
before considering public use. To roll back, revoke and remove relay routes
on every host before restoring a matched older profile and binary.

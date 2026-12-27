# Operator-managed Tor and I2P ingress

A plan maps **one public name to one HTTP socket**. Anyone on that network
can try the service. Keep login and authorization in the application.
The router can observe traffic. Public names, logs, page content, redirects
and shared keys can correlate services. Neither transport makes a private
Sol profile safe to publish.

## Before connecting

1. Use a short, absolute, private profile path without spaces, symlinks or
   shell metacharacters. Keep its ingress directory mode 0700 and each
   Unix socket 0600. The socket path must fit 103 bytes. Save the setup
   plan for the new opaque route ID. An empty address only previews it.
2. Run a dedicated router sandbox with the minimum filesystem view. Map
   only the required ingress directory at the exact absolute path, with
   socket-owner UID access and no directory write permission for the
   router. Keep other profiles, control sockets and Sol credentials out.
   The router's key directory is private storage inside its sandbox.
   A router with access to a directory of sockets must be trusted for
   **all** of them. Separate profiles for different operators.
3. Generate a fresh dedicated identity once, offline. Record the name
   independently, keep an encrypted backup of the entire identity and
   protect the expected name against edits. Pin that exact lowercase name
   in Sol. Apply only the configuration block for that route. Sol validates
   the public address format and checksum where applicable. It cannot
   attest to ownership or inspect a remote router's actual configuration.

## Tor v3

Use the three generated torrc directives together. Set `SocksPort 0` on
the dedicated instance. On **first setup only**, create an empty private
HiddenServiceDir (0700), run Tor with `DisableNetwork 1` and read
`hostname` there. Stop Tor and back up the directory. The virtual port
is 80 and the entire target is a Unix socket. Do not add a TCP fallback.

Before **every** start or reload, have the supervisor fail closed as the
router user. Supply HS from HiddenServiceDir and PIN from the saved name.

```sh
set -eu
test -s "$HS/hs_ed25519_secret_key"
test -s "$HS/hs_ed25519_public_key"
test "$(cat "$HS/hostname")" = "$PIN"
tor --verify-config -f "$TORRC"
```

The hostname file could be stale. For recovery verify the name derived
by Tor offline from a private copy of the original keys without a cached
hostname before enabling networking. Keep checks and activation under
one supervisor with no concurrent edits.

## i2pd on Linux

The i2pd server tunnel targets TCP. Run the generated socat bridge and
i2pd alone in a dedicated private network namespace with loopback up
and router connectivity. Never run this bridge on a shared host network.
The source filter is **not authentication**. Exclude other clients, proxies,
forwarding and port mappings to loopback. The bridge uses a route-derived
127/8 address and high port. Start the bridge first, verify its bind,
and stop the tunnel if it exits. A collision must stop setup. Never reuse
another listener or change just one side. Recreate a conflicting route
with a fresh ID while offline.

Create the named key file once with i2pd-tools
[`keygen`](https://github.com/PurpleI2P/i2pd-tools) in the private
i2pd data directory. Refuse existing files and use umask 077. Pin the
standard 52-character base32 destination hash plus `.b32.i2p` printed
by `keyinfo`. Require this guard before every start or reload, including
restores, under the router account.

```sh
set -eu
key="$I2PD_DATADIR/sol-$ID.dat"
test -s "$key"
test "$(keyinfo "$key")" = "$PIN"
```

Keep the verified key mounted read-only. Disable unguarded service
restarts and configuration reloads. Never use transient keys. Use the
raw server block in tunnels.conf to preserve the original Host header.
No host override, HTTP proxy, SAM control or additional public ports
are needed for this route.

## Verify and recover

Test from an independent client on the intended network. Confirm the
expected page, login denial, and rejection of a different Host on the
socket. Pause the route and check requests stop reaching the app. For
permanent removal disable the router mapping and bridge too, remove the
Sol route, and retire its ID. A router may still advertise an unreachable
destination until its publication expires.

For updates pause traffic, back up config, pins, profile and router state,
then check the same IDs, socket paths and addresses before resuming.
Roll back the binaries and matching state together. **Missing keys,
mismatches or failed checks require a stop.** Routers can generate new
keys automatically. Do not start them on empty storage. Restore the
original backup or explicitly retire the route and enroll a new name.

Linux offline checks run with
`SOL_TEST_TOR=/usr/bin/tor SOL_TEST_SOCAT=/usr/bin/socat go test -race -count=1 ./internal/hosting`.
These verify Tor config and restart with networking disabled, and bridge
HTTP and port conflicts on disposable loopback. They do not start i2pd
or verify publication or namespace isolation.

References: [Tor setup](https://community.torproject.org/onion-services/setup/),
[v3 encoding](https://spec.torproject.org/rend-spec/encoding-onion-addresses.html),
[i2pd tunnels](https://i2pd.readthedocs.io/en/latest/user-guide/tunnels/),
[i2pd TCP endpoints](https://github.com/PurpleI2P/i2pd/blob/openssl/libi2pd_client/I2PTunnel.cpp),
[i2pd key loading](https://github.com/PurpleI2P/i2pd/blob/openssl/libi2pd_client/ClientContext.cpp).

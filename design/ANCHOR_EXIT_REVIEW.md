# Internet via Anchor — design, policy and verification

Solnet only stays the default. **Internet via Anchor** is an opt-in mode in which a client
sends all its public IPv4, IPv6 and DNS traffic through one of the same person's devices that
the signed device list marks as an Anchor. It is in the normal build behind the admin-only
action `sol.solnet.exit` (design/API.md), and the Solnet screen shows it only where the
daemon reports a verified path.

## Where it is available

| Platform | Client | Anchor (serving) |
| --- | --- | --- |
| Linux (normal build) | yes, when the daemon has CAP_NET_ADMIN, `ip`, `nft` and `/dev/net/tun` | yes, same needs, plus IPv4 and IPv6 forwarding already on (Sol never changes the host's forwarding sysctls) |
| Android | the Android build enables `sol_android_exit` with OS VPN consent | never ("a phone cannot be an exit") |
| macOS, Windows, others | unavailable, with the reason in status | unavailable |

`exit.available` / `exit.serve.available` and their `unavailable` reasons come from the OS
layer's own check, so the UI never offers a mode the machine cannot enforce. Linux was
verified in the paired lab below; the Android client was exercised in an API 34 emulator with the same synthetic Linux Anchor.

No installer grants network administration capability or enables forwarding.
An ordinary desktop user retains the private foreground helper. The exit action
requires an already privileged Linux networking environment. Refuse a conflicting
table, routing priority or TUN name. Scope nft cleanup to the owning data directory.

## Who may use whom

An exit needs all of these, checked on every connection and again whenever the signed device
list changes:

1. The serving device is marked Anchor in the current signed list (`sol.devices.set --anchor on`).
   Ordinary laptops, phones and contacts can never serve.
2. The owner enabled it locally on that Anchor (`offer`). This is a local setting, not part of
   the signed list, so whoever can sign the list still cannot turn a machine into an exit.
3. The owner authorized this particular client on that Anchor (`authorize --device ID`). The
   client must be a sibling on the current list; contacts and unpaired devices are refused.
4. The client chose that Anchor (`on --device ID`) over a live, authenticated Sol session.

`revoke` (or removing the client from the signed list) deletes the authorization and ends the
tunnel at once; `unoffer` or losing the Anchor flag ends every tunnel. The client stays blocked:
its retries never revive an old authorization.

**Home LAN is a separate decision.** The Anchor drops every private, link-local, multicast and
own-address destination for exit clients. A home subnet becomes reachable only when all three
hold: the Anchor offers it (`offer --subnets 192.168.1.0/24`), the owner authorized this client
with `home_lan on`, and the client asked for it (`on --home_lan on`). Exit on never implies it.
Withdrawing any of the three reconnects the client without that route.

## What each side does (Linux)

Client (internal/daemon/exit_linux.go):

- **Guard first.** An nftables table `inet sol_exit` with an output chain of policy drop that
  admits only loopback, Sol's own marked peer sockets (SO_MARK 0x534f4c31), the exit device
  `sole0`, the private Solnet /48 on `sol0`, and the link upkeep a network change needs (IPv6
  neighbour discovery, MLD, DHCPv4/DHCPv6). The table outlives the process: if Sol crashes the
  TUN vanishes, its routes go with it and everything public stays blocked.
- **Capture.** Table 21327 holds only `default dev sole0` for both families, selected by rule
  21321 `not fwmark 0x534f4c31 lookup 21327`; rule 21320 keeps the /48 on the main table.
  Connmark save/restore plus `src_valid_mark` let strict reverse-path filtering accept replies
  to marked connections. A raw prerouting rule drops packets for the tunnel address that did not
  arrive on the tunnel.
- **DNS.** Every port-53 query that is not loopback, Solnet or Sol's own is DNATed to the
  Anchor's tunnel resolver, whatever resolv.conf says. resolv.conf is never edited, so a network
  change keeps working and Off has nothing to restore there.
- **Off** deletes exactly what Guard/Open/Switch added (the table, rules 21320/21321, table
  21327, `sole0`) and puts back the previous `src_valid_mark`. An Off interrupted by a crash is
  finished at the next start.

Anchor: one TUN `solxN` and one nftables table per client: anti-spoofing (only the client's
assigned /32 and /128 may enter), DNS redirected to an in-tunnel forwarder that relays to the
Anchor's own resolvers (opaque, no cache, no name logging), input from the tunnel limited to DNS
and ping, forwarding only out of the default-route uplinks and never to private, link-local,
multicast or the Anchor's own addresses and on-link prefixes, no new connection towards the
client, and masquerading scoped to that TUN.

Tunnel: wireguard-go carried inside the existing Sol session as one more stream, with fresh keys
per connection bound to that session; the Anchor accepts only the assigned addresses. The client
reports `active` only after a WireGuard handshake completes. The first handshake may take 20 s on
direct paths (three initiations at WireGuard's 5 s retransmit) and 45 s over Tor, I2P, BLE or an
inbound session of unknown path, so slow links connect on the first try; the guard blocks
meanwhile. (It was a fixed 8 s, which emulated WireGuard on a loaded host missed.)

Lifecycle: the user's mode (`off|anchor`) is stored apart from link health. Anchor loss,
revocation, a dead session or a network change leave the mode on and the guard up (`blocked`);
the worker reconnects with backoff, at once when a session with the Anchor comes up, and moves
the tunnel to a newer session behind the guard. A restarted client puts the guard back before
its network starts. Only an explicit Off restores ordinary routing.

### Patterns borrowed (re-implemented, no code copied)

- **wg-quick** (GPL-2.0 shell, read for its approach only): a dedicated routing table selected
  by `not fwmark M lookup T`, so the tunnel's carrier sockets keep the main table without
  per-destination host routes; connmark save/restore and `src_valid_mark` for rp_filter. Chosen
  because it survives uplink changes without rewriting a route to the Anchor.
- **Tailscale exit nodes** (BSD-3-Clause): no `suppress_prefixlength` split of the default
  route, so routes a network pushes (DHCP option 121, "TunnelVision") cannot steal traffic; LAN
  access is an explicit separate grant; forwarding sysctls are the owner's to enable. Chosen
  because Sol's threat model includes hostile Wi-Fi.
- **Mullvad-style kill switch and in-tunnel resolver**: a firewall that blocks by default rather
  than routes that merely prefer the tunnel, and DNS answered at the far end. Chosen because a
  route-only design leaks the moment routes change outside Sol.

## Verification: the paired Linux lab

Run only in a disposable VM (the fixture refuses otherwise). From a checkout on a Linux host
with Docker, QEMU and the Ubuntu archive (no KVM needed):

```sh
scripts/exit-lab-vm.sh image /var/tmp/sol-exit-vm          # once: Ubuntu 24.04 userland + 6.8 kernel
SOL_EXIT_DISPOSABLE=1 scripts/install-exit-lab.sh /tmp/sol-exit-lab
VM_CPUS=2 scripts/exit-lab-vm.sh run /var/tmp/sol-exit-vm /tmp/sol-exit-lab
cat /tmp/sol-exit-lab/out/full/results.tsv                  # evidence files beside it
```

The fixture (scripts/exit-netns-fixture.sh) builds a synthetic internet from namespaces:
dual-stack public hosts and an authoritative DNS server on documentation ranges, the client's
Wi-Fi and cellular uplinks (NAT v4, routed v6), the Anchor behind a NAT home router with only
its Sol port open, a home LAN web server, a private lab subnet with a mock Proxmox HTTPS
endpoint, and a second paired device that is never authorized. It runs the normal `sol` build
(no tags). Observers: tcpdump on the client's uplink and the Anchor's uplink, source logging at
every public host, nftables counters. The fixture requires each named check to pass. It includes these checks.

- Authorization: an ordinary device cannot be chosen or offer; an Anchor without local
  enablement and an enabled Anchor without per-client authorization both refuse, and the failed
  `on` leaves the client byte-for-byte unchanged; an unauthorized sibling is refused.
- Active exit: v4 and v6 HTTP, UDP echo, DNS over UDP and TCP and a lookup by name all arrive
  from the Anchor's addresses; the client-uplink capture has zero packets besides Sol's own
  peer connections; the Anchor-uplink capture shows the masqueraded flows; the Sol control
  connection and the private /48 service and `.sol` name keep working.
- Anchor policy: home LAN (v4+v6), the Anchor's own addresses and Sol ports, a non-granted
  subnet and its tunnel address except DNS are unreachable; a forged source is dropped; no
  unsolicited inbound reaches the client; pushed more-specific routes do not bypass; routes
  removed behind Sol's back block instead of leaking.
- Home LAN: unreachable when requested but not authorized; reachable only when offered,
  authorized and requested; unreachable again when the offer, the authorization or the request
  is withdrawn.
- Lifecycle: Anchor killed (blocked, zero leaked packets, guard counters rise; recovers by
  itself after restart); client killed (guard stays, TUN gone; the restarted client restores the
  guard first, then reconnects); revocation (blocked at once, no recovery by retry; recovers
  after a new authorization); uplink change from Wi-Fi to cellular with a new resolver (blocked
  during the move, then via the Anchor with zero leaks on the new uplink); explicit Off restores
  `ip route`, `ip -6 route`, `ip rule` (v4+v6), the nft ruleset, resolv.conf, `src_valid_mark`
  and the set of links byte-for-byte, and Off after the uplink change leaves the new network's
  settings alone.

Not covered by the lab: real hardware and real ISPs, captive portals (exit mode blocks a portal
login until Off, by design), public voice calls, sleep and resume, systemd-resolved and
NetworkManager interplay, single-family uplinks, MTU black holes on real paths, macOS and
Windows.

The Wi-Fi capture begins before On. Keep the entire capture and count packets
starting immediately before invoking On, including the entire activation window.
The handover test pauses only the Anchor during the first probe group. Both
uplinks and public observers stay independent of it. Resume it and probe through
recovery, then require all seven checks and no direct packets before Off.

## Android

Exit mode (gated by `sol_android_exit`) routes both families through the Anchor with no
bypass: the shell's VPN takes 0.0.0.0/0 and ::/0, non-`.sol` DNS goes through the tunnel (or
gets SERVFAIL with no live link), and a lost link keeps the blocking VPN up. Sol's own uid stays
excluded from the VPN because its node and Tor carry the tunnel's control connection, and
per-socket `protect()` is not possible for Tor's sockets in a separate process. Private mode
(Solnet only) is unchanged. Consent, always-on/lockdown, app death and real network handover
are phone checks still to do (android/TASKS.md).

## Still open

- Hardware checks on real networks for both platforms (captive portal, voice, sleep, handover).
- An Anchor-wide upstream tunnel (TASKS.md) and macOS/Windows client layers.
- Never label a proxy, Solnet only or a policy-only test as an active exit.

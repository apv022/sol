# Linux system networking

Sol's ordinary Linux install runs under your account. Internet via Anchor
also needs a system service. The signed Linux amd64 and arm64 executables
with `network-install` contain the matching service and units. The separate
network archive is optional for inspection and distribution packaging.
Downloading or updating Sol never automatically authorizes system networking.

## One administrator setup

Use one account per host. Selecting an exit affects **all users**. This path
needs Linux with systemd 254 or newer, a working systemd-resolved stub,
iproute2, nftables and /dev/net/tun. The manager must support OpenFile for
sequential-packet sockets and descriptor preservation on restart. The
paired guest test uses systemd 257. On older or incompatible hosts use
ordinary user mode and the private-name options below. Do not replace
resolv.conf, grant broad Polkit permissions or give the app file capabilities.

1. Start with an initialized account. On an Anchor confirm the existing
   signed Anchor role. Choose Off, disconnect serving clients, disable
   private system routing, stop the unmanaged daemon with `sol stop` and
   turn off its autostart. Retire manually installed units first. A conflicting
   interface, listener or exit guard must be resolved before proceeding.
2. Have an administrator authenticate the **exact** Linux executable
   against Sol's signed release record and keep it in a protected location.
   A checksum list downloaded alone is insufficient. The examples use
   `/trusted/sol-linux-amd64` for that file. Never elevate an unverified
   or user-replaceable binary. Run the preview as the regular Sol owner.
   Supply the same `--dir /absolute/path` on every invocation for data
   outside `~/.local/share/sol`. Choose just one of these roles.
3. For a desktop, preview then approve the same command with `--apply`.

   ```sh
   /trusted/sol-linux-amd64 network-install --uid "$(id -u)" --role client
   sudo /trusted/sol-linux-amd64 network-install --uid "$(id -u)" --role client --apply
   ```

   This selects resolved-client. NetworkManager retains the uplink. The
   system service handles the private TUN and resolved scope without
   borrowing an interactive login. Select an approved Anchor in Devices.
   Check internet, DNS and the displayed shared subnets. Choose Off to
   return to the previous network.

4. On a headless Anchor, review the effects of host forwarding below
   before including the optional `--forward` flag.

   ```sh
   /trusted/sol-linux-amd64 network-install --uid "$(id -u)" --role anchor --forward
   sudo /trusted/sol-linux-amd64 network-install --uid "$(id -u)" --role anchor --forward --apply
   ```

   Existing networkd links, DHCP and bridges stay with their current
   manager. As the regular owner use `/opt/sol-network/current/sol anchor status`.
   Manage the offer, exact subnets, device grants and revocation through
   the [Anchor CLI](API.md). Every authorized exit device gets every
   explicitly shared subnet. Setup preserves existing policy and creates
   no new grants or offers.

The installed CLI is `/opt/sol-network/current/sol`. Use that path for
this installation. The system manager starts sol-managed@N under the
selected UID N and activates sol-netd through its socket. Check their
journal and `systemctl status sol-managed@N sol-netd@N` on failure.
Boot startup remains a separate decision. Administrators can explicitly
enable sol-managed@N.service. The forwarding request is temporary.

## Updating, undoing and removing

Disconnect first, as in step 1. Repeat the command with a verified new
image to update the managed pair. Keep the same UID, role and directory.
Include `--forward` again to request temporary forwarding. The installer
checks the running version, systemd PID and service channel. A failed start
attempts to restore the previous installation. The ordinary app updater
cannot replace system files.

For an explicit rollback use the installed CLI with the same administrator
command and `--rollback --apply`. This restores the prior build and removes
the one replaced. Back up data separately. Rolling back executables does
not restore user data. To uninstall, disable any boot enablement first,
withdraw the Anchor offer if applicable and use `--remove --apply` without
`--forward`. The installer stops the units and removes its links and managed
builds. It leaves the account and its data in place. Confirm the original
routes, DNS and forwarding settings before resuming ordinary Sol.

Forwarding is host-wide. Changing IPv4 forwarding can reset kernel defaults.
IPv6 forwarding can affect router advertisements. The temporary service
records and restores the two flags it changes when stopped. It cannot
guarantee that DHCP, RA and all per-link defaults will be unchanged.
Review these effects first. No persistent sysctl configuration is installed.

## Connected but no internet or shared LAN

On the Anchor compare `sudo /opt/sol-network/current/sol network-install --diagnose`
before and after the client makes fresh DNS, internet and shared LAN requests.
This reads forwarding and aggregate nftables counters without changing
policy. DNS redirects are local. Successful DNS alone does not establish
forwarded connectivity. NAT counts new flows, not every packet. If Sol
accepts new traffic but masquerade stays at zero, inspect other forward
filters and routing. If masquerade advances but replies do not, check
upstream connectivity and return policy. A default-drop chain is a lead
to check against its counters. Never flush the host firewall or disable
the exit guard. Older tables without counters require a managed update
and reconnection for this measurement.

## Private names with an existing resolver

A regular `/etc/resolv.conf` listing upstream DNS servers cannot route a
suffix to a separate server. Adding Sol as a global nameserver could break
ordinary lookups or expose private names to a fallback server. Sol leaves the
file, NetworkManager settings and browser DNS policy alone.

For immediate access keep Solnet on. In Devices select the paired device,
open Services and choose **Open without DNS** on a registered HTTP service.
This uses an isolated localhost origin and the normal registration and access
checks. It does not enable system DNS, SSH by name or a VPN. Use localhost
with `?local=1` for Home. Avoid typing private names into a browser or running
a system lookup until the private route is confirmed.

System routing supports these existing desktop configurations.

* NetworkManager with systemd-resolved and the resolved stub symlink.
  Check `resolvectl status sol0` for `~sol`, the private server and
  `DefaultRoute=no`. The managed resolved-client role
  above also requires the stub.
* NetworkManager's own dnsmasq plugin, with an active authorized session,
  a managed primary uplink and its regular DNS servers. This mode requires
  an **existing administrator-managed** regular file pinned to just
  `nameserver 127.0.0.1`, NetworkManager `rc-manager=unmanaged` and NSS
  `hosts: files dns`. Use a dedicated, root-owned
  `/etc/NetworkManager/dnsmasq.d/sol.conf` containing only `local=/sol/`
  loaded when the plugin starts. The adapter accepts one such configuration
  file and no other overrides, search suffixes, fallback nameservers or
  negative DNS priorities. The local zone prevents forwarding private
  requests when the volatile connection goes away. NetworkManager supplies
  the actual server for `~sol` only while the private connection is active.
  A generated file can revert to public DNS when the plugin stops. Sol
  declines that configuration. This support assumes the stock NetworkManager
  plugin, standard paths and readable service metadata. It does not apply
  to standalone dnsmasq or an arbitrary loopback proxy.

These are eligibility checks, not instructions to point a working computer
at an unconfigured local server. If the resolver is different, leave System
routing off and use the local link. An administrator choosing to migrate
should follow the distribution's NetworkManager and resolver documentation,
preserve the current DNS policy and a backup, and confirm ordinary resolution
before enabling System routing. The legacy terminal helper cannot migrate
resolvers or repair a NetworkManager connection.

Use **Check route and DNS** in Devices. On dnsmasq, Sol verifies the running
plugin, its exact per-interface DNS configuration and an OS lookup of
`home.sol.` against the local private server address. It withdraws its
connection on loss of scope. Check a public name independently. Turning
System routing off removes the volatile profile, route and dynamic DNS
entry. Existing administrator settings stay in place. Changing this private
DNS backend does not grant permission to route Internet traffic via an Anchor.

## Process boundary

Use systemd 254 or newer with support for passing a connected sequential-packet
Unix socket with OpenFile and a named descriptor. Sol runs as the owner's
numeric UID with an empty capability bounding set. The system manager opens
the root-only socket before dropping privileges. Both ends verify the root
peer and socket type. Each request also needs kernel credentials of the
designated non-root UID and the same PID throughout the lease. Login
sessions cannot open the socket directly. The inherited descriptor is
close-on-exec. No bearer secret is kept in the data directory.

The system service has only CAP_NET_ADMIN. It cannot read home directories.
Only it manages the exit firewall, dedicated table and kernel device setup.
It takes no executable, path, command line, mark value, table, interface,
DNS server, or routing rule from the caller. The service reconstructs
both families of each assignment from a slot number. It accepts bounded
private subnet lists for the Anchor. Sol remains the trusted policy owner
for signed roles, grants, session keys and revocation. A compromised Sol
process could use its lease to request those same operations. This boundary
does not isolate an owner from malicious code running inside their daemon.

Sol sends an unconnected, unbound TCP or UDP socket owned by its UID before
bind or connect. Only the fixed control mark can be set. The helper never
creates or returns a general network socket. It transfers TUN descriptors
to Sol and closes its duplicates. The main process handles packets, DNS
relay and the authenticated transport. The client guard survives both
processes. Systemd stores only the authorized control descriptor while a service
restarts. The replacement service validates the original sender PID and
UID. Sol retains its TUN and local admin process. A request interrupted
after receipt may time out. Restart the managed unit if the connection
was lost and retry Off after restoring the service. An unreadable preference is insufficient to
remove an existing guard. Kernel state cannot protect early boot before Sol
starts. This is not an always-on boot policy.

## Reference checks

[Tailscale's unit](https://github.com/tailscale/tailscale/blob/6f3a7a0da92249fbf42880a18bb4649567fda9cb/cmd/tailscaled/tailscaled.service)
uses systemd restart and explicit stop cleanup. Its [Linux router](https://github.com/tailscale/tailscale/blob/6f3a7a0da92249fbf42880a18bb4649567fda9cb/wgengine/router/osrouter/router_linux.go)
orders control traffic exceptions ahead of capture and handles external
rule deletion. Its [DNS selector](https://github.com/tailscale/tailscale/blob/6f3a7a0da92249fbf42880a18bb4649567fda9cb/net/dns/manager_linux.go)
checks actual resolver ownership. Sol uses a separate service and retains
the guard on unexpected exit. NetworkManager can match fwmarks but cannot
assign them to arbitrary preexisting Sol sockets. A disconnected dummy
guard profile alone also cannot ensure drop on failure.

[Proton's Linux backend](https://github.com/ProtonVPN/python-proton-vpn-api-core/tree/15190265d80c52ba67009f45d96dadaf7f1d104a/proton/vpn/backend/networkmanager)
uses scoped connection activation and explicit deactivation. Its manager
owns the WireGuard carrier. Sol's carrier is an existing authenticated
peer session. [Proton's Android service](https://github.com/ProtonVPN/protun/tree/1829b00a27071ae3a3ad3f6c791add88c5c6eaec/vpn-core-android)
illustrates why permission, network changes, service loss and VPN takeover
need separate tests. A usable underlying network does not prove authorized
exit health. No upstream code or dependencies were added.

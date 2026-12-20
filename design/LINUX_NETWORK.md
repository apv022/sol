# Linux system networking candidate

The system package is opt-in. Use an isolated test machine for evaluation.
These files are under review and have no install hook. A normal Sol update
must neither elevate Sol nor activate the service. Use one account per host.
Routing through an Anchor changes the whole host's egress, including other
users. A system administrator must explicitly select that account.

## Optional Linux download

Use the matching sol-linux-ARCH executable and sol-network-linux-ARCH.tar.gz
from the same release. The archive has its own VERSION, service binary,
four systemd units and this guide. Verify both files against SHA256SUMS
after authenticating that list against Sol's signed release record.
A checksum list fetched on its own is insufficient. Do not extract into
the system tree. Inspect the files as an ordinary user, then have an
administrator install just the reviewed files in step 1. Downloading or
updating Sol does not install a service or grant network permissions.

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
  `DefaultRoute=no`. The separately commissioned resolved-client role
  below also requires the stub.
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

Use systemd 257 or a build verified to pass a connected sequential-packet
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

## Explicit commissioning and removal

1. Verify the package and exact build on the test machine. The administrator
   installs the matching static executables as root-owned, non-writable
   files at `/usr/bin/sol` and `/usr/libexec/sol-netd` and the unit files in
   `packaging/systemd` under the system unit directory. Check all parents.
   Do not install a user-writable binary, set file capabilities or add a
   Polkit rule. Verify the unit files with systemd-analyze. Reload the
   system manager. Check TUN, iproute2 and nftables first.
2. Substitute the selected numeric UID for N. Turn the previous exit Off.
   Disable the previous private session before migrating. Stop the old
   daemon and disable competing startup entries. Do not adopt or delete a
   pre-existing sol0, sole0, exit table or rule. Investigate a conflict
   before proceeding. Confirm the service uses the owner's existing home
   and data directory. For a nonstandard location configure the managed
   unit's ExecStart explicitly with the matching local directory.
3. For a desktop the default service role is client. Private-only mode uses
   a volatile NetworkManager profile with a never-default /48, an eligible resolver
   as described above and only the ~sol routing domain. It requires an authorized
   local session, GIO and Python 3. Check actual permissions in that session.
   A background system unit can lack authorization even while the same
   user has permission in their logged-in session. Do not grant a broad
   rule or create a login for the daemon. On a host already using the
   systemd-resolved stub, an administrator can explicitly choose a
   different role before starting the service. In a root-owned drop-in
   for `sol-netd@N.service` under `[Service]`, set
   `Environment=SOL_ROLE=resolved-client` and reload systemd.
   This lets the dedicated service configure only the new private TUN
   and its per-link resolved scope. NetworkManager retains the uplink.
   Confirm that `resolvectl status sol0` shows only ~sol, Sol's private
   resolver and DefaultRoute=no. Check `resolvectl query home.sol` and
   a normal public lookup. Turn off private routing if the scope is
   missing. Never replace resolv.conf or switch resolver backends.
4. For a headless Anchor set `Environment=SOL_ROLE=anchor` in a root-owned
   service drop-in for `sol-netd@N.service`. Check that the signed list
   already marks this device as an Anchor. Leave networkd, DHCP, service
   links and container bridges under the existing operator's management.
   Networkd provides link configuration, not authorization to mark sockets.
5. Start `sol-managed@N.service` for this session. Verify the actual UIDs
   and CapEff values. Only explicitly enable the unit for boot after
   reviewing persistence. On a client use Devices to choose an Anchor.
   On a server run `sol anchor setup`, inspect `--review` and the matching
   service source, then `--apply` only to enable missing forwarding flags
   temporarily. The system manager independently authorizes starting the
   one-shot. No grant or subnet is implied. Use the CLI in [API.md](API.md)
   for the offer, device authorization and revocation.
6. To undo, choose Off, withdraw the offer on a server, stop
   `sol-forward@N.service`, disable private routing and verify the original
   DNS, rules, routes and forwarding flags. Stop the managed unit, socket
   and helper. Disable any boot enablement before removing their files.
   Keep restore records until cleanup succeeds. For updates replace the
   matching package pair and restart the managed service and helper in
   that order after clean shutdown. Do not mix a desktop self-restart
   with an active managed instance.

Forwarding is a host-wide administrative decision. Changing IPv4 forwarding
can reset kernel defaults. IPv6 forwarding can affect router advertisements.
The temporary service records and restores the two flags it changes. It
cannot guarantee that DHCP, RA and all per-link defaults will be unchanged.
Do not use this on a host where those effects have not been reviewed. No
persistent sysctl configuration is installed.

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

# Solnet

Solnet is a personal private network for devices on the same signed Sol identity. Participation is
off by default and local to each device. A listed device can opt in without a manager online.
Managers still sign membership changes. Anchors are optional and do not control enrollment,
name resolution, or the availability of existing direct sessions. Contacts stay outside the
personal network.

## Personal network

Each personal network uses a deterministic IPv6 ULA /48 derived from the person reference, with
subnet zero reserved for the personal overlay. The low 64 bits identify a device and are derived
from its device reference. The inputs use domain-separated SHA-256. Renaming a device or changing
its physical network leaves the address intact. Rotating a person or device reference changes
its derived address. Stable names use an ASCII label based on the signed device name followed by
a device-specific suffix under `.sol`. Membership and names come from the current verified device
list.

The directory is available through `sol.solnet.status`, `sol.solnet.set`, and
`sol.solnet.resolve`. It reports whether Solnet is on here, how it routes, and per listed device
its address, name, current Sol session path and whether it is reachable over Solnet (my packet
stream to it is up, so it has Solnet on too). A directory entry means the device is on the
signed list.

## Built: user mode (2026-12-12)

- **Packet stream.** `GET /p/solnet` on an existing session (PROTOCOL.md "Solnet packet
  stream"): one-way, framed IPv6 packets, opened by each side for its own packets. Accepted only
  from a device of mine on the current list while Solnet is on here; refused by closing without a
  byte. Every packet is checked against the stream's authenticated device (source its derived
  address, destination mine). Off, removal from the list, or the session ending stops it at once;
  a refusal ends the TCP connections with that device. No protocol version change; beta.7 nodes
  answer 404 (a refusal).
- **User-space stack.** `internal/solnet`: the device's address in wireguard-go's
  `tun/netstack` (gVisor), MTU 1280. Packets for another listed device's address go onto the
  stream with it (opened on demand and when a sibling's session comes up); packets from streams
  go into the stack. No interface, route or resolver is installed on the host.
- **Local access without permissions.** An opt-in SOCKS5 proxy on `127.0.0.1:<proxy>` (config
  `solnet_proxy`, `sol.solnet.set --proxy`; the UI uses 1055). It resolves `*.sol` names and
  addresses in my /48 through the directory and refuses every other destination, so it is never
  an open proxy. Only the daemon's own OS user may use it, decided per connection from the
  kernel's socket table, the same check as browser auto-login (peercred.go); on systems without
  that check (macOS for now) it refuses everyone and `sol nc` remains. `sol nc <host> <port>`
  goes through the admin API with admin.token: `ssh -o ProxyCommand='sol nc %h %p' laptop-xxxx.sol`.
- **What my devices reach.** `sol service` stays the one list of a device's exposed ports. An
  inbound Solnet connection to port P on my address is forwarded to `127.0.0.1:P` only while P
  is one of this device's services (never Sol's own ports), and removing or changing the service
  cuts those connections (the port's listener stays for the stack's life, because gVisor cannot
rebind a port with connections still in TIME_WAIT: new connections to a removed service are
accepted and closed at once; a port that never was a service gets a TCP reset). Turning Solnet
on exposes nothing new; `sol service add ssh 22` makes
  `ssh laptop-xxxx.sol` work from my other devices. Contacts keep `sol tunnel`.
- **Status and UI.** Routing reports `user` while the stack is up; Settings > Devices shows the
  mode, the proxy switch, a copyable ssh command per device and the shared services reachable
  over Solnet (managed on the Sharing page).

## Built: system mode (2026-12-13)

- **Beside user mode.** `sol.solnet.set system=on` (config `solnet_system`) attaches a real
  interface to the same stack (`solnet.Stack.AttachHost`). The stack keeps every inbound
  connection: a flow table hands the interface only answers to flows a host program started,
  and never a bare TCP SYN, so a program listening on the host is reached over Solnet only as
  a `sol service`, exactly as in user mode. Off (or Solnet off) closes the interface, which
  removes its address and route, and reverts the resolver.
- **Linux.** `sol0`, a TUN holding this device's address as `/48`, so the kernel routes
  exactly my personal prefix to it; the default route is untouched. A route for the /48 or
  inside it on another interface is a conflict and system mode stays off. In Devices, enable
  System routing and copy `sol network-setup --sudo`. Run it from the same
  trusted installation as the node. Inspect the embedded helper first with
  `sol network-setup --review`. Only sudo prompts in the terminal. Never grant
  passwordless access to Python. The isolated Python 3 helper needs iproute2,
  systemd-resolved and resolvectl. It checks the running image, creates a new
  temporary TUN or repairs the active link, and hands the fd to the local
  unprivileged node. It starts resolved when needed, without enabling it or
  editing resolv.conf. The resolver may remain running after Off. The node
  checks the route, link settings, resolved and getent. NSS must use the
  system resolver. Repeat after restarting Sol or losing resolver state.
  Off removes the TUN and its link DNS. No new file capability or service.
- **Names.** A resolver at `<prefix>::53` answers `*.sol` from the directory (AAAA, TTL 60;
  unknown devices NXDOMAIN). On Linux systemd-resolved sends it only `~sol`
  (`resolvectl dns/domain/default-route sol0`); without resolved, see the split DNS option below. Devices cannot reach the resolver: their packets must be
  for this device's address.
- **Android.** The node decides what the app's VpnService should capture and the shell
  reconciles (see "Android VPN handoff" below). In private mode the VPN routes only the /48
  with the resolver as its only DNS server and hands the interface to the node over
  `solnet-vpn.sock` in its private data dir (same uid only); other names are forwarded to the
  phone's current resolvers, and Sol's own traffic stays outside the VPN.
  The router is chosen at run time from the app's shell (SOL_ANDROID_SHELL=1), because the
  emulator's x86_64 node is a linux/amd64 binary. The VPN calls `allowFamily(AF_INET)`: a VPN
  that configures no IPv4 otherwise blocks IPv4 for every app. "System routing" in Settings >
  Devices asks for the consent once; another VPN taking over (onRevoke) turns it off.
- **macOS.** Not built: `not_implemented`, user mode works.
- **Status.** `routing` is `system` while the interface is attached; `system`, `system_error`,
  `interface`, `resolver` and `dns` say the rest.

## Android VPN handoff (2026-12-19)

The shell owns the VpnService (consent, the Builder, the descriptor); the node owns the decision.

- **The wish.** `sol.solnet.status` has `"vpn": {"want", "attached", "solnet", "local4"}` under
  the Android shell, and the node emits a `solnet_vpn` admin event whenever it changes. `want`
  is `off`, `private` (Solnet and System routing on) or `exit` (Internet via Anchor on, Android
  exit layer built in); `attached` is what the node holds (`none`, `private`, `exit`). The shell
  (SolnetVpn with VpnPolicy) builds, rebuilds, re-hands or stops the VPN to match. Turning Solnet
  off and on again therefore brings the VPN back instead of leaving the switch on with no VPN.
- **Private mode.** The device's /128, only the /48 routed, the resolver as the only DNS
  server, IPv4 allowed to bypass, Sol excluded. Public names go to the resolvers of the
  phone's current network: the shell rewrites `<data>/dns-servers` on every default-network
  change and the node reads it on each query (the list captured at handoff is only a fallback
  for older shells). A dead resolver delays a lookup by 250 ms before the next is asked;
  truncated answers are fetched again over TCP; the resolver answers DNS over TCP on port 53
  and resets other ports (Private DNS probes 853) instead of black-holing them; an answer too
  big for one packet comes back with TC instead of being dropped. Before 2026-12-19 a Wi-Fi to
  cellular change left every public lookup going to the old network's resolver while existing
  connections kept working (the reported failed DNS, Discord refresh and new calls).
- **Exit mode.** 0.0.0.0/0 and ::/0, the device's Solnet /128 and the fixed IPv4 `10.90.0.2/32`,
  no family bypass, the resolver as the only DNS server, Sol excluded (its node and Tor carry
  the control connection the tunnel rides on). The node keeps my /48 and the resolver on Solnet
  and sends everything else to the exit port (internal/solnet/exit_demux.go), translating the
  fixed addresses one to one to the ones the Anchor assigned, so the VPN never changes between
  links. With no tunnel, public packets are dropped and public names get SERVFAIL; they never
  fall back to the phone's network. The shell keeps its own copy of the exit-mode descriptor,
  so the block outlives a node crash, and hands it over again when the node is back. Only the
  exit's Off (or Android revoking the VPN) ends it. If Android kills the whole app, the OS ends
  the VPN: only Always-on with "Block connections without VPN" keeps traffic blocked then.
- **Messages.** One JSON line with the descriptor attached (SCM_RIGHTS), one line back.
  v1 (older shells): `{"dns":[...]}` means private mode. v2: `{"v":2,"mode":"private"|"exit",
  "dns":[...]}`. Answer `{"ok":true,"mode":...}` or `{"ok":false,"error":...}`. Unknown versions
  and modes are refused and the descriptor closed. The shell announces its version to the node
  as `SOL_ANDROID_VPN=2`.
- **Gate.** The Android exit layer (internal/daemon/exit_android_vpn.go, the controller's
  `ExitClientOS`) is built only with `-tags sol_android_exit`. A normal build reports Internet
  via Anchor unavailable on Android ("the Android exit client is not built yet"), so it never
  offers a mode it cannot forward. Verified only as "Go node + emulated shell"
  (android/test/vpnlab/exit.sh), not on a phone.

## Next

1. **System mode on Linux:** a TUN interface with only the personal /48 route, passed by
   the one-shot terminal helper, feeding the same packet streams, and tested
   in network namespaces. Inbound packets for a port that is not a service must still be
   refused, so the interface path needs the same service gate (a filter in front of the host).
2. **Resolver:** an opt-in `*.sol` resolver (systemd-resolved split DNS on Linux,
   /etc/resolver on macOS, VpnService DNS on Android).
3. **Android:** private-mode `VpnService` and its handoff are built (above); verify consent,
   revocation, Always-on/lockdown, network change and public DNS on a phone.
4. Path loss and recovery across hotspot NAT and sleep on real devices, with the manager off
   (the release gate below), and UDP (user mode carries TCP only through the proxy and nc).

## How traffic flows (agreed design, 2026-12-12: APV wants parity with Tailscale)

Packets between my devices ride the Sol sessions that already exist (end to end encrypted,
post-quantum, over WireGuard, direct, Tor, Bluetooth or Wi-Fi Direct, whichever path is best),
as one more stream kind. No new tunnel, no coordination server, no relay that can read traffic.
Every packet is checked against the session's authenticated device: its source must be that
device's derived address and its destination mine, and both ends must have opted in and be on
the current signed list.

Each device runs the overlay in one of two modes, chosen automatically:

- **System mode (a real interface).** Every program on the device reaches `laptop-….sol` or
  its fd…::/48 address: ssh, scp, a browser, a game server. This is what Tailscale does, and it
  needs the OS's permission to create a network interface:
  - **Android:** yes, VPN permission. An app can only create an interface through `VpnService`,
    which shows the system "Sol wants to set up a VPN connection" consent once, puts a key icon
    in the status bar, and allows **one VPN at a time**: Solnet and Tailscale (or any other VPN)
    cannot both be active on the phone. Sol asks only when Solnet is turned on, routes only the
    personal /48 (never the default route), and Sol's own sync never depends on it.
  - **Linux:** use the terminal command above each time a new TUN is needed.
    The unprivileged node retains only the interface descriptor.
  - **macOS:** a utun interface needs root or a signed Network Extension; first version: the
    same one-time privileged helper as Linux.
  - **Windows:** Sol runs in WSL2; the interface lives in the WSL distribution, and Windows
    programs reach it through WSL's networking. To verify.
- **User mode (no permission).** When the interface isn't allowed, the overlay runs in Sol's
  own user-space TCP/IP stack (gVisor netstack, already in the daemon for WireGuard) and is
  reached through a local SOCKS5 proxy and `sol nc` (an ssh ProxyCommand), like Tailscale's
  userspace networking. ssh, scp, git and browsers configured for the proxy work; other programs
  don't.

Names: in system mode an opt-in resolver answers `*.sol` (Linux systemd-resolved split DNS,
Android VpnService DNS, macOS /etc/resolver); in user mode the proxy resolves them itself.
Contacts' devices are not on my personal network; sharing one service with a contact stays
`sol service` / `sol tunnel`.

## Internet via Anchor (built for Linux, 2026-12-20)

Separate from the personal network: an opt-in mode in which a client sends all public IPv4,
IPv6 and DNS through one of my Anchors (wireguard-go inside the Sol session, a guard that
blocks rather than falls back, the Anchor's own resolvers through the tunnel). The private /48
and `.sol` names keep using `sol0` and the Solnet resolver in both modes; Sol's own peer sockets
are marked so the exit never carries the control connection. Only an Anchor the owner enabled
and a client the owner authorized; home subnets are a second, separate grant. Linux client and
Anchor in the normal build; Android only in the `sol_android_exit` build (the shell's VPN in exit
mode). Policy, OS layers, borrowed patterns and the paired lab: design/ANCHOR_EXIT_REVIEW.md.

## Transport milestones

Traffic over existing sessions (part of milestone 2) is built in user mode, above.

1. Add a Linux TUN interface with only the personal overlay route. Install and remove the
   interface explicitly, preserve the host's default route, and reject prefix conflicts. Gate
   traffic on opt-in at both endpoints and the current signed membership. Validate every frame's
   source and destination against its authenticated peer. Stop existing traffic on disable or
   revocation and test in isolated network namespaces.
2. Carry authorized traffic directly between devices. Preserve explicit service authorization and
   SSH host-key verification. Add an opt-in local resolver and verify ordinary SSH and SCP first.
3. Exercise path loss and recovery across hotspot NAT and sleep. Add optional relay routes and
   a TCP fallback over Tor with explicit capability reporting. Give Android its own VPN consent
   flow before enabling the interface there.

The release gate for replacing a Tailnet requires real devices on separate networks. Pair the
devices, stop the manager, verify both directions over a phone hotspot, move between networks
with an open connection, and revoke a test device while connected. Record the actual path and
what recovered. Leave the existing Tailnet available through that test.

## Private service links and management

Sharing and Devices use the same form. New shares default to My devices. An admin sibling
can request a private registration on an online Solnet node. Contacts are selected only
on the serving device. Public onion hosting is a separate action.

Unique signed device names also get short aliases such as `homelab.sol`. The local
`solnet-aliases.json` ledger reserves previously used names across removals and restarts.
Collisions keep their suffixed names. DNS and the proxy resolve both. With system routing enabled, Linux can open `http://home.sol/` and
`http://git.homelab.sol/` without a port. The latter needs a paired device named
Homelab and a shared HTTP service named git. DNS routes syntactically valid service
names on listed peers to the host-only landing page. A DNS answer grants no access.
The page checks the live directory and redirects only the root GET or HEAD to the
device and registration specific browser origin. Existing port links still work.

If resolved is inactive and the OS already uses a local dnsmasq instance, copy
the exact `server=/sol/<resolver IPv6>` rule from Devices → System routing into
that instance's configuration, one rule per line. Reload its configuration by
restarting that resolver. Leave upstream servers and default routes alone.
Only use the address from this device's current Solnet status. Remove the rule
when retiring Solnet. Never set the private resolver as the only global DNS server.
With NetworkManager use its dnsmasq configuration only if that backend is active.
Sol does not switch resolver backends. Without confirmed split DNS the UI offers
verified private IPv6. Check OS lookup with `getent ahostsv6 home.sol`, then open
the explicit HTTP URL in the browser. Browser-specific DNS can bypass OS rules.

Linux user mode can open a website from Devices without installing anything. A distinct
`web.<binding>.solnet.localhost` origin on the existing loopback UI listener binds the
device ID, name and port. The usual origin and browser gates, same-user check, signed
membership and a fresh check of the HTTP registration precede forwarding. The proxy
strips Sol headers and cookies, scopes response cookies to the site and never offers
a general dial interface. Android uses the VPN permission flow and external browser.
System routing and OS DNS are optional and separate. No system files are changed.

### Reproduce terminal repair on a disposable Linux desktop

Use a fresh VM with systemd, no external NIC, a regular resolv.conf, NSS
with resolve support, Python 3, sudo and iproute2. Use a regular test
account with normal terminal sudo consent. Start the same tested Sol
binary on PATH and in the node. Use only a synthetic identity.

1. Note the normal routes, resolver file and a control lookup on the VM's
   local synthetic DNS server. In Devices turn on Solnet and System routing.
   Read `sol network-setup --review` and cancel `sol network-setup --sudo`
   once. Confirm no sol0 was added. Run it again and approve in the terminal.
2. Use **Check route and DNS**. Verify `resolvectl status sol0` shows only
   ~sol, the private ::53 address and DefaultRoute=no. Check `getent ahostsv6
   home.sol.` and `curl --noproxy '*' -I http://home.sol/`. Home should
   redirect to the authenticated local UI. Repeat the control lookup.
3. In the guest root console restart systemd-resolved. Some versions keep
   the settings. To simulate their loss run `resolvectl revert sol0` there.
   Check again in Devices. It should report missing settings. Run the copied
   command once and confirm the check now passes.
4. Turn System routing off. Confirm sol0 disappears and the control lookup,
   default routes and resolver file still match. Re-enable and repeat setup
   for the new session. Stopping the node should remove the interface too.

## Linux browsers, DNS and ordinary internet (lab, 2026-12-20)

QEMU (TCG) guest: Ubuntu 6.17 kernel with IPv6, Arch userspace (systemd 262), resolved
installed but inactive at boot, a regular NetworkManager-style resolv.conf, Firefox 162 and
Brave 1.101.67 in clean profiles, a paired Homelab and a synthetic internet whose resolver
logs every query. Lab: QA's test/netlab (wt-qa). No NetworkManager daemon, desktop or
physical device.

- **Names in the bar.** `http://git.homelab.sol/` and the full name load in Firefox by name:
  the host-only front answers 200 with the sibling's page, no redirect. `http://home.sol/`
  still redirects to the authenticated localhost UI (below).
- **Firefox leaks the name, not the page.** Firefox asks for HTTPS records (type 65) with
  its own resolver code, reading the nameservers in /etc/resolv.conf directly. With a regular
  NetworkManager file that is the network's resolver: every `.sol` navigation sent two HTTPS
  queries for the private name there (NXDOMAIN; A/AAAA stayed on sol0 and the page loaded).
  With /etc/resolv.conf pointing at resolved's stub (lab only) the same case sent none. Sol
  cannot route those queries without changing system DNS or browser settings, so it does
  neither (decision for APV in TASKS.md).
- **Brave.** Default profiles stop every `.sol` URL at the Solana Name Service interstitial;
  nothing reaches Sol or DNS. With SNS set to Disabled (diagnostic) the short and full site
  names load by name and no `.sol` query leaves the device.
- **Ordinary internet.** A voice-like UDP flow (50 packets/s) ran through cancel, approve,
  browsers and Off with no loss. Public DNS, HTTP and UDP passed on an IPv4-only uplink with
  and without system routing, and after a change back to Wi-Fi with resolved running
  (resolved rereads NetworkManager's resolv.conf). A flow bound to the old uplink's address
  stops when that address goes, as it would without Sol. The ULA on sol0 does not change
  getaddrinfo results or order on IPv4-only (AI_ADDRCONFIG): public AAAA sort last as
  unreachable and connects go to IPv4 at once.
- **LLMNR and mDNS.** resolved multicast single-label and `.local` lookups into sol0. The
  helper turns both off on sol0 (no lookup latency change was measured either way); they go
  with the link.
- **Off.** sol0, its route and link DNS go. If setup started resolved, it stays running
  (never enabled at boot), with its own empty /run/systemd/resolve/netif.
- **Home stays a redirect.** Serving the admin UI on `home.sol` needs same-device
  authentication bound to that origin, exact Host and Origin, CSRF and rebinding checks and
  negative peer and service tests (TASKS.md #8). The redirect keeps the existing localhost
  origin and its login. Services on peers are served under their own names; the admin API
  never is.

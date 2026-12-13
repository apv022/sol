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

The initial directory is available through `sol.solnet.status`, `sol.solnet.set`, and
`sol.solnet.resolve`. It reports whether the local directory is enabled and the present Sol
session path for a device when available. A directory entry means the device is on the signed
list. The status does not imply the remote device has enabled Solnet or that the address is
routable. This slice installs no route, DNS resolver, or interface.

## How traffic flows (proposal, 2026-12-12: APV wants parity with Tailscale)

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
  - **Linux:** `CAP_NET_ADMIN` to create a TUN device: Tailscale runs its daemon as root. Sol
    asks once (`sudo setcap cap_net_admin+ep` on the binary, or a small privileged helper) and
    otherwise stays a normal user process.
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

## Transport milestones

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

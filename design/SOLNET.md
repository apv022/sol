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

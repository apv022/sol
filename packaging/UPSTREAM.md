# Linux networking code provenance

The Linux service units and forwarding inspector include BSD-3-Clause code
from [Tailscale commit 6f3a7a0da92249fbf42880a18bb4649567fda9cb](https://github.com/tailscale/tailscale/tree/6f3a7a0da92249fbf42880a18bb4649567fda9cb).
The original copyright, redistribution terms and disclaimer are in
[TAILSCALE-LICENSE](TAILSCALE-LICENSE). The Linux package, embedded Linux
installer payload and installed version directory include that file.
Linux builds also carry the complete license as plain text. Extract it with
`sol network-install --notices` even without a service installation.

* [cmd/tailscaled/tailscaled.service](https://github.com/tailscale/tailscale/blob/6f3a7a0da92249fbf42880a18bb4649567fda9cb/cmd/tailscaled/tailscaled.service)
  supplies the network-pre, NetworkManager and resolved ordering, failure
  restart and multi-user install sections in the adapted systemd units.
  Sol separates the network service from the user process. It preserves
  the exit guard across service failure. Only explicit Off releases it.
* [net/netutil/ip_forward.go](https://github.com/tailscale/tailscale/blob/6f3a7a0da92249fbf42880a18bb4649567fda9cb/net/netutil/ip_forward.go)
  supplies the Linux forwarding reader and sysctl path selection in
  cmd/sol/forwarding_linux.go. The adaptation handles only Linux paths and
  does not import Tailscale's network monitor. This is read-only. Sol retains
  its existing stricter prerequisites for starting an exit.

The [Linux installation guide](https://tailscale.com/docs/install/linux),
release/deb/debian.postinst.sh, util/linuxfw/iptables_runner.go and
[NetBird routing peer documentation](https://docs.netbird.io/manage/networks/how-routing-peers-work)
were reviewed for comparison. Sol uses native nftables with its own
per-client interface and subnet policy. Inserting blanket accepts in a host's
FORWARD chain would override operator policy. The diagnostic reports later
filters and the difference between permitted packets and NAT flows. No
NetBird server code, upstream control plane, protocol or identity code was
imported.

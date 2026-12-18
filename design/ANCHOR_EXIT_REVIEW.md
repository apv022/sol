# Internet via Anchor — policy review

Solnet only remains the default. A separate Linux build exercises the
exit path on a disposable network. Regular builds expose no exit action.

## Reproduce the isolated drill

Use a disposable Linux VM with no external NIC, kernel TUN, nftables,
connection tracking, NAT, IPv6, mount and network namespaces, /etc/netns,
and a regular /etc/resolv.conf. Install dash, iproute2, nftables, Links,
dnsmasq, BusyBox with httpd, util-linux, procps and coreutils. Build these two binaries for the guest
and place them on its PATH along with the fixture.

```sh
CGO_ENABLED=0 go build -tags sol_exit_lab -o sol ./cmd/sol
CGO_ENABLED=0 go build -o exitprobe ./scripts/exitprobe
# Inside the disposable VM only, as root
./scripts/exit-netns-fixture.sh
```

The fixture sets up three network namespaces and limits Anchor forwarding
to the synthetic observer. It pairs the daemons, requests an exit before
and after a one-use grant, and checks the source at the observer for both
address families, TCP, UDP and DNS. More-specific direct routes must fail
closed. It checks private Home during transit and after revocation. Killing
and restarting the client must leave the kernel guard installed until Off.
Exit 77 means a prerequisite is missing. Discard the VM after the test.

The fixture supplies forwarding, NAT and a loopback dnsmasq split resolver.
Sol adds independent input and forwarding restrictions before assigning
the Anchor TUN addresses. Only the synthetic observer is a transit target.
Off closes the tunnel and removes that table. The fixture retains its own
network policy. Its
control exception assumes one established TCP connection on the fixture
link. It exercises neither public internet reachability nor OS reboot,
network migration, automatic resolver provisioning or Android lockdown.

An Anchor must grant a specific paired client access. Match both ends against
the current signed device list and verified session. Bind the grant and
fresh tunnel key to that session. Invalidate authorization on disconnect,
revocation, device list changes, or reassignment. Keep the user's requested
mode separate from link health. A lost Anchor leaves public traffic blocked.
Only explicit off restores ordinary OS routing.

## Integration gates

- Keep the existing WireGuard peer /128 for Sol transport. Use a separate
  authenticated tunnel for transit and bind its assigned addresses to one
  authorized client. Require explicit outbound forwarding policy at the
  Anchor, no unsolicited inbound connections, local network access or
  public relay. Reject spoofed traffic.
- Preserve the personal /48 and private resolver. Capture both public IP
  families and DNS before activation. Retain an OS block across failure,
  teardown and reconnect. Exempt only control sockets needed for recovery.
- Linux currently creates a private TUN with optional split DNS. Verify
  atomic routing, firewall and resolver changes and rollback in isolated
  network namespaces before adding any privileged setup.
- Android currently allows IPv4 outside the VPN, excludes the entire app,
  and uses network DNS for public names. Verify socket-specific protection,
  dual-stack capture and fail-closed OS support before offering this mode.
  Test revocation, process death, captive portal, network handover, public
  UDP voice and private service access on hardware.
- Once those checks pass, show the selected Anchor, grant, health, consent
  and off action in Solnet on both platforms. Never label a proxy or the
  policy-only test as an active exit.

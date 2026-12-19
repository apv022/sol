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
SOL_EXIT_DISPOSABLE=1 scripts/install-exit-lab.sh /tmp/sol-lab
# Inside the disposable VM only, as root with a trusted private copy
PATH=/tmp/sol-lab:$PATH /tmp/sol-lab/exit-netns-fixture.sh
SOL_EXIT_DROP_HOST=1 PATH=/tmp/sol-lab:$PATH /tmp/sol-lab/exit-netns-fixture.sh
```

The installer requires a new directory. The tagged daemon also requires
SOL_EXIT_DISPOSABLE=1, root and a network namespace distinct from PID 1.
SOL_EXIT_CONTROL selects the on-link control interface. SOL_EXIT_UPLINK
selects the Anchor output. SOL_EXIT_ALLOW4 and SOL_EXIT_ALLOW6 must name
one observer /32 and /128. Forwarding for both families must already be on.
The fixture supplies these settings. Never install this build over normal Sol.

The fixture sets up three network namespaces and limits Anchor forwarding
to the synthetic observer. It pairs the daemons, rejects grant before local enablement, uses the
Devices API on localhost for Anchor enablement and client selection, requests an exit before
and after a one-use grant, and checks the source at the observer for both
address families, TCP, UDP and DNS. More-specific direct routes must fail
closed. It checks private Home during transit and after revocation. Killing
and restarting the client must leave the kernel guard installed until Off.
The second run kills the Anchor instead. Both runs switch the fixture
resolver to an IPv6 upstream and check the observer again. A combined
restart is not covered by these independent tests. Recovered consent
must never be inferred from an old grant.
Exit 77 means a prerequisite is missing. Discard the VM after the test.

The fixture supplies forwarding and a loopback dnsmasq split resolver.
The authorized Anchor installs scoped masquerading for the trial and
removes it on teardown. A conflicting default must roll back the TUN with
the guard still up. Reconnect requires a new grant over the surviving
session to the same Anchor. It keeps the drop policy throughout.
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

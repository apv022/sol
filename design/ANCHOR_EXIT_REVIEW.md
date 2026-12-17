# Internet via Anchor — policy review

The candidate policy in internal/daemon/solnet_exit_policy_test.go is isolated. It does
not advertise an exit, install routes, or enable forwarding. Solnet only
remains the default.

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

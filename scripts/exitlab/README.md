# Managed exit and DNS recovery lab

Run only in a fresh, offline Linux VM. The scripts replace guest units, edit
guest accounts and networking, and kill guest processes. Use throwaway
identities and an in-memory root filesystem. Never attach a real NIC,
installed disk, host socket or shared directory. Destroy the VM afterwards.

## Prepare the image

Use Debian 13 with systemd 257, networkd, resolved (stub symlink in
/etc/resolv.conf), logind with PAM login, NetworkManager and nmcli, D-Bus,
Polkit, Python 3 with PyGObject and GIO, bash, util-linux, coreutils,
iproute2, nftables, dnsmasq, tcpdump, kmod and busybox with httpd.
Include tun, veth, bridge, IPv6, network namespaces, conntrack, nftables
and NAT kernel support. The original run used 6.12.117+deb13-cloud-amd64.
Provide user and other with matching primary groups and IDs 1000 and
1001. Include dnsmasq and tcpdump accounts or leave 104 and 105 free.
Do not grant users special Polkit rights.

From the Sol source root, build the test payload into a local staging
directory. Copy its contents into the new image before boot.

```sh
set -eu
image=$(mktemp -d)
mkdir -p "$image/host/bin" "$image/etc/systemd/system"
for pkg in cmd/sol cmd/sol-netd scripts/exitprobe; do
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$image/host/bin/${pkg##*/}" "./$pkg"
done
cp packaging/systemd/sol-*@.* scripts/exitlab/lab.service "$image/etc/systemd/system/"
cp scripts/exitlab/managed.sh "$image/host/"
install -m755 scripts/exitlab/guest-init "$image/deskrun"
```

Make the payload root-owned inside the image, with executable binaries.
Boot the resulting initramfs with systemd as PID 1. For example, set
KERNEL and INITRD to the guest kernel and the completed image.

```sh
qemu-system-x86_64 -accel tcg -cpu max -m 2304 -smp 2 -nodefaults \
  -serial stdio -display none -nic none -no-reboot -kernel "$KERNEL" \
  -initrd "$INITRD" -append 'console=ttyS0 systemd.firstboot=no systemd.show_status=error systemd.unit=lab.service sol.disposable=1 sol.stress=1 quiet panic=-1'
```

Omit sol.stress=1 for the separate crash and switch tests. Both modes
restart the client helper on the original transport twice and again after
WireGuard takes over. Stress also kills it during an nft read at the
start of the actual switch. No observed switch or missed injection is
inconclusive. A serial log must contain MOVE_EVENT, the applicable
SOLO or BOTH check, KILLED_DURING_NFT for stress, and FIXTURE_RESULT.
Guest results and captures live in /host/out/full. Keep raw logs private.
Only export redacted evidence, never credentials, pairing data or keys.

## What to check

* Look for FAIL and SKIP even when a later probe works. FRESH uses new
  names on UDP and TCP. The regular probe also covers repeated lookups,
  HTTP and UDP over IPv4 and IPv6. Keep the three-second DNS limit.
  Record any transient loss during a crash separately from recovery.
* MOVED, RECOVERY and REPEAT require automatic recovery. ADMIN compares
  the daemon PID via local status and checks the guard. Inspect the
  upstream observers, WINDOW, PRIVATE and SCOPE for direct traffic,
  leaked private questions and changes to the private ~sol domain.
* H01 and H02 exercise a synthetic private service before and after the
  operator offers the subnet. L30 through L32 test revocation, blocked
  retries and a new grant. L50 compares routes, rules, firewall, link
  names, src_valid_mark and resolv.conf with the pre-exit snapshot.
  S1 and P1 check ordinary connectivity and private DNS after Off.

The client uses a real NetworkManager bridge and resolved stub with
the cache disabled. The Anchor uses static links retained by networkd.
Each node has a separate network namespace. They share one systemd,
D-Bus and logind, so the guest gives the two service sockets distinct
names and simulates a foreground PAM session. Only the helper restarts
automatically in this test. It does not reproduce a physical DHCP
renewal, desktop permission dialog, Android VPN or package upgrade.

## Isolate the test server

For a separate control without any Sol service, replace /deskrun with
executable control.sh in a fresh image, copy control.py to /host and
boot with the same disposable flags. It uses two namespaces, resolved
and the old exitprobe server. A proxy alternates replies without and
with an EDNS OPT record. The TCP case forces upstream fallback with a
truncated UDP response. Each step resets resolved's server features,
then queries the stub over UDP and TCP. Look for CONTROL_END and compare
each pair of results. This diagnostic prints failures for comparison.

On systemd 257 the first question after forced fallback returned
SERVFAIL with the old answer and succeeded with OPT. The paired lab
now returns OPT for EDNS queries by default. Add sol.legacydns=1 to
the paired guest only to reproduce the old server behaviour. This
changes the synthetic responder only. Do not reset a host resolver.

## Managed service replacement and rollback

Use a fresh disposable image. Stage the paired executables sol and
sol-netd from a compatible earlier managed build under /host/old/ and
the candidate under /host/new/. Keep the four packaged units unchanged
and place executable update-guest at /deskrun. Replace sol.stress=1 with
sol.updates=1. Require PACKAGE_RESULT=0 and every PASS line including
three cleanup checks. Inspect the PID, UID and capability lines.

The test initializes one identity, verifies Off, stops all service units,
installs the new pair, restarts the main service and rolls back to the
previous pair. It compares running executables, identity, socket ownership,
routing rules, routes, firewall state, forwarding flags and resolver
symlink. It runs without a login or a connected exit. A live tunnel
upgrade, a release installer and pre-service migration need their own
tests. Do not mix different versions of the two executables.

## Private resolver fixture

Use the disposable Debian image described above without any attached NIC.
Use the normal getty login program, a free tty1, an empty
`/etc/NetworkManager/dnsmasq.d`, D-Bus, Polkit and logind. Install the
test build as `/usr/bin/sol` in the image. Copy `dns-backends` to
`/runlab` and run it as the root service on the serial console after those
three services have started. Add both `sol.disposable=1` and
`sol.dnsfixture=1` to the test kernel command line. The script refuses
to run without both. Never run this script on a normal installation.
It changes accounts, getty, resolver files and networking in the RAM disk.

The script creates its own synthetic uplink and upstream query log. The
unprivileged daemon starts from the active tty1 login. Expect
`DNS_RESULT=0`, user mode for plain upstream, external and mixed DNS,
the expected private address and an unchanged public answer with both
supported backends, automatic teardown after a guard change and no private
queries at the synthetic upstream. Route and resolver snapshots must match
after Off. Destroy the VM after reading the serial result.

For the user-mode web check set `SOL_TEST_FIREFOX` to a Linux Firefox binary
and run `go test -count=1 -v ./internal/e2e -run '^TestSolnetPrivateManagement$'`
from the repository root. The test opens a registered loopback origin with
a disposable profile, checks arrival at the paired service, rejects an
untrusted origin and verifies withdrawal.

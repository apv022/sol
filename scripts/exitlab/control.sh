#!/bin/bash
# Independent systemd-resolved control. Boot this instead of the paired test in a fresh VM.
set -eu
grep -qw 'systemd.unit=lab.service' /proc/cmdline || exit 2
grep -qw 'sol.disposable=1' /proc/cmdline || exit 2
[ "$(id -u)" = 0 ] || exit 77
export PATH=/host/bin:/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C
modprobe veth
systemctl stop NetworkManager systemd-resolved
ip netns add anc-client
ip netns add labserver
ip link add test0 type veth peer name dns0
ip link set test0 netns anc-client
ip link set dns0 netns labserver
for ns in anc-client labserver; do ip -n "$ns" link set lo up; done
ip -n anc-client addr add 192.168.50.2/24 dev test0
ip -n labserver addr add 192.168.50.1/24 dev dns0
ip -n anc-client link set test0 up
ip -n labserver link set dns0 up
mkdir -p /run/systemd/system/systemd-resolved.service.d /run/systemd/resolved.conf.d
printf '[Service]\nNetworkNamespacePath=/run/netns/anc-client\n' >/run/systemd/system/systemd-resolved.service.d/guest.conf
printf '[Resolve]\nCache=no\nFallbackDNS=\n' >/run/systemd/resolved.conf.d/10-lab.conf
systemctl daemon-reload
ip netns exec labserver env EXITPROBE_DNS=127.0.0.10 EXITPROBE_LEGACY_DNS=1 exitprobe public >/tmp/control.log 2>&1 &
backend=$!
ip netns exec labserver python3 -S /host/control.py >/tmp/responses 2>&1 &
pid=$!
trap 'kill "$pid" "$backend"' EXIT
systemctl reset-failed systemd-resolved || true
systemctl restart systemd-resolved
n(){ ip netns exec anc-client "$@"; }
n resolvectl dns test0 192.168.50.1
n resolvectl domain test0 '~.'
n resolvectl default-route test0 yes
for flow in udp tcp; do
 if [ "$flow" = tcp ]; then touch /tmp/tc; else rm -f /tmp/tc; fi
 for reply in plain opt plain opt; do
  if [ "$reply" = opt ];then touch /tmp/opt;else rm -f /tmp/opt;fi
  n resolvectl reset-server-features
  echo CONTROL_STEP "$flow" "$reply"
  n exitprobe dns 127.0.0.53 first.lab.test || true
  n exitprobe dns-tcp 127.0.0.53 second.lab.test || true
 done
done
cat /tmp/responses
echo CONTROL_END

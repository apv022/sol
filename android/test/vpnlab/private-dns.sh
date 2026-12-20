#!/usr/bin/env bash
# "Go node + emulated shell" lab for Android private-mode DNS (not Android evidence).
#
# A real `sol` node runs as its own uid in a network namespace with SOL_ANDROID_SHELL=1, so it
# takes its interface from solnet-vpn.sock exactly as on a phone. vpnshell plays SolnetVpn: it
# creates the TUN, configures it as Android configures a private-mode VPN (the device's /128,
# only the /48 routed, the node's resolver as DNS, IPv4 left outside) and hands the descriptor
# over. Android's per-uid VPN routing is emulated with a uid rule: the node's uid uses the main
# table (Sol is excluded from its own VPN), every other uid looks up the VPN table first and falls
# through to main. Two synthetic networks, "wifi" and "cell", each have their own resolver; a
# network change moves the default route and rewrites dns-servers as NetDns.write does.
#
#   sudo android/test/vpnlab/private-dns.sh /path/to/sol /path/to/vpnshell OUTDIR
#
# Exit 0 when every check passes; each check prints PASS or FAIL. Needs root, ip, dnsmasq, dig.
set -uo pipefail
SOL=$1 SHELLBIN=$2 OUT=$3
UID_NODE=10123
mkdir -p "$OUT"
tmp=$(mktemp -d /tmp/and-lab.XXXX)
chmod 755 "$tmp"
fails=0
pass() { echo "PASS $*" | tee -a "$OUT/result"; }
failc() { echo "FAIL $*" | tee -a "$OUT/result"; fails=$((fails+1)); }
cleanup() {
  [ -n "${node_pid:-}" ] && kill "$node_pid" 2>/dev/null
  for p in ${dns_pids:-}; do kill "$p" 2>/dev/null; done
  sleep 0.5
  for ns in and-phone and-wifi and-cell; do ip netns del "$ns" 2>/dev/null; done
  rm -rf "$tmp"
}
trap cleanup EXIT
: >"$OUT/result"
for ns in and-phone and-wifi and-cell; do ip netns add "$ns"; ip -n "$ns" link set lo up; done
ip link add and-wl type veth peer name and-wlr
ip link set and-wl netns and-phone; ip link set and-wlr netns and-wifi
ip link add and-ce type veth peer name and-cer
ip link set and-ce netns and-phone; ip link set and-cer netns and-cell
ip -n and-phone addr add 192.168.77.2/24 dev and-wl; ip -n and-phone link set and-wl up
ip -n and-wifi addr add 192.168.77.1/24 dev and-wlr; ip -n and-wifi link set and-wlr up
ip -n and-phone addr add 10.77.0.2/24 dev and-ce; ip -n and-phone link set and-ce up
ip -n and-cell addr add 10.77.0.1/24 dev and-cer; ip -n and-cell link set and-cer up
ip -n and-phone route add default via 192.168.77.1
# Public names on both networks: one small answer, and big.test with 100 A records (about 1.6 KB).
hosts=""; for i in $(seq 1 100); do hosts="$hosts --host-record=big.test,198.18.8.$i"; done
for side in wifi:192.168.77.1 cell:10.77.0.1; do
  ns=and-${side%%:*} ip=${side#*:}
  ip netns exec "$ns" dnsmasq --keep-in-foreground --no-resolv --no-hosts --bind-interfaces \
    --listen-address="$ip" --port=53 --address=/example.test/198.18.7.7 --pid-file="$tmp/$ns.pid" \
    --log-facility="$tmp/$ns.dns.log" --log-queries --edns-packet-max=4096 $hosts &
  dns_pids="${dns_pids:-} $!"
done
sleep 1
D=$tmp/phone
mkdir -p "$D" "$tmp/files"; chown -R $UID_NODE:$UID_NODE "$tmp/phone" "$tmp/files"
printf '192.168.77.1\n' >"$D/dns-servers"; chown $UID_NODE "$D/dns-servers"
asnode() { ip netns exec and-phone setpriv --reuid $UID_NODE --regid $UID_NODE --clear-groups \
  env HOME="$tmp/files" SOL_ANDROID_SHELL=1 SOL_DNS_SERVERS_FILE="$D/dns-servers" "$@"; }
asnode "$SOL" init --dir "$D" --name Lab --device phone --ui 127.0.0.1:37771 --files "$tmp/files/drive" >/dev/null || { echo "init failed"; exit 1; }
asnode "$SOL" run --dir "$D" >"$OUT/node.log" 2>&1 &
node_pid=$!
for i in $(seq 1 40); do asnode "$SOL" status --dir "$D" >/dev/null 2>&1 && break; sleep 0.5; done
asnode "$SOL" do --dir "$D" --json sol.solnet.set --state on --system on --proxy 0 >"$OUT/set.json" 2>&1
asnode "$SOL" do --dir "$D" --json sol.solnet.status >"$OUT/status-before.json"
jget() { grep -o "\"$1\": *\"[^\"]*\"" "$2" | head -1 | sed 's/.*: *"\(.*\)"/\1/'; }
addr=$(jget address "$OUT/status-before.json"); prefix=$(jget prefix "$OUT/status-before.json"); res=$(jget dns "$OUT/status-before.json")
[ -n "$addr" ] && [ -n "$prefix" ] && [ -n "$res" ] || { echo "no Solnet status"; cat "$OUT/status-before.json"; exit 1; }
echo "address=$addr prefix=$prefix resolver=$res" | tee "$OUT/addrs"
setup="ip -6 addr add $addr/128 dev \$TUN nodad && ip link set \$TUN mtu 1280 up && ip -6 route add $prefix dev \$TUN table 100 && ip -6 route add $res/128 dev \$TUN table 100 2>/dev/null; ip rule add uidrange $UID_NODE-$UID_NODE lookup main pref 90; ip -6 rule add uidrange $UID_NODE-$UID_NODE lookup main pref 90; ip -6 rule add lookup 100 pref 100"
ip netns exec and-phone "$SHELLBIN" -sock "$D/solnet-vpn.sock" -tun and-vpn0 -uid $UID_NODE \
  -setup "$setup" -json '{"dns":["192.168.77.1"]}' >"$OUT/handoff.txt" 2>&1
cat "$OUT/handoff.txt"
grep -q '"ok":true' "$OUT/handoff.txt" && pass "handoff accepted" || failc "handoff: $(cat "$OUT/handoff.txt")"
sleep 1
q() { ip netns exec and-phone timeout 12 dig +time=4 +tries=1 "$@" 2>&1; }
# 1. public name through the VPN resolver (forwarded upstream)
r=$(q @"$res" example.test A); echo "$r" >"$OUT/q1-example-wifi.txt"
grep -q '198.18.7.7' <<<"$r" && pass "public name via resolver on wifi" || failc "public name via resolver on wifi"
# 2. large answer with a stub that offers a big EDNS buffer (as Android's resolver does)
r=$(q @"$res" big.test A +bufsize=4096 +ignore); echo "$r" >"$OUT/q2-big-udp.txt"
if grep -q 'status: NOERROR' <<<"$r" && grep -q 'flags:.* tc' <<<"$r"; then pass "oversized answer comes back truncated (TC), not dropped"
elif grep -q '198.18.8.' <<<"$r"; then pass "oversized answer delivered"
else failc "oversized answer dropped (no reply)"; fi
# 3. the same name with the usual TC -> TCP retry
r=$(q @"$res" big.test A +bufsize=4096); echo "$r" >"$OUT/q3-big-tcp-retry.txt"
[ "$(grep -c '198.18.8.' <<<"$r")" -ge 100 ] && pass "large answer complete via TCP retry" || failc "large answer via TCP retry"
# 4. DNS over TCP directly
r=$(q @"$res" example.test A +tcp); echo "$r" >"$OUT/q4-tcp.txt"
grep -q '198.18.7.7' <<<"$r" && pass "DNS over TCP to the resolver" || failc "DNS over TCP to the resolver"
# 5. a TCP port that is not DNS (Private DNS probes 853): refused at once, not black-holed
start=$(date +%s%N)
ip netns exec and-phone timeout 6 bash -c "exec 3<>/dev/tcp/$res/853" 2>"$OUT/q5-853.txt"; rc=$?
ms=$(( ($(date +%s%N)-start)/1000000 ))
echo "rc=$rc ms=$ms" >>"$OUT/q5-853.txt"
[ $rc -ne 0 ] && [ $ms -lt 2000 ] && pass "port 853 refused in ${ms}ms" || failc "port 853 not refused (rc=$rc, ${ms}ms)"
# 6. network change: wifi gone, cell default, dns-servers rewritten as NetDns.write does
ip -n and-phone route del default via 192.168.77.1
ip -n and-phone link set and-wl down
ip -n and-phone route add default via 10.77.0.1
printf '10.77.0.1\n' >"$D/dns-servers.tmp" && mv "$D/dns-servers.tmp" "$D/dns-servers"; chown $UID_NODE "$D/dns-servers"
asnode "$SOL" network-changed --dir "$D" cellular >/dev/null 2>&1
start=$(date +%s%N)
r=$(q @"$res" example.test A); echo "$r" >"$OUT/q6-after-change.txt"
ms=$(( ($(date +%s%N)-start)/1000000 ))
grep -q '198.18.7.7' <<<"$r" && pass "public name after wifi->cell change (${ms}ms)" || failc "public name after wifi->cell change: $(grep -o 'status: [A-Z]*\|timed out' <<<"$r" | head -1) (${ms}ms)"
cp "$tmp/and-wifi.dns.log" "$OUT/wifi-dns.log" 2>/dev/null; cp "$tmp/and-cell.dns.log" "$OUT/cell-dns.log" 2>/dev/null
# 7. .sol names still answered by the node itself
r=$(q @"$res" home.sol AAAA); echo "$r" >"$OUT/q7-home-sol.txt"
grep -q "$res" <<<"$r" && pass "home.sol answered locally" || failc "home.sol"
# 8. IPv4 traffic of apps stays outside the VPN (allowFamily): route lookup as an app uid
ip netns exec and-phone ip route get 198.18.7.7 >"$OUT/q8-route.txt"
grep -q 'dev and-ce' "$OUT/q8-route.txt" && pass "app IPv4 not captured in private mode" || failc "app IPv4 route: $(cat "$OUT/q8-route.txt")"
asnode "$SOL" do --dir "$D" --json sol.solnet.status >"$OUT/status-after.json"
echo "fails=$fails" | tee -a "$OUT/result"
exit $fails

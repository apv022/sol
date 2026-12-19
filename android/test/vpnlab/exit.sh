#!/usr/bin/env bash
# "Go node + emulated shell" lab for Internet via Anchor on Android (not Android evidence).
#
# Three network namespaces: and-phone (the phone: a real `sol` node with SOL_ANDROID_SHELL=1 and
# SOL_ANDROID_VPN=2, built with -tags sol_android_exit, plus `vpnshell -follow` playing the
# shell's VpnService reconcile loop), and-anchor (a disposable Linux Anchor, the same binary,
# using the Linux Anchor layer), and and-inet (the synthetic internet: a router for the phone's
# "wifi" and "cell" networks and the Anchor's uplink, and the observer's DNS, TCP and UDP
# services on 203.0.113.0/24 and 2001:db8:53::/64). tcpdump on and-inet is the observer: every
# packet to an observer address is logged with its source, so a packet from one of the phone's
# own addresses while the exit is on is a leak.
#
# Android's per-uid VPN routing is emulated with uid rules: the node and the shell (uid 0, Sol's
# app) use the main table; apps (uid 10200) look up the VPN table first. Apps send DNS to the
# resolver explicitly (Android gives them the VPN's DNS server).
#
#   sudo android/test/vpnlab/exit.sh SOL VPNSHELL OUTDIR
set -uo pipefail
SOL=$1 SHELLBIN=$2 OUT=$3
APP=10200
mkdir -p "$OUT"; : >"$OUT/result"
# Minimal VMs mount devtmpfs without udev's links; nft -f - reads /dev/stdin.
[ -e /dev/stdin ] || { ln -sf /proc/self/fd /dev/fd; ln -sf /proc/self/fd/0 /dev/stdin; ln -sf /proc/self/fd/1 /dev/stdout; ln -sf /proc/self/fd/2 /dev/stderr; }
tmp=$(mktemp -d /tmp/and-exit.XXXX); chmod 755 "$tmp"
fails=0
pass() { echo "PASS $*" | tee -a "$OUT/result"; }
failc() { echo "FAIL $*" | tee -a "$OUT/result"; fails=$((fails+1)); }
note() { echo "---- $*" | tee -a "$OUT/result"; }
cleanup() {
  for p in ${pids:-}; do kill "$p" 2>/dev/null; done
  [ -n "${phone_pid:-}" ] && kill "$phone_pid" 2>/dev/null
  [ -n "${anchor_pid:-}" ] && kill "$anchor_pid" 2>/dev/null
  [ -n "${shell_pid:-}" ] && kill "$shell_pid" 2>/dev/null
  sleep 1
  for ns in and-phone and-anchor and-inet; do ip netns del "$ns" 2>/dev/null; done
}
trap cleanup EXIT
for ns in and-phone and-anchor and-inet; do ip netns add $ns; ip -n $ns link set lo up; done
link() { ip link add "$1" type veth peer name "$3"; ip link set "$1" netns "$2"; ip link set "$3" netns "$4"; ip -n "$2" link set "$1" up; ip -n "$4" link set "$3" up; }
link and-wl and-phone and-wlr and-inet
link and-ce and-phone and-cer and-inet
link and-au and-anchor and-aur and-inet
a4() { ip -n "$1" addr add "$3" dev "$2"; }
a6() { ip -n "$1" -6 addr add "$3" dev "$2" nodad; }
a4 and-phone and-wl 192.168.77.2/24; a6 and-phone and-wl 2001:db8:77::2/64
a4 and-inet and-wlr 192.168.77.1/24; a6 and-inet and-wlr 2001:db8:77::1/64
a4 and-phone and-ce 10.77.0.2/24;    a6 and-phone and-ce 2001:db8:78::2/64
a4 and-inet and-cer 10.77.0.1/24;    a6 and-inet and-cer 2001:db8:78::1/64
a4 and-anchor and-au 198.51.100.2/24; a6 and-anchor and-au 2001:db8:51::2/64
a4 and-inet and-aur 198.51.100.1/24;  a6 and-inet and-aur 2001:db8:51::1/64
for a in 203.0.113.53/32 203.0.113.80/32; do a4 and-inet lo $a; done
for a in 2001:db8:53::53/128 2001:db8:53::80/128; do a6 and-inet lo $a; done
ip netns exec and-inet sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
ip netns exec and-anchor sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
ip -n and-phone route add default via 192.168.77.1
ip -n and-phone -6 route add default via 2001:db8:77::1
ip -n and-anchor route add default via 198.51.100.1
ip -n and-anchor -6 route add default via 2001:db8:51::1
# The synthetic internet: DNS, TCP echo, UDP echo; the observer logs every packet to them.
ip netns exec and-inet dnsmasq --keep-in-foreground --no-resolv --no-hosts --bind-interfaces \
  --listen-address=203.0.113.53 --listen-address=2001:db8:53::53 --address=/example.test/203.0.113.80 \
  --address=/example.test/2001:db8:53::80 --pid-file="$tmp/dns.pid" --log-facility="$tmp/inet-dns.log" --log-queries &
pids="$!"
for addr in 203.0.113.80 '[2001:db8:53::80]'; do
  fam=4; [[ $addr == \[* ]] && fam=6
  ip netns exec and-inet socat TCP$fam-LISTEN:80,bind=$addr,fork,reuseaddr SYSTEM:'echo OBSERVER-OK' 2>/dev/null &
  pids="$pids $!"
  ip netns exec and-inet socat UDP$fam-RECVFROM:7,bind=$addr,fork EXEC:'/bin/cat' 2>/dev/null &
  pids="$pids $!"
done
ip netns exec and-inet tcpdump -i any -nn -l -q 'host 203.0.113.53 or host 203.0.113.80 or host 2001:db8:53::53 or host 2001:db8:53::80' >"$OUT/observer.txt" 2>/dev/null &
pids="$pids $!"
mkdir -p /etc/netns/and-anchor; printf 'nameserver 203.0.113.53\n' >/etc/netns/and-anchor/resolv.conf
sleep 1
PH=$tmp/phone AN=$tmp/anchor
mkdir -p "$PH" "$AN"
printf '203.0.113.53\n' >"$PH/dns-servers"
ph() { ip netns exec and-phone env HOME="$tmp" SOL_ANDROID_SHELL=1 SOL_ANDROID_VPN=2 SOL_DNS_SERVERS_FILE="$PH/dns-servers" "$@"; }
an() { ip netns exec and-anchor env HOME="$tmp" "$@"; }
phone() { ph "$SOL" do --dir "$PH" --json "$@"; }
anchor() { an "$SOL" do --dir "$AN" --json "$@"; }
an "$SOL" init --dir "$AN" --name Lab --device anchor --listen 198.51.100.2:35001 --ui 127.0.0.1:37771 --files "$tmp/af" >/dev/null
ph "$SOL" init --dir "$PH" --join --device phone --listen 0.0.0.0:35002 --ui 127.0.0.1:37772 --files "$tmp/pf" >/dev/null
start_anchor() { ip netns exec and-anchor env HOME="$tmp" "$SOL" run --dir "$AN" >>"$OUT/anchor.log" 2>&1 & anchor_pid=$!; for i in $(seq 1 60); do an "$SOL" status --dir "$AN" >/dev/null 2>&1 && break; sleep 0.5; done; }
start_phone() { ip netns exec and-phone env HOME="$tmp" SOL_ANDROID_SHELL=1 SOL_ANDROID_VPN=2 SOL_DNS_SERVERS_FILE="$PH/dns-servers" "$SOL" run --dir "$PH" >>"$OUT/phone.log" 2>&1 & phone_pid=$!; for i in $(seq 1 60); do ph "$SOL" status --dir "$PH" >/dev/null 2>&1 && break; sleep 0.5; done; }
start_anchor; start_phone
anchor sol.devices.set --device anchor --anchor on >/dev/null
link_=$(an "$SOL" invite --dir "$AN" --join)
ph "$SOL" pair --dir "$PH" "$link_" >/dev/null || { echo "pair failed"; exit 1; }
aid=$(an "$SOL" status --dir "$AN" | sed -n 's/^device.*(\(.*\))$/\1/p')
cid=$(ph "$SOL" status --dir "$PH" | sed -n 's/^device.*(\(.*\))$/\1/p')
echo "anchor=$aid phone=$cid" >"$OUT/ids"
anchor sol.solnet.set --state on --proxy 0 >/dev/null
mkdir "$tmp/site"; echo PRIVATE-SERVICE-OK >"$tmp/site/index.html"
an busybox httpd -f -p 127.0.0.1:8383 -h "$tmp/site" & pids="$pids $!"
an "$SOL" service add web 8383 --http --dir "$AN" >/dev/null
# Android's per-uid VPN routing: Sol (uid 0 here) uses main, apps the VPN table first.
for f in -4 -6; do ip -n and-phone $f rule add uidrange 0-0 lookup main pref 90; ip -n and-phone $f rule add lookup 100 pref 100; done
FLUSH="ip -4 route flush table 100 2>/dev/null; ip -6 route flush table 100 2>/dev/null"
PRIV="$FLUSH; ip -6 addr add \$ADDR/128 dev \$TUN nodad && ip link set \$TUN mtu 1280 up && ip -6 route add \$PREFIX dev \$TUN table 100"
EXIT="$FLUSH; ip addr add \$LOCAL4/32 dev \$TUN && ip -6 addr add \$ADDR/128 dev \$TUN nodad && ip link set \$TUN mtu 1280 up && ip route add default dev \$TUN table 100 && ip -6 route add default dev \$TUN table 100"
ip netns exec and-phone "$SHELLBIN" -follow -sol "$SOL" -dir "$PH" -setup-private "$PRIV" -setup-exit "$EXIT" -teardown "$FLUSH" >>"$OUT/shell.log" 2>&1 &
shell_pid=$!
phone sol.solnet.set --state on --system on --proxy 0 >"$OUT/phone-set.json"
st() { phone sol.solnet.status; }
wait_for() { local what=$1 i; for i in $(seq 1 ${2:-60}); do eval "$what" >/dev/null 2>&1 && return 0; sleep 0.5; done; return 1; }
wait_for 'st | grep -q "\"attached\": *\"private\""' 60 && pass "private VPN attached by the shell" || failc "private VPN not attached: $(st | grep -A4 '"vpn"' | tr -d '\n ')"
res=$(st | grep -o '"dns": *"[^"]*"' | head -1 | sed 's/.*: *"\(.*\)"/\1/')
asaddr=$(anchor sol.solnet.status | grep -o '"address": *"[^"]*"' | head -1 | sed 's/.*: *"\(.*\)"/\1/')
echo "resolver=$res anchor_solnet=$asaddr" >>"$OUT/ids"
app() { ip netns exec and-phone setpriv --reuid $APP --regid $APP --clear-groups "$@"; }
obs_mark() { wc -l <"$OUT/observer.txt"; }
obs_since() { tail -n +"$(( $1 + 1 ))" "$OUT/observer.txt"; }
PHONE_RE='(192\.168\.77\.2|10\.77\.0\.2|2001:db8:77::2|2001:db8:78::2)\.[0-9]+ >'
ANCHOR_RE='(198\.51\.100\.2|2001:db8:51::2)\.[0-9]+ >'
web4() { app timeout 8 curl -s --http0.9 -4 http://203.0.113.80/ 2>/dev/null; }
web6() { app timeout 8 curl -s --http0.9 -6 'http://[2001:db8:53::80]/' 2>/dev/null; }
udp4() { echo PING4 | app timeout 4 socat -T2 - UDP4:203.0.113.80:7 2>/dev/null; }
udp6() { echo PING6 | app timeout 4 socat -T2 - 'UDP6:[2001:db8:53::80]:7' 2>/dev/null; }
dns() { app timeout 8 dig +time=3 +tries=1 +short @"$res" example.test "$1" 2>/dev/null; }
priv() { app timeout 10 curl -s -g "http://[$asaddr]:8383/" 2>/dev/null; }

note "private mode (System routing only)"
m=$(obs_mark)
[ "$(web4)" = OBSERVER-OK ] && pass "private: public IPv4 works" || failc "private: public IPv4"
[ "$(dns A)" = 203.0.113.80 ] && pass "private: public name via the resolver" || failc "private: public name"
sleep 1; obs_since "$m" | grep -Eq "$PHONE_RE" && pass "private: public traffic leaves directly from the phone (expected)" || failc "private: observer saw no direct phone traffic"
wait_for '[ "$(priv)" = PRIVATE-SERVICE-OK ]' 30 && pass "private: Anchor's shared service over Solnet" || failc "private: shared service over Solnet"

note "exit on"
anchor sol.solnet.exit --operation offer >"$OUT/offer.json" 2>&1 || failc "offer: $(cat "$OUT/offer.json")"
anchor sol.solnet.exit --operation authorize --device "$cid" >"$OUT/authorize.json" 2>&1 || failc "authorize: $(cat "$OUT/authorize.json")"
# Under TCG emulation on a loaded host the first WireGuard handshake can miss the controller's
# 8 s deadline ("the tunnel never answered"); a first "on" that fails rolls back, so try again.
for try in 1 2 3; do
  phone sol.solnet.exit --operation on --device "$aid" >"$OUT/exit-on.json" 2>&1 && break
  note "exit on attempt $try failed: $(head -c 200 "$OUT/exit-on.json")"
  sleep 2
done
grep -q '"state": *"active"' "$OUT/exit-on.json" && pass "exit on accepted (attempt $try)" || failc "exit on: $(head -c 400 "$OUT/exit-on.json")"
st >"$OUT/status-exit-on.json"
grep -q '"attached": *"exit"' "$OUT/status-exit-on.json" && pass "exit-mode VPN attached" || failc "exit-mode VPN not attached"
grep -q '"state": *"active"' "$OUT/status-exit-on.json" && pass "exit state active" || failc "exit state: $(grep -o '"state": *"[^"]*"\|"reason": *"[^"]*"' "$OUT/status-exit-on.json" | tr '\n' ' ')"
m=$(obs_mark)
[ "$(web4)" = OBSERVER-OK ] && pass "exit: public IPv4 TCP through the Anchor" || failc "exit: public IPv4 TCP"
[ "$(web6)" = OBSERVER-OK ] && pass "exit: public IPv6 TCP through the Anchor" || failc "exit: public IPv6 TCP"
[ "$(udp4)" = PING4 ] && pass "exit: public IPv4 UDP" || failc "exit: public IPv4 UDP"
[ "$(udp6)" = PING6 ] && pass "exit: public IPv6 UDP" || failc "exit: public IPv6 UDP"
[ "$(dns A)" = 203.0.113.80 ] && [ "$(dns AAAA)" = 2001:db8:53::80 ] && pass "exit: public names through the Anchor's resolver" || failc "exit: public names"
[ "$(priv)" = PRIVATE-SERVICE-OK ] && pass "exit: private service still on Solnet" || failc "exit: private service"
sleep 1; obs_since "$m" >"$OUT/obs-exit.txt"
grep -Eq "$PHONE_RE" "$OUT/obs-exit.txt" && failc "exit: LEAK, observer saw the phone's own address: $(grep -E "$PHONE_RE" "$OUT/obs-exit.txt" | head -3)" || pass "exit: observer saw no packet from the phone's own addresses"
grep -Eq "$ANCHOR_RE" "$OUT/obs-exit.txt" && pass "exit: observer saw the Anchor's addresses" || failc "exit: observer never saw the Anchor"
grep -Eq '2001:db8:51::2\.[0-9]+ > 2001:db8:53::53\.53' "$OUT/obs-exit.txt" || grep -Eq '198\.51\.100\.2\.[0-9]+ > 203\.0\.113\.53\.53' "$OUT/obs-exit.txt" && pass "exit: DNS reached the observer from the Anchor" || failc "exit: DNS not seen from the Anchor"

note "Anchor lost (killed): fail closed"
kill -9 "$anchor_pid"; wait_for '! kill -0 '"$anchor_pid" 20 && pass "Anchor process gone" || failc "Anchor still running"; anchor_pid=
wait_for 'st | grep -q "\"state\": *\"blocked\""' 60 && pass "exit state blocked after Anchor loss" || failc "not blocked: $(st | grep -o '"state": *"[^"]*"' | tr '\n' ' ')"
m=$(obs_mark)
[ -z "$(web4)" ] && [ -z "$(web6)" ] && pass "lost: public TCP blocked" || failc "lost: public TCP got through"
[ -z "$(udp4)" ] && pass "lost: public UDP blocked" || failc "lost: UDP got through"
[ -z "$(dns A)" ] && pass "lost: public names fail (no fallback to the phone's resolver)" || failc "lost: a public name resolved"
sleep 1; obs_since "$m" | grep -Eq "$PHONE_RE" && failc "lost: LEAK from the phone's own address" || pass "lost: observer saw no packet from the phone"
note "Anchor back"
start_anchor
wait_for 'st | grep -q "\"state\": *\"active\""' 120 && pass "exit reconnected by itself" || failc "no reconnect: $(st | grep -o '"state": *"[^"]*"\|"reason": *"[^"]*"' | tr '\n' ' ')"
[ "$(web4)" = OBSERVER-OK ] && pass "back: public IPv4 through the Anchor" || failc "back: public IPv4"

note "phone node killed: the shell keeps the capture"
kill -9 "$phone_pid"; wait_for '! kill -0 '"$phone_pid" 20 && pass "phone node process gone" || failc "phone node still running"; phone_pid=
m=$(obs_mark)
[ -z "$(web4)" ] && [ -z "$(web6)" ] && pass "node dead: public TCP blocked" || failc "node dead: public traffic got through"
sleep 1; obs_since "$m" | grep -Eq "$PHONE_RE" && failc "node dead: LEAK" || pass "node dead: observer saw no packet from the phone"
ip -n and-phone link show | grep -q 'and-vpn' && pass "node dead: VPN interface still held by the shell" || failc "node dead: interface gone"
start_phone
wait_for 'grep -q "hand-again" "$OUT/shell.log"' 60 && pass "node back: the shell handed its kept exit interface again" || failc "node back: no hand-again in the shell log"
wait_for 'st | grep -q "\"state\": *\"active\""' 120 && pass "node back: exit restored after the shell handed the interface again" || failc "node back: $(st | grep -o '"attached": *"[^"]*"\|"state": *"[^"]*"\|"reason": *"[^"]*"' | tr '\n' ' ')"
[ "$(web4)" = OBSERVER-OK ] && pass "node back: public IPv4 through the Anchor" || failc "node back: public IPv4"

note "network change: wifi -> cell during exit"
m=$(obs_mark)
ip -n and-phone route del default via 192.168.77.1; ip -n and-phone -6 route del default via 2001:db8:77::1
ip -n and-phone link set and-wl down
ip -n and-phone route add default via 10.77.0.1; ip -n and-phone -6 route add default via 2001:db8:78::1
printf '203.0.113.53\n' >"$PH/dns-servers.tmp"; mv "$PH/dns-servers.tmp" "$PH/dns-servers"
ph "$SOL" network-changed --dir "$PH" cellular >/dev/null 2>&1
wait_for '[ "$(web4)" = OBSERVER-OK ]' 90 && pass "cell: public IPv4 through the Anchor again" || failc "cell: no traffic after the change: $(st | grep -o '"state": *"[^"]*"\|"reason": *"[^"]*"' | tr '\n' ' ')"
sleep 1; obs_since "$m" | grep -Eq "$PHONE_RE" && failc "change: LEAK from the phone's own address: $(obs_since "$m" | grep -E "$PHONE_RE" | head -2)" || pass "change: observer saw no packet from the phone"

note "explicit Off"
phone sol.solnet.exit --operation off >"$OUT/exit-off.json" 2>&1 && pass "exit off accepted" || failc "exit off: $(head -c 300 "$OUT/exit-off.json")"
wait_for 'st | grep -q "\"attached\": *\"private\""' 60 && pass "off: back to the private VPN" || failc "off: $(st | grep -A4 '"vpn"' | tr -d '\n ')"
m=$(obs_mark)
[ "$(web4)" = OBSERVER-OK ] && pass "off: public IPv4 works directly" || failc "off: public IPv4"
[ "$(dns A)" = 203.0.113.80 ] && pass "off: public names via the phone's resolver again" || failc "off: public names"
sleep 1; obs_since "$m" | grep -Eq '10\.77\.0\.2\.[0-9]+ >' && pass "off: traffic leaves directly from the phone (cell) as before" || failc "off: no direct traffic seen"
[ "$(priv)" = PRIVATE-SERVICE-OK ] && pass "off: private service on Solnet" || failc "off: private service"

note "System routing off"
phone sol.solnet.set --system off >/dev/null
wait_for '! ip -n and-phone link show | grep -q and-vpn' 30 && pass "system off: no VPN interface left" || failc "system off: interface left: $(ip -n and-phone -br link | grep and-vpn)"
[ "$(web4)" = OBSERVER-OK ] && pass "system off: normal networking" || failc "system off: public IPv4"
st >"$OUT/status-final.json"
cp "$tmp/inet-dns.log" "$OUT/" 2>/dev/null
echo "fails=$fails" | tee -a "$OUT/result"
exit $fails

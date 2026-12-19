#!/bin/dash
# Sol exit drill with actual TUN and signed paired devices. Never run the worker in the host namespace.
set -eu
skip() { echo "exit fixture unavailable: $*" >&2; exit 77; }

net=$(readlink /proc/self/ns/net)
mnt=$(readlink /proc/self/ns/mnt)
if [ "${1:-}" != "--isolated-worker" ]; then
    [ "$(uname -s)" = Linux ] || skip "requires Linux"
    for tool in unshare ip nft sol exitprobe links dnsmasq busybox timeout sysctl mount; do
        command -v "$tool" >/dev/null || skip "missing $tool"
    done
    [ "$(id -u)" = 0 ] || skip "requires an authorized disposable Linux root runner"
    if ! unshare --mount --propagation private --net true; then
        skip "mount/network namespaces not permitted"
    fi
    exec timeout 205 unshare --mount --propagation private --net "$0" --isolated-worker "$net" "$mnt"
fi
[ "$#" = 3 ] && [ -n "$2" ] && [ -n "$3" ] &&
    [ "$net" != "$2" ] && [ "$mnt" != "$3" ] || exit 2

# ip netns uses /run/netns. Isolate the directory before creating handles.
mount -t tmpfs -o mode=0755 tmpfs /run
mkdir /run/netns
[ -d /etc/netns ] || skip "need /etc/netns"
mount -t tmpfs tmpfs /etc/netns
mkdir /etc/netns/client
printf "nameserver 198.18.0.53\noptions timeout:1 attempts:1\n" >/etc/netns/client/resolv.conf
export SOL_EXIT_DISPOSABLE=1 SOL_EXIT_CONTROL=cu SOL_EXIT_UPLINK=ao
export SOL_EXIT_ALLOW4=198.18.0.53/32 SOL_EXIT_ALLOW6=2001:db8:53::53/128
umask 077
tmp=$(mktemp -d)
cleanup() {
    for name in client anchor; do
        if [ -f "$tmp/$name/sol.log" ]; then
            ip netns exec "$name" sol stop --dir "$tmp/$name" >/dev/null 2>&1 || :
        fi
    done
    for pid in ${dns_pid:-} ${web_pid:-} ${observer_pid:-}; do kill "$pid" 2>/dev/null || :; done
    for ns in client anchor observer; do ip netns del "$ns" 2>/dev/null || :; done
    rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
for ns in client anchor observer; do
    ip netns add "$ns"
    ip -n "$ns" link set lo up
done
pair() {
    ip link add "$1" type veth peer name "$3"
    ip link set "$1" netns "$2"
    ip link set "$3" netns "$4"
    ip -n "$2" link set "$1" up
    ip -n "$4" link set "$3" up
}
addr() {
    ip -n "$1" addr add "$3" dev "$2"
    ip -n "$1" -6 addr add "$4" dev "$2" nodad
}
pair cu client au anchor
pair ao anchor oa observer
pair cd client od observer
addr client cu 192.0.2.1/30 2001:db8:1::1/64
addr anchor au 192.0.2.2/30 2001:db8:1::2/64
addr anchor ao 198.51.100.1/30 2001:db8:2::1/64
addr observer oa 198.51.100.2/30 2001:db8:2::2/64
addr client cd 203.0.113.1/30 2001:db8:3::1/64
addr observer od 203.0.113.2/30 2001:db8:3::2/64
addr observer lo 198.18.0.53/32 2001:db8:53::53/128
ip -n anchor route add 198.18.0.53/32 via 198.51.100.2
ip -n anchor -6 route add 2001:db8:53::53/128 via 2001:db8:2::2
ip -n client route add default via 203.0.113.2 metric 500
ip -n client -6 route add default via 2001:db8:3::2 metric 500
ip netns exec anchor sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
ip netns exec anchor nft -f - <<'NFT'
table inet test_exit {
    chain input {
        type filter hook input priority filter; policy accept;
        iifname "sole0" drop
    }
    chain forward {
        type filter hook forward priority filter; policy drop;
        ct state established,related oifname "sole0" accept
        iifname "sole0" oifname "ao" ip saddr 10.90.0.2 ip daddr 198.18.0.53 accept
        iifname "sole0" oifname "ao" ip6 saddr fd90::2 ip6 daddr 2001:db8:53::53 accept
    }

}
NFT
ip netns exec observer exitprobe observe >"$tmp/observer" 2>&1 &
observer_pid=$!
for i in 1 2 3 4 5;do grep -q READY "$tmp/observer" && break; sleep 1;done
c(){ ip netns exec client "$@"; }
# Establish conntrack before the underlying paired TCP session opens.
c nft -f - <<'NFT'
table inet track {
 chain output {
  type filter hook output priority filter; policy accept;
  ct state established counter
 }
}
NFT
c exitprobe direct
a(){ ip netns exec anchor "$@"; }
client(){ c sol do --dir "$tmp/client" --json "$@"; }
anchor(){ a sol do --dir "$tmp/anchor" --json "$@"; }
a sol init --dir "$tmp/anchor" --name Demo --device anchor --listen 192.0.2.2:35001 --ui 127.0.0.1:37777 --files "$tmp/af" > /dev/null
c sol init --dir "$tmp/client" --join --device phone --listen 192.0.2.1:35002 --ui 127.0.0.1:37777 --files "$tmp/cf" >/dev/null
a sol start --dir "$tmp/anchor"
c sol start --dir "$tmp/client"
anchor sol.devices.set --device anchor --anchor on >/dev/null
link=$(a sol invite --dir "$tmp/anchor" --join)
c sol pair --dir "$tmp/client" "$link" >/dev/null
unset link
aid=$(a sol status --dir "$tmp/anchor" |sed -n 's/^device.*(\(.*\))$/\1/p')
cid=$(c sol status --dir "$tmp/client" |sed -n 's/^device.*(\(.*\))$/\1/p')
[ "${#aid}" = 52 ] && [ "${#cid}" = 52 ] || exit 1
client sol.solnet.set --state on --system on --proxy 0 >"$tmp/state"
dns=$(sed -n 's/.*"dns": *"\([^"]*\)".*/\1/p' "$tmp/state")
[ -n "$dns" ]
# Local split DNS with systemd-resolved absent. Links also needs the
# localhost subdomain handling that Firefox and Chromium provide natively.
printf 'server=/sol/%s\n' "$dns" >"$tmp/split.conf"
start_dns() {
ip netns exec client dnsmasq --keep-in-foreground --user=root --group=root --no-resolv --no-hosts --bind-interfaces --listen-address=127.0.0.1 --interface=lo --conf-file="$tmp/split.conf" --address=/localhost/127.0.0.1 --server="$1" &
dns_pid=$!
sleep 1
kill -0 "$dns_pid"
}
start_dns 198.18.0.53
printf 'nameserver 127.0.0.1\noptions timeout:1 attempts:1\n' >/etc/netns/client/resolv.conf
home() {
    c timeout 12 links -source http://home.sol/ > "$tmp/home"
    grep -q '<title>Sol</title>' "$tmp/home"
    echo 'PASS direct browser Home through split DNS and private TUN, SOCKS off'
}
anchor sol.solnet.set --state on --proxy 0 >/dev/null
if client sol.solnet.exit --operation on --device "$aid"; then exit 1;fi
echo 'PASS no unapproved exit'
if anchor sol.solnet.exit --operation grant --device "$cid"; then exit 1; fi
if client sol.solnet.exit --operation enable; then exit 1; fi
a exitprobe enable
echo 'PASS only an explicitly enabled local Anchor may grant transit'
start_exit() {
    anchor sol.solnet.exit --operation grant --device "$cid"
    c env SOL_TEST_ANCHOR="$aid" exitprobe on
    first=$(wc -l < "$tmp/observer")
    c exitprobe tunnel
    # Check every observer entry including resolver requests, not only echo replies.
    tail -n "+$((first+1))" "$tmp/observer" > "$tmp/seen"
    grep -q 'udp 53 from 198.51.100.1$' "$tmp/seen"
    grep -q 'tcp 53 from 2001:db8:2::1$' "$tmp/seen"
    if grep -Ev ' from (198\.51\.100\.1|2001:db8:2::1)$' "$tmp/seen"; then exit 1; fi
    client sol.solnet.exit --operation status | grep -q '"handshake":"recent"'
    anchor sol.solnet.exit --operation status | grep -q '"mode":"serving"'
    a nft list table inet sol_transit >/dev/null
    echo 'PASS only Anchor sources at DNS and traffic observer'
}
blocked() {
    c ip route get 198.18.0.53 | grep -q cd
    c ip -6 route get 2001:db8:53::53 | grep -q cd
    before=$(wc -l < "$tmp/observer")
    c exitprobe blocked
    [ "$before" = "$(wc -l < "$tmp/observer")" ]
    c nft list chain inet sol_guard output
    [ "$(c nft list chain inet sol_guard output|grep -Ec 'counter packets [1-9][0-9]* bytes [1-9][0-9]* drop')" = 2 ]
    echo 'PASS observer received zero packets with both direct routes available'
}
off() {
    client sol.solnet.exit --operation off
    if c nft list table inet sol_guard >/dev/null 2>&1; then exit 1; fi
    if c ip link show sole0 >/dev/null 2>&1; then exit 1; fi
    c exitprobe direct
    echo 'PASS explicit Off'
}
mkdir "$tmp/site"
echo PRIVATE_GIT_TEST >"$tmp/site/index.html"
a busybox httpd -f -p 127.0.0.1:8383 -h "$tmp/site" &
web_pid=$!
a sol service add git 8383 --http --dir "$tmp/anchor"
sleep 1
home
c timeout 12 links -source http://git.anchor.sol/ >"$tmp/site-result"
grep -q PRIVATE_GIT_TEST "$tmp/site-result"
c exitprobe landing
echo 'PASS portless git.anchor.sol over split DNS redirects to an isolated origin'
a sol service remove git --dir "$tmp/anchor"
c timeout 8 links -source http://git.anchor.sol/ >"$tmp/removed" 2>/dev/null || :
if grep -q PRIVATE_GIT_TEST "$tmp/removed"; then exit 1; fi
home
echo 'PASS removed service refused with cached name'
# Force a capture failure after guard installation. Direct defaults still exist.
c ip route add default via 203.0.113.2 metric 10
anchor sol.solnet.exit --operation grant --device "$cid"
if client sol.solnet.exit --operation on --device "$aid"; then exit 1; fi
if c ip link show sole0 >/dev/null 2>&1; then exit 1; fi
blocked
c ip route del default via 203.0.113.2 metric 10
off
echo 'PASS conflicting default rolled back capture under guard'
start_exit
home
kill "$dns_pid"
wait "$dns_pid" || :
start_dns 2001:db8:53::53
first=$(wc -l < "$tmp/observer")
c exitprobe tunnel
home
tail -n "+$((first+1))" "$tmp/observer" > "$tmp/restarted"
grep -q 'udp 53 from 2001:db8:2::1$' "$tmp/restarted"
if grep -Ev ' from (198\.51\.100\.1|2001:db8:2::1)$' "$tmp/restarted"; then exit 1; fi
echo 'PASS resolver restart with IPv6 upstream stayed behind Anchor'
# More-specific OS routes must not bypass the guard, even with a healthy exit.
c ip route add 198.18.0.53/32 via 203.0.113.2
c ip -6 route add 2001:db8:53::53/128 via 2001:db8:3::2
blocked
c ip route del 198.18.0.53/32 via 203.0.113.2
c ip -6 route del 2001:db8:53::53/128 via 2001:db8:3::2
c exitprobe tunnel
echo 'PASS forced bypass blocked, healthy tunnel recovered'
anchor sol.solnet.exit --operation off
if a nft list table inet sol_transit >/dev/null 2>&1; then exit 1; fi
sleep 1
client sol.solnet.exit --operation status | grep -q blocked
blocked
home
if client sol.solnet.exit --operation reconnect --device "$aid"; then exit 1; fi
blocked
anchor sol.solnet.exit --operation enable
anchor sol.solnet.exit --operation grant --device "$cid"
client sol.solnet.exit --operation reconnect --device "$aid"
c exitprobe tunnel
echo 'PASS same-session guarded recovery required a new host grant'
off
start_exit
if [ "${SOL_EXIT_DROP_HOST:-0}" = 1 ]; then
    # Use a fresh pair so the client still has its original authenticated
    # session and the host can be lost without a simultaneous client crash.
    hostpid=$(a sol status --dir "$tmp/anchor" --json | sed -n 's/^  "pid": *\([0-9]*\),$/\1/p')
    [ -n "$hostpid" ] && [ "$hostpid" -gt 1 ] && ip netns pids anchor | grep -qx "$hostpid" || exit 1
    [ "/proc/$hostpid/exe" -ef "$(command -v sol)" ] || exit 1
    kill -KILL "$hostpid"
    sleep 2
    client sol.solnet.exit --operation status | grep -q blocked
    blocked
    off
    echo 'PASS lost Anchor did not silently restore direct traffic'
    exit 0
fi
# Abrupt loss of the whole client daemon, with the old direct path intact.
pid=$(c sol status --dir "$tmp/client" --json | sed -n 's/^  "pid": *\([0-9]*\),$/\1/p')
[ -n "$pid" ] && [ "$pid" -gt 1 ] && ip netns pids client | grep -qx "$pid" || exit 1
[ "/proc/$pid/exe" -ef "$(command -v sol)" ] || exit 1
kill -KILL "$pid"
sleep 1
blocked
c sol start --dir "$tmp/client"
client sol.solnet.exit --operation status | grep -q blocked
blocked
off
echo 'PASS Sol client crash and restart held the guard until Off'

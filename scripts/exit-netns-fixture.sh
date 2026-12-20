#!/bin/sh
# Paired lab for Internet via Anchor (design/ANCHOR_EXIT_REVIEW.md). Run it only as root inside a
# disposable VM with its own kernel (IPv6, TUN, nftables, conntrack, NAT): it builds synthetic
# networks out of network namespaces named anc-* and never touches a real network.
#
#   SOL_EXIT_DISPOSABLE=1 PATH=/dir/with/sol-and-exitprobe:$PATH exit-netns-fixture.sh OUTDIR [full|baseline]
#
# Topology (all addresses synthetic; 198.51.100.0/24, 203.0.113.0/24 and 2001:db8::/32 are
# documentation ranges standing in for the public internet):
#
#   anc-pub   public hosts 198.51.100.10/.20 + 2001:db8:100::10/::20 (HTTP :80, UDP echo :7),
#             authoritative DNS for lab.test on 198.51.100.53 / 2001:db8:100::53
#   anc-inet  the "internet" router between everything below
#   anc-wifi  the client's first uplink: NAT 192.168.50.0/24 + routed 2001:db8:c1::/64, dnsmasq 192.168.50.1
#   anc-cell  the client's second uplink: NAT 10.20.0.0/24 + routed 2001:db8:c2::/64, dnsmasq 10.20.0.1
#   anc-home  the Anchor's home router: NAT 192.168.1.0/24, routed 2001:db8:a1::/64 with inbound allowed
#             only to the Anchor's Sol port, dnsmasq + a LAN web server on 192.168.1.1/2001:db8:a1::1
#   anc-anchor the Anchor (Sol), plus a private lab subnet 10.77.0.0/24 to anc-pve (mock Proxmox HTTPS :8006)
#   anc-client the client laptop (Sol), on anc-wifi; later moved to anc-cell with a new resolv.conf
#   anc-peer  a second paired device of the same person on anc-cell, never authorized
#
# Observers: tcpdump on the client's uplink (in anc-wifi / anc-cell) and on the Anchor's uplink (in
# anc-home); the public hosts log the source of every request; nft counters on both ends.
# Results: OUTDIR/results.tsv (ID, PASS|FAIL|SKIP, what), evidence files beside it.
set -u
[ "${SOL_EXIT_DISPOSABLE:-}" = 1 ] || { echo "refusing: run only in a disposable VM (SOL_EXIT_DISPOSABLE=1)" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "needs root inside the disposable VM" >&2; exit 77; }
[ -d /proc/sys/net/ipv6 ] || { echo "needs a kernel with IPv6" >&2; exit 77; }
for t in ip nft tcpdump dnsmasq sol exitprobe busybox timeout; do
    command -v "$t" >/dev/null || { echo "missing $t" >&2; exit 77; }
done
OUT=${1:?usage: exit-netns-fixture.sh OUTDIR [full|baseline]}
MODE=${2:-full}
mkdir -p "$OUT"
T=$(mktemp -d /tmp/anc-lab.XXXXXX)
RES=$OUT/results.tsv
: >"$RES"
NSS="pub inet wifi cell home anchor pve client peer"
PIDS=""

log() { echo "[$(date +%T)] $*"; }
pass() { printf '%s\tPASS\t%s\n' "$1" "$2" >>"$RES"; log "PASS $1 $2"; }
fail() { printf '%s\tFAIL\t%s\n' "$1" "$2" >>"$RES"; log "FAIL $1 $2"; }
skip() { printf '%s\tSKIP\t%s\n' "$1" "$2" >>"$RES"; log "SKIP $1 $2"; }
n() { ns=$1; shift; ip netns exec "anc-$ns" "$@"; }
bg() { ns=$1; out=$2; shift 2; ip netns exec "anc-$ns" "$@" >"$out" 2>&1 & PIDS="$PIDS $!"; }
sdo() { ns=$1; shift; ip netns exec "anc-$ns" sol do --dir "$T/$ns" --json "$@"; }
exitop() { ns=$1; shift; sdo "$ns" sol.solnet.exit "$@"; }
jget() { exitprobe get "$1"; }
state() { exitop "$1" --operation status 2>/dev/null | jget state; }

cleanup() {
    for ns in client anchor peer; do
        [ -f "$T/$ns/sol.log" ] && cp "$T/$ns/sol.log" "$OUT/daemon-$ns.log"
    done
    for ns in client anchor peer; do
        [ -d "$T/$ns" ] && ip netns exec "anc-$ns" sol stop --dir "$T/$ns" >/dev/null 2>&1
    done
    for p in $PIDS; do kill "$p" 2>/dev/null; done
    sleep 1
    for ns in $NSS; do ip netns pids "anc-$ns" 2>/dev/null | xargs -r kill -9 2>/dev/null; ip netns del "anc-$ns" 2>/dev/null; done
    rm -rf "/etc/netns/anc-client" "/etc/netns/anc-anchor" "/etc/netns/anc-peer" "$T"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

# wait_until SECONDS CMD...: retry CMD every second.
wait_until() {
    w=$1; shift
    while [ "$w" -gt 0 ]; do
        "$@" >/dev/null 2>&1 && return 0
        sleep 1; w=$((w - 1))
    done
    return 1
}

link() { # link NS1 IF1 NS2 IF2
    ip link add "$2" type veth peer name "$4"
    ip link set "$2" netns "anc-$1"; ip link set "$4" netns "anc-$3"
    n "$1" ip link set "$2" up; n "$3" ip link set "$4" up
}
addr() { n "$1" ip addr add "$3" dev "$2"; [ -n "${4:-}" ] && n "$1" ip -6 addr add "$4" dev "$2" nodad; return 0; }

topology() {
    for ns in $NSS; do ip netns add "anc-$ns"; n "$ns" ip link set lo up; done
    for ns in inet wifi cell home anchor; do n "$ns" sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1; done
    # Internet core and public hosts.
    link inet i-pub pub p-inet
    addr inet i-pub 198.51.100.1/24 2001:db8:100::1/64
    for a in 198.51.100.10 198.51.100.20 198.51.100.53; do n pub ip addr add $a/24 dev p-inet; done
    for a in 2001:db8:100::10 2001:db8:100::20 2001:db8:100::53; do n pub ip -6 addr add $a/64 dev p-inet nodad; done
    n pub ip route add default via 198.51.100.1; n pub ip -6 route add default via 2001:db8:100::1
    # Three access networks: router <-> inet, router bridge for its LAN.
    for spec in "wifi w 1 203.0.113.1 203.0.113.2 f1 192.168.50.1/24 2001:db8:c1::1/64 2001:db8:c1::/64" \
                "cell l 5 203.0.113.5 203.0.113.6 f2 10.20.0.1/24 2001:db8:c2::1/64 2001:db8:c2::/64" \
                "home h 9 203.0.113.9 203.0.113.10 f3 192.168.1.1/24 2001:db8:a1::1/64 2001:db8:a1::/64"; do
        set -- $spec
        link inet "i-$1" "$1" "$2-inet"
        addr inet "i-$1" "$4/30" "2001:db8:$6::1/64"
        addr "$1" "$2-inet" "$5/30" "2001:db8:$6::2/64"
        n "$1" ip route add default via "$4"; n "$1" ip -6 route add default via "2001:db8:$6::1"
        n inet ip -6 route add "$9" via "2001:db8:$6::2"
        n "$1" ip link add "br-$2" type bridge; n "$1" ip link set "br-$2" up
        addr "$1" "br-$2" "$7" "$8"
        # NAT for IPv4; IPv6 routed, only answers come in (the home router opens the Anchor's Sol port).
        open=""
        [ "$1" = home ] && open='ip6 daddr 2001:db8:a1::10 meta l4proto { tcp, udp } th dport 35001 accept'
        n "$1" nft -f - <<NFT
table inet router {
    chain forward_lan { type filter hook forward priority filter; policy drop;
        ct state established,related accept
        iifname "br-$2" accept
        $open
    }
    chain nat_out { type nat hook postrouting priority srcnat; oifname "$2-inet" ip saddr != $5 masquerade; }
}
NFT
        bg "$1" "$OUT/dnsmasq-$1.log" dnsmasq --keep-in-foreground --no-resolv --no-hosts --bind-interfaces \
            --listen-address="${7%/*}" --server=198.51.100.53 --user=root --group=root --pid-file="$T/dnsmasq-$1.pid" --log-queries --log-facility=-
    done
    # Hosts on the LANs: the client (wifi, and a spare link on cell), the second device, the Anchor.
    attach() { # attach NS IF ROUTERNS BRIDGE
        ip link add "$2" type veth peer name "$2-p"; ip link set "$2" netns "anc-$1"; ip link set "$2-p" netns "anc-$3"
        n "$3" ip link set "$2-p" master "$4" up; n "$1" ip link set "$2" up
    }
    attach client c-wifi wifi br-w
    addr client c-wifi 192.168.50.2/24 2001:db8:c1::2/64
    n client ip route add default via 192.168.50.1; n client ip -6 route add default via 2001:db8:c1::1
    attach client c-cell cell br-l
    n client ip link set c-cell down
    attach peer k-cell cell br-l
    addr peer k-cell 10.20.0.3/24 2001:db8:c2::3/64
    n peer ip route add default via 10.20.0.1; n peer ip -6 route add default via 2001:db8:c2::1
    attach anchor a-up home br-h
    addr anchor a-up 192.168.1.10/24 2001:db8:a1::10/64
    n anchor ip route add default via 192.168.1.1; n anchor ip -6 route add default via 2001:db8:a1::1
    link anchor a-lab pve v-lab
    addr anchor a-lab 10.77.0.1/24; addr pve v-lab 10.77.0.20/24
    n pve ip route add default via 10.77.0.1
    # Strict reverse-path filtering on the client: the exit must still accept its control replies.
    n client sysctl -qw net.ipv4.conf.all.rp_filter=1 net.ipv4.conf.default.rp_filter=1 net.ipv4.conf.c-wifi.rp_filter=1
    mkdir -p /etc/netns/anc-client /etc/netns/anc-anchor /etc/netns/anc-peer
    printf 'nameserver 192.168.50.1\noptions timeout:1 attempts:2\n' >/etc/netns/anc-client/resolv.conf
    printf 'nameserver 192.168.1.1\n' >/etc/netns/anc-anchor/resolv.conf
    printf 'nameserver 10.20.0.1\n' >/etc/netns/anc-peer/resolv.conf
    # Synthetic services.
    EXITPROBE_HOSTS="198.51.100.10 198.51.100.20 2001:db8:100::10 2001:db8:100::20" EXITPROBE_DNS="198.51.100.53 2001:db8:100::53" \
        bg pub "$OUT/public.log" exitprobe public
    EXITPROBE_HOSTS="192.168.1.1 2001:db8:a1::1" bg home "$OUT/homelan.log" exitprobe public
    bg pve "$OUT/pve.log" exitprobe pve 10.77.0.20:8006
    wait_until 10 grep -q READY "$OUT/public.log"
}

# Observers. obs_start NAME NS IFACE / obs_stop NAME / leaks NAME (packets other than Sol's control
# connection with the Anchor, IPv6 link control and ARP).
obs_start() { n "$2" tcpdump -U -n -i "$3" -w "$OUT/$1.pcap" >"$OUT/$1.tcpdump.log" 2>&1 & eval "OBS_$1=$!"; sleep 1; }
obs_stop() { sleep 1; eval "kill \$OBS_$1" 2>/dev/null; sleep 1; }
# A leak is any packet to or from one of the client's own addresses on that uplink except Sol's
# own peer connections (ports 35001-35003 in this lab, plus ICMP errors about them), IPv6 link
# control (ND/MLD, incl. hop-by-hop) and ARP. Traffic of the other device on a shared LAN is not
# the client's.
SOLPORTS='portrange 35001-35003 or (icmp and icmp[30:2] >= 35001 and icmp[30:2] <= 35003)'
leaks() { # leaks NAME CLIENT4 CLIENT6
    tcpdump -tt -n -r "$OUT/$1.pcap" "(host $2 or host $3) and not arp and not icmp6 and not (ip6 and ip6[6] == 0) and not ($SOLPORTS)" 2>"$OUT/$1.read.log" >"$OUT/$1.all.txt" || { echo -1; return; }
    # Keep pre-On traffic for diagnosis. Count every packet from the command boundary,
    # including the transition before the daemon acknowledges activation.
    awk -v start="${4:-0}" '$1+0 >= start+0' "$OUT/$1.all.txt" >"$OUT/$1.leaks.txt" || { echo -1; return; }
    wc -l <"$OUT/$1.leaks.txt"
}
control() { tcpdump -n -r "$OUT/$1.pcap" 'host 2001:db8:a1::10 and port 35001' 2>/dev/null | wc -l; }
dump() {
    {
        echo "== client status"; exitop client --operation status
        echo "== anchor status"; exitop anchor --operation status
        echo "== client rules"; n client ip rule; n client ip -6 rule
        echo "== table 21327"; n client ip route show table 21327; n client ip -6 route show table 21327
        echo "== client links"; n client ip -br addr
        echo "== client nft"; n client nft list ruleset
        echo "== anchor nft"; n anchor nft list ruleset
        echo "== anchor links"; n anchor ip -br addr
        echo "== sessions"; sdo client sol.devices.list
        echo "== client log"; tail -n 60 "$T/client/sol.log"
        echo "== anchor log"; tail -n 60 "$T/anchor/sol.log"
    } >"$OUT/dump-$1.txt" 2>&1
}

# probe NAME: the client's traffic; expect_path NAME WANT4 WANT6 / expect_blocked NAME.
probe() { n client exitprobe probe >"$OUT/probe-$1.txt" 2>&1; cat "$OUT/probe-$1.txt"; }
expect_path() {
    f="$OUT/probe-$1.txt"
    grep -qx "http4 src=$2" "$f" && grep -qx "udp4 src=$2" "$f" && grep -qx "http6 src=$3" "$f" && grep -qx "udp6 src=$3" "$f" &&
        grep -qx "dns-udp ok" "$f" && grep -qx "dns-tcp ok" "$f" && grep -Eqx "name src=($2|$3)" "$f"
}
expect_blocked() { [ "$(grep -c ' ERR ' "$OUT/probe-$1.txt")" = 7 ]; }
pubmark() { wc -l <"$OUT/public.log"; }
pubsince() { tail -n "+$(($1 + 1))" "$OUT/public.log"; }

# snap NAME: everything Off must restore in the client.
snap() {
    {
        echo "== ip route"; n client ip route
        echo "== ip -6 route"; n client ip -6 route | grep -v expires
        echo "== ip rule"; n client ip rule
        echo "== ip -6 rule"; n client ip -6 rule
        echo "== nft"; n client nft list ruleset
        echo "== resolv.conf"; n client cat /etc/resolv.conf
        echo "== src_valid_mark"; n client cat /proc/sys/net/ipv4/conf/all/src_valid_mark
        echo "== links (sorted: a daemon restart recreates sol0 and changes the order)"; n client ip -o link show | awk '{print $2}' | sort
    } >"$OUT/snap-$1.txt" 2>&1
}

DIRECT4=203.0.113.2 DIRECT6=2001:db8:c1::2 CELL4=203.0.113.6 CELL6=2001:db8:c2::2
VIA4=203.0.113.10 VIA6=2001:db8:a1::10

sols() { # start the three daemons and pair them
    for spec in "anchor --name Demo --device anchor --listen [2001:db8:a1::10]:35001" "client --join --listen [::]:35002" "peer --join --listen [::]:35003"; do
        set -- $spec; ns=$1; shift
        n "$ns" sol init --dir "$T/$ns" "$@" --transport wg,direct --ui 127.0.0.1:37777 --files "$T/$ns-files" >"$OUT/init-$ns.log" 2>&1 || return 1
        n "$ns" sol start --dir "$T/$ns" >>"$OUT/init-$ns.log" 2>&1 || return 1
    done
    sdo anchor sol.devices.set --device anchor --anchor on >/dev/null || return 1
    for ns in client peer; do
        lnk=$(n anchor sol invite --dir "$T/anchor" --join) || return 1
        n "$ns" sol pair --dir "$T/$ns" "$lnk" >>"$OUT/init-$ns.log" 2>&1 || return 1
    done
    AID=$(n anchor sol status --dir "$T/anchor" | sed -n 's/^device.*(\(.*\))$/\1/p')
    CID=$(n client sol status --dir "$T/client" | sed -n 's/^device.*(\(.*\))$/\1/p')
    PID_=$(n peer sol status --dir "$T/peer" | sed -n 's/^device.*(\(.*\))$/\1/p')
    [ "${#AID}" = 52 ] && [ "${#CID}" = 52 ] && [ "${#PID_}" = 52 ]
}
online() { [ "$(sdo "$1" sol.devices.list | exitprobe get "[id=$2].online")" = true ]; }
daemon_pid() { n "$1" sol status --dir "$T/$1" --json | sed -n 's/^  "pid": *\([0-9]*\),$/\1/p'; }

log "building the topology"
topology
# Exercise both host policies and a container-style jump. Explicit denies
# must still win before any per-client exception.
for family in ip ip6; do
    denied=198.51.100.20
    [ "$family" = ip ] || denied=2001:db8:100::20
    n anchor nft -f - <<NFT || exit 1
table $family filter {
    chain DOCKER-USER {
        $family daddr $denied tcp dport 80 drop
        return
    }
    chain FORWARD {
        type filter hook forward priority filter; policy drop;
        jump DOCKER-USER
        iifname "docker0" accept
    }
}
NFT
done
n anchor nft list ruleset >"$OUT/host-before"
n client exitprobe fetch http://198.51.100.20/ >/dev/null &&
    n client exitprobe fetch 'http://[2001:db8:100::20]/' >/dev/null || exit 1
probe direct >/dev/null
if expect_path direct $DIRECT4 $DIRECT6; then pass L00 "lab: direct client traffic leaves via its own uplink (v4 NAT $DIRECT4, v6 $DIRECT6), DNS via LAN resolver"; else fail L00 "lab topology: $(tr '\n' ';' <"$OUT/probe-direct.txt")"; exit 1; fi

if ! sols; then fail L01 "starting and pairing the Sol daemons (see init-*.log)"; exit 1; fi
if wait_until 90 online client "$AID" && wait_until 60 online peer "$AID"; then pass L01 "three daemons paired; client and second device connected to the Anchor"; else fail L01 "sessions did not come up"; exit 1; fi

if [ "$MODE" = baseline ]; then
    # 6536e56: the normal build has no exit at all.
    out=$(exitop client --operation status 2>&1); echo "$out" >"$OUT/baseline-exit-status.txt"
    out2=$(sdo client sol.solnet.status 2>&1); echo "$out2" >"$OUT/baseline-solnet-status.txt"
    if echo "$out" | grep -qi 'not_implemented\|no action\|not found'; then pass B01 "baseline: sol.solnet.exit unavailable in the normal build ($(echo "$out" | head -c 120 | tr '\n' ' '))"; else fail B01 "baseline exit status: $out"; fi
    if echo "$out2" | grep -q '"exit"'; then fail B02 "baseline status has an exit object"; else pass B02 "baseline: sol.solnet.status reports no exit"; fi
    if grep -q FAIL "$RES"; then exit 1; fi
    exit 0
fi

# Solnet on both (private /48 + .sol names stay reachable during exit).
sdo anchor sol.solnet.set --state on --proxy 0 >/dev/null
sdo client sol.solnet.set --state on --system on --proxy 0 >"$OUT/client-solnet.json"
mkdir -p "$T/site"; echo PRIVATE_SITE_OK >"$T/site/index.html"
bg anchor "$OUT/site.log" busybox httpd -f -p 127.0.0.1:8383 -h "$T/site"
n anchor sol service add web 8383 --http --dir "$T/anchor" >/dev/null
SOLDNS=$(jget dns <"$OUT/client-solnet.json")
ANCHOR_SOLNET=$(sdo client sol.solnet.status | jget "devices[id=$AID].address")
ANCHOR_HOST=$(sdo client sol.solnet.status | jget "devices[id=$AID].host")
private_ok() {
    n client exitprobe fetch "http://[$ANCHOR_SOLNET]:8383/" | grep -q PRIVATE_SITE_OK &&
        [ "$(n client exitprobe dns "$SOLDNS" "$ANCHOR_HOST")" = "$ANCHOR_SOLNET" ]
}
if wait_until 60 private_ok; then pass L02 "Solnet system mode: client reaches the Anchor's private service on its /48 address; $ANCHOR_HOST resolves via $SOLDNS"; else fail L02 "Solnet private path not working before exit (dns=$SOLDNS addr=$ANCHOR_SOLNET)"; fi
snap before

# --- Authorization -------------------------------------------------------------------------
st=$(exitop client --operation status); echo "$st" >"$OUT/status-client-initial.json"
if [ "$(echo "$st" | jget available)" = true ] && [ "$(echo "$st" | jget mode)" = off ]; then pass A00 "normal build reports the Linux exit available, mode off"; else fail A00 "status: $st"; fi
if exitop client --operation on --device "$PID_" >"$OUT/a01.txt" 2>&1; then fail A01 "a non-Anchor device was accepted as an exit"; elif grep -q "not an Anchor" "$OUT/a01.txt"; then pass A01 "an ordinary paired device cannot be an exit (client refuses it)"; else fail A01 "unexpected: $(cat "$OUT/a01.txt")"; fi
if exitop client --operation offer >"$OUT/a02.txt" 2>&1; then fail A02 "a non-Anchor device offered the exit"; else pass A02 "a device without the signed Anchor role cannot offer an exit: $(head -c 100 "$OUT/a02.txt")"; fi
if exitop client --operation on --device "$AID" >"$OUT/a03.txt" 2>&1; then fail A03 "exit on before the Anchor's local enablement"; else
    snap a03; if diff -u "$OUT/snap-before.txt" "$OUT/snap-a03.txt" >"$OUT/a03.diff"; then pass A03 "Anchor without local enablement refuses; the failed on rolled back exactly"; else fail A03 "refused, but state changed (a03.diff)"; fi; fi
exitop anchor --operation offer >"$OUT/offer.json" 2>&1 || fail A04 "offer failed: $(cat "$OUT/offer.json")"
if exitop client --operation on --device "$AID" >"$OUT/a04.txt" 2>&1; then fail A04 "exit on without per-client authorization"; else
    snap a04; if diff -u "$OUT/snap-before.txt" "$OUT/snap-a04.txt" >"$OUT/a04.diff" && ! n anchor ip link show solx0 >/dev/null 2>&1; then pass A04 "enabled Anchor refuses an unauthorized client ($(head -c 80 "$OUT/a04.txt" | tr '\n' ' ')); nothing changed on either side"; else fail A04 "refused, but state changed"; fi; fi
exitop anchor --operation authorize --device "$CID" >/dev/null
if exitop peer --operation on --device "$AID" >"$OUT/a05.txt" 2>&1; then fail A05 "the unauthorized second device got the exit"; else pass A05 "a paired but unauthorized device is refused while another is authorized"; fi

# Routing resources owned by other services must survive both failed On and explicit Off.
n client ip rule add pref 21321 to 192.0.2.42/32 lookup main || exit 1
snap foreign
if exitop client --operation on --device "$AID" >"$OUT/busy.txt" 2>&1; then
    fail A06 "accepted occupied routing priority"
else
    exitop client --operation off >/dev/null || exit 1
    snap refused
    if diff -u "$OUT/snap-foreign.txt" "$OUT/snap-refused.txt" >"$OUT/busy.diff"; then
        pass A06 "foreign routing rule preserved on refusal and Off"
    else fail A06 "refusal disturbed existing network state"; fi
fi
n client ip rule del pref 21321 to 192.0.2.42/32 lookup main || exit 1

# --- Active exit -----------------------------------------------------------------------------
obs_start wifi1 wifi c-wifi-p; obs_start home1 home a-up-p
m=$(pubmark)
start=$(date +%s.%N)
echo "$start" >"$OUT/on-start"
if exitop client --operation on --device "$AID" >"$OUT/on.json" 2>&1 && [ "$(jget state <"$OUT/on.json")" = active ]; then pass E00 "authorized client: exit on -> active ($(jget tunnel.address4 <"$OUT/on.json"), handshake $(jget handshake <"$OUT/on.json"))"; else fail E00 "on failed: $(cat "$OUT/on.json")"; obs_stop wifi1; obs_stop home1; exit 1; fi
# "on" can race the client's session upgrade (direct -> wg); the tunnel then moves to the new
# session behind the guard. Wait for traffic to cross (the observers keep recording meanwhile, so a
# fallback during the move would still show up in E02/E03), and record how long that took.
t0=$(date +%s)
wait_until 90 sh -c "ip netns exec anc-client exitprobe probe | grep -qx 'udp4 src=$VIA4'"
echo "settled after $(($(date +%s) - t0)) s" >"$OUT/settle-active.txt"
grep -h "exit:" "$T/client/sol.log" >>"$OUT/settle-active.txt" 2>/dev/null
probe active >/dev/null
dump active
obs_stop wifi1; obs_stop home1
if expect_path active $VIA4 $VIA6; then pass E01 "v4+v6 HTTP/TCP, UDP, DNS/UDP, DNS/TCP and name lookup all leave via the Anchor (public hosts saw $VIA4 / $VIA6; $(head -1 "$OUT/settle-active.txt"))"; else fail E01 "probe: $(tr '\n' ';' <"$OUT/probe-active.txt")"; [ -n "${LAB_FAILFAST:-}" ] && exit 1; fi
pubsince "$m" >"$OUT/public-active.txt"
if ! grep -Ev " from ($VIA4|$VIA6)( |\$)" "$OUT/public-active.txt" | grep -q . && grep -q '^dns-udp .* from' "$OUT/public-active.txt"; then pass E02 "public observer: every request (incl. DNS at the authoritative server) came from the Anchor's side; none from the client's uplink"; else fail E02 "public observer saw other sources (public-active.txt)"; fi
lk=$(leaks wifi1 192.168.50.2 2001:db8:c1::2 "$start"); ct=$(control wifi1)
if [ "$lk" = 0 ] && [ "$ct" -gt 0 ]; then pass E03 "client uplink observer: 0 packets besides Sol's own peer connections ($ct packets with the Anchor)"; else fail E03 "client uplink: $lk leaked packets (wifi1.leaks.txt), $ct control"; fi
hn=$(tcpdump -n -r "$OUT/home1.pcap" 'src host 192.168.1.10 and (dst host 198.51.100.10 or dst host 198.51.100.20)' 2>/dev/null | wc -l)
h6=$(tcpdump -n -r "$OUT/home1.pcap" 'src host 2001:db8:a1::10 and (dst host 2001:db8:100::10 or dst host 2001:db8:100::20)' 2>/dev/null | wc -l)
if [ "$hn" -gt 0 ] && [ "$h6" -gt 0 ]; then pass E04 "Anchor uplink observer: masqueraded flows from the Anchor's addresses to the public hosts ($hn v4, $h6 v6 packets)"; else fail E04 "Anchor uplink observer: v4 $hn v6 $h6"; fi
if online client "$AID" && n client ip rule | grep -q "not from all fwmark 0x534f4c31 lookup 21327"; then pass E05 "Sol control connection survives (Anchor online in the client; marked sockets bypass table 21327)"; else fail E05 "control connection or rules missing"; fi
if private_ok; then pass E06 "private /48 service and .sol name still work while exit is active"; else fail E06 "private path broken during exit"; fi
# Anchor policy: its LAN, its own addresses and control plane, the unauthorized home subnet.
blocked_url() { ! n client exitprobe fetch "$1" >/dev/null 2>&1; }
if blocked_url http://192.168.1.1/ && blocked_url "http://[2001:db8:a1::1]/" && blocked_url "http://[2001:db8:a1::10]:35001/" && blocked_url http://192.168.1.10:35001/ && blocked_url https://10.77.0.20:8006/ && blocked_url http://10.90.0.1:37777/; then
    pass E07 "Anchor blocks its home LAN (v4+v6), its own addresses and Sol ports, the not-granted home subnet, and its tunnel address except DNS"; else fail E07 "an Anchor-side private destination was reachable"; fi
if [ ! -s "$OUT/homelan.log" ] || ! grep -q from "$OUT/homelan.log"; then pass E08 "home LAN server saw no request"; else fail E08 "home LAN server saw: $(cat "$OUT/homelan.log")"; fi
# Spoofing: a forged source from the client's tunnel device never reaches the internet.
m=$(pubmark)
n client ip addr add 10.90.0.99/30 dev sole0 2>/dev/null
n client busybox timeout 3 sh -c 'echo spoof | busybox nc -u -s 10.90.0.99 198.51.100.20 7' >/dev/null 2>&1
n client ip addr del 10.90.0.99/30 dev sole0 2>/dev/null
sleep 1
if ! pubsince "$m" | grep -q '^udp'; then pass E09 "a forged source inside the tunnel is dropped by the Anchor"; else fail E09 "spoofed packet arrived: $(pubsince "$m")"; fi
# Unsolicited inbound: the home router tries to reach the client's tunnel address via the Anchor.
n home ip route add 10.90.0.0/24 via 192.168.1.10; n home ip -6 route add fd90::/48 via 2001:db8:a1::10
if ! n home exitprobe fetch http://10.90.0.2:37777/ >/dev/null 2>&1 && ! n home exitprobe fetch "http://[fd90::2]:37777/" >/dev/null 2>&1; then pass E10 "no unsolicited inbound to the client through the Anchor"; else fail E10 "inbound reached the client"; fi
n home ip route del 10.90.0.0/24 via 192.168.1.10; n home ip -6 route del fd90::/48 via 2001:db8:a1::10
# TunnelVision-style more specific routes on the client's network cannot steal traffic.
n client ip route add 0.0.0.0/1 via 192.168.50.1; n client ip route add 128.0.0.0/1 via 192.168.50.1
n client ip route add 198.51.100.0/24 via 192.168.50.1; n client ip -6 route add 2001:db8:100::/64 via 2001:db8:c1::1
probe pushed >/dev/null
n client ip route del 0.0.0.0/1 via 192.168.50.1; n client ip route del 128.0.0.0/1 via 192.168.50.1
n client ip route del 198.51.100.0/24 via 192.168.50.1; n client ip -6 route del 2001:db8:100::/64 via 2001:db8:c1::1
if expect_path pushed $VIA4 $VIA6; then pass E11 "more specific routes pushed into the client's main table (0/1, 128/1, the public /24 and /64) do not bypass the exit"; else fail E11 "pushed routes: $(tr '\n' ';' <"$OUT/probe-pushed.txt")"; fi
# Capture broken behind Sol's back: traffic is blocked, never direct.
n client ip route flush table 21327; n client ip -6 route flush table 21327
probe broken >/dev/null
if expect_blocked broken; then pass E12 "routing removed outside Sol: guard blocks everything (no direct fallback); status: $(exitop client --operation status | jget reason)"; else fail E12 "broken capture leaked: $(tr '\n' ';' <"$OUT/probe-broken.txt")"; fi
n client ip route replace default dev sole0 table 21327; n client ip -6 route replace default dev sole0 table 21327
exitop client --operation status >"$OUT/status-active.json"; exitop anchor --operation status >"$OUT/status-anchor-active.json"
n client nft list ruleset >"$OUT/client-ruleset-active.txt"; n anchor nft list ruleset >"$OUT/anchor-ruleset-active.txt"
n client ip rule >"$OUT/client-rules-active.txt"; n client ip -6 rule >>"$OUT/client-rules-active.txt"

if blocked_url http://198.51.100.20/ && blocked_url 'http://[2001:db8:100::20]/'; then
    pass F03 "explicit host denies take precedence on both families"
else fail F03 "bypassed DOCKER-USER"; fi
if n anchor nft list ruleset | grep -q 'sol_owner_.*_sol_exit_solx'; then pass F01 "active Anchor joined host firewall"; else fail F01 "missing Anchor exception"; fi

# --- Home LAN: explicitly offered subnets only --------------------------------------------------
pve_ok() { n client exitprobe fetch https://10.77.0.20:8006/ | grep -q "proxmox-mock src=10.77.0.1"; }
if [ "$(state client)" = active ] && ! pve_ok; then pass H01 "internet-only offer excludes private service"; else fail H01 "unexpected private access"; fi
exitop anchor --operation offer --subnets 10.77.0.0/24 --share_subnets all >/dev/null
if wait_until 40 pve_ok; then pass H02 "authorized exit receives mock Proxmox HTTPS on explicit offer"; else fail H02 "shared private service unavailable"; fi
if exitop peer --operation on --device "$AID" >/dev/null 2>&1 || n peer exitprobe fetch https://10.77.0.20:8006/ >/dev/null 2>&1; then fail H03 "unapproved sibling reached the exit or service"; else pass H03 "unapproved sibling denied"; fi
exitop anchor --operation offer >/dev/null
if wait_until 30 sh -c "! ip netns exec anc-client exitprobe fetch https://10.77.0.20:8006/ >/dev/null 2>&1" && wait_until 30 sh -c "[ \"\$(ip netns exec anc-client sol do --dir $T/client --json sol.solnet.exit --operation status | exitprobe get state)\" = active ]" && ! pve_ok; then
    pass H05 "owner stops offering the subnet (client still authorized): mock Proxmox unreachable, exit still active"; else fail H05 "home subnet reachable after the offer was withdrawn"; fi
exitop anchor --operation offer --subnets 10.77.0.0/24 --share_subnets all >/dev/null
if wait_until 40 pve_ok; then pass H04 "re-offering restores only the approved subnet"; else fail H04 "re-offering did not restore home access"; fi
if probe home >/dev/null && expect_path home $VIA4 $VIA6; then :; else fail H06 "exit broken after home changes"; fi

# --- Lifecycle -------------------------------------------------------------------------------
guard_drops() { n client nft list chain inet sol_exit guard_out | sed -n 's/.*counter packets \([0-9]*\).*drop.*/\1/p' | head -1; }
# Reuse Android's first tunnel source port to exercise existing NAT mappings.
fixed_dns() {
    [ "$(n client env EXITPROBE_REUSE_DNS=1 exitprobe dns 10.90.0.1 "$1.lab.test")" = "2001:db8:100::10" ]
}
if fixed_dns before; then pass L08 "fixed source DNS before restart"; else fail L08 "no DNS before restart"; fi
# Anchor loss.
APID=$(daemon_pid anchor)
obs_start wifi2 wifi c-wifi-p
d0=$(guard_drops)
kill -9 "$APID"
if wait_until 60 sh -c "[ \"\$(ip netns exec anc-client sol do --dir $T/client --json sol.solnet.exit --operation status | exitprobe get state)\" = blocked ]"; then :; fi
probe anchorloss >/dev/null
obs_stop wifi2
st=$(exitop client --operation status); echo "$st" >"$OUT/status-anchorloss.json"
lk=$(leaks wifi2 192.168.50.2 2001:db8:c1::2); d1=$(guard_drops)
if [ "$(echo "$st" | jget state)" = blocked ] && expect_blocked anchorloss && [ "$lk" = 0 ] && [ "${d1:-0}" -gt "${d0:-0}" ] && n client nft list table inet sol_exit >/dev/null; then
    pass L10 "Anchor killed: client blocked ($(echo "$st" | jget reason)); all 7 probes fail; 0 leaked packets on the uplink; guard drops $d0 -> $d1"; else fail L10 "Anchor loss: state $(echo "$st" | jget state) leaks $lk drops $d0->$d1"; fi
if private_ok; then fail L11 "private Solnet to the dead Anchor unexpectedly worked"; else pass L11 "(expected) the dead Anchor's private service is gone too"; fi
n anchor sol start --dir "$T/anchor" >>"$OUT/init-anchor.log" 2>&1
if wait_until 120 sh -c "[ \"\$(ip netns exec anc-client sol do --dir $T/client --json sol.solnet.exit --operation status | exitprobe get state)\" = active ]" && probe anchorback >/dev/null && expect_path anchorback $VIA4 $VIA6; then
    pass L12 "Anchor restarted: client reconnected by itself under its still-on mode, traffic via the Anchor again"; else fail L12 "no recovery after the Anchor restart: $(state client)"; fi
if fixed_dns after; then pass L13 "first DNS request reusing port 61000 after restart"; else fail L13 "stale DNS mapping after restart"; fi
# Client daemon death and restart.
CPID=$(daemon_pid client)
kill -9 "$CPID"; sleep 2
probe clientdead >/dev/null
if expect_blocked clientdead && n client nft list table inet sol_exit >/dev/null && ! n client ip link show sole0 >/dev/null 2>&1; then pass L20 "client daemon killed: guard stays, TUN gone, all public traffic blocked"; else fail L20 "client death: $(tr '\n' ';' <"$OUT/probe-clientdead.txt")"; fi
n client sol start --dir "$T/client" >>"$OUT/init-client.log" 2>&1
if wait_until 120 sh -c "[ \"\$(ip netns exec anc-client sol do --dir $T/client --json sol.solnet.exit --operation status | exitprobe get state)\" = active ]" && probe clientback >/dev/null && expect_path clientback $VIA4 $VIA6; then
    pass L21 "client restarted: guard restored before the network, then active again via the Anchor"; else fail L21 "client restart: $(state client)"; fi
# Revocation.
exitop anchor --operation revoke --device "$CID" >/dev/null
sleep 3
probe revoked >/dev/null
if [ "$(state client)" = blocked ] && expect_blocked revoked; then pass L30 "revoked on the Anchor: client blocked at once, nothing direct"; else fail L30 "revocation: $(state client)"; fi
sleep 5
if [ "$(state client)" = blocked ]; then pass L31 "revoked client does not regain the exit by retrying (no consent inferred from the old authorization)"; else fail L31 "revoked client recovered on its own"; fi
exitop anchor --operation authorize --device "$CID" >/dev/null
if wait_until 60 sh -c "[ \"\$(ip netns exec anc-client sol do --dir $T/client --json sol.solnet.exit --operation status | exitprobe get state)\" = active ]"; then pass L32 "new explicit authorization: client recovers"; else fail L32 "no recovery after re-authorization"; fi
# Explicit Off restores the original state byte for byte, then on again for the uplink test.
exitop client --operation off >"$OUT/off.json" 2>&1
snap after
if [ "$(jget state <"$OUT/off.json")" = off ] && diff -u "$OUT/snap-before.txt" "$OUT/snap-after.txt" >"$OUT/off.diff"; then pass L50 "explicit Off: ip route, ip -6 route, ip rule (v4+v6), nft ruleset, resolv.conf, src_valid_mark and links byte-for-byte identical to before the exit"; else fail L50 "Off left differences (off.diff): $(head -c 300 "$OUT/off.diff")"; fi
probe offdirect >/dev/null
if expect_path offdirect $DIRECT4 $DIRECT6; then pass L51 "after Off the client uses its own uplink again (not stranded)"; else fail L51 "after Off: $(tr '\n' ';' <"$OUT/probe-offdirect.txt")"; fi
if wait_until 30 sh -c "! ip netns exec anc-anchor ip link show solx0" && ! n anchor nft list ruleset | grep -q sol_exit_solx; then pass L52 "Anchor removed the client's transit device and policy"; else fail L52 "Anchor left transit state"; fi
n anchor nft list ruleset >"$OUT/host-after"
if diff -u "$OUT/host-before" "$OUT/host-after" >"$OUT/host.diff"; then pass F02 "host firewall restored"; else fail F02 "host firewall changed"; fi
if exitop client --operation on --device "$AID" >/dev/null 2>&1 && [ "$(state client)" = active ]; then :; else fail L53 "could not turn the exit on again"; fi
# Uplink change: wifi -> cell, new subnet, new resolver.
obs_start cell1 cell c-cell-p
m=$(pubmark)
# Delay the Anchor alone for one probe window. The new default routes, resolver and
# public hosts remain reachable directly. TCP retries cannot straddle recovery.
APID=$(daemon_pid anchor)
[ "${APID:-0}" -gt 1 ] && kill -STOP "$APID" || exit 1
n client ip link set c-wifi down; n client ip addr flush dev c-wifi
n client ip link set c-cell up
addr client c-cell 10.20.0.2/24 2001:db8:c2::2/64 2>>"$OUT/uplink-change.log"
n client ip route replace default via 10.20.0.1 dev c-cell 2>>"$OUT/uplink-change.log"
n client ip -6 route replace default via 2001:db8:c2::1 dev c-cell 2>>"$OUT/uplink-change.log"
n client ip route >>"$OUT/uplink-change.log"; n client ip -6 route >>"$OUT/uplink-change.log"
n client sysctl -qw net.ipv4.conf.c-cell.rp_filter=1
printf 'nameserver 10.20.0.1\noptions timeout:1 attempts:2\n' >/etc/netns/anc-client/resolv.conf
n client env EXITPROBE_TIMING=1 exitprobe probe >"$OUT/probe-moving.txt" 2>"$OUT/times-moving.txt"
kill -CONT "$APID" || exit 1
cat "$OUT/times-moving.txt"
if expect_blocked moving; then pass L40 "right after the uplink change, before the tunnel moved: blocked, not direct"; else
    if expect_path moving $VIA4 $VIA6; then pass L40 "tunnel already followed the uplink change"; else fail L40 "during uplink change: $(tr '\n' ';' <"$OUT/probe-moving.txt")"; fi; fi
# Race real recovery too. Any successful packet must still travel via the Anchor.
n client env EXITPROBE_TIMING=1 exitprobe probe >"$OUT/probe-recover.txt" 2>"$OUT/times-recover.txt"
cat "$OUT/times-recover.txt"
if ! awk -v v4="$VIA4" -v v6="$VIA6" '
  $2=="ERR" {next}
  $1~/^(http4|udp4|name)$/ && $2=="src=" v4 {next}
  $1~/^(http6|udp6|name)$/ && $2=="src=" v6 {next}
  $1~/^dns-(udp|tcp)$/ && $2=="ok" {next}
  {bad=1} END {exit (bad || NR!=7)}' "$OUT/probe-recover.txt"; then fail L42 "unexpected source while recovering"; else pass L42 "recovery responses only via Anchor"; fi
if wait_until 150 sh -c "ip netns exec anc-client exitprobe probe | grep -qx 'http4 src=$VIA4'"; then
    probe moved >/dev/null
    obs_stop cell1
    lk=$(leaks cell1 10.20.0.2 2001:db8:c2::2)
    if expect_path moved $VIA4 $VIA6 && [ "$lk" = 0 ] && ! pubsince "$m" | grep -Ev " from ($VIA4|$VIA6)( |\$)" | grep -q .; then pass L41 "moved to the cell network (10.20.0.2, resolver 10.20.0.1): exit re-established, DNS still via the Anchor, 0 leaked packets on the new uplink"; else fail L41 "after move: leaks $lk $(tr '\n' ';' <"$OUT/probe-moved.txt")"; fi
else obs_stop cell1; fail L41 "exit did not recover on the new uplink: $(state client) $(exitop client --operation status | jget reason)"; fi
# Off on the new uplink: nothing of the exit remains, the cell network's own settings stay.
snap cellon
exitop client --operation off >"$OUT/off-cell.json" 2>&1
snap celloff
if [ "$(jget state <"$OUT/off-cell.json")" = off ] && ! grep -q 'sol_exit\|21327\|21320\|21321\|sole0' "$OUT/snap-celloff.txt" &&
    grep -qx 'nameserver 10.20.0.1' "$OUT/snap-celloff.txt" && grep -A1 src_valid_mark "$OUT/snap-celloff.txt" | grep -qx 0 &&
    grep -q '^default via 10.20.0.1 dev c-cell' "$OUT/snap-celloff.txt"; then pass L54 "Off after the uplink change: no exit table, rule, route or device left; the new network's routes and resolv.conf untouched"; else fail L54 "Off on the new uplink left state (snap-celloff.txt)"; fi
probe celldirect >/dev/null
if expect_path celldirect $CELL4 $CELL6; then pass L55 "after Off the client uses the new uplink directly"; else fail L55 "after Off on cell: $(tr '\n' ';' <"$OUT/probe-celldirect.txt")"; fi
for check in F01 F02 F03 L00 L01 L02 A00 A01 A02 A03 A04 A05 A06 E00 E01 E02 E03 E04 E05 E06 E07 E08 E09 E10 E11 E12 H01 H02 H03 H04 H05 L08 L10 L11 L12 L13 L20 L21 L30 L31 L32 L40 L41 L42 L50 L51 L52 L54 L55; do
    grep -q "^$check[[:space:]]PASS[[:space:]]" "$RES" || exit 1
done
if grep -Eq '[[:space:]](FAIL|SKIP)[[:space:]]' "$RES"; then exit 1; fi
echo done

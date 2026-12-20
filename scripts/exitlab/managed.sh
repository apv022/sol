#!/bin/sh
# Paired lab for Internet via Anchor (design/ANCHOR_EXIT_REVIEW.md). Run it only as root inside a
# disposable VM with its own kernel (IPv6, TUN, nftables, conntrack, NAT): it builds synthetic
# networks out of network namespaces named anc-* and never touches a real network.
#
#   SOL_EXIT_DISPOSABLE=1 PATH=/dir/with/sol-and-exitprobe:$PATH managed.sh OUTDIR [split|stress]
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
umask 022
grep -qw 'systemd.unit=lab.service' /proc/cmdline || { echo "requires the offline lab guest" >&2; exit 2; }
[ "${SOL_EXIT_DISPOSABLE:-}" = 1 ] || { echo "refusing: run only in a disposable VM (SOL_EXIT_DISPOSABLE=1)" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "needs root inside the disposable VM" >&2; exit 77; }
[ -d /proc/sys/net/ipv6 ] || { echo "needs a kernel with IPv6" >&2; exit 77; }
for t in ip nft tcpdump dnsmasq sol exitprobe busybox timeout python3 resolvectl systemctl nmcli setpriv; do
    command -v "$t" >/dev/null || { echo "missing $t" >&2; exit 77; }
done
OUT=${1:?usage: managed.sh OUTDIR [split|stress]}
scenario=${2:-split}
case "$scenario" in split|stress) ;; *) echo "expected split or stress" >&2; exit 2;; esac
mkdir -p "$OUT"
chmod 700 "$OUT"
T=$(mktemp -d /tmp/anc-lab.XXXXXX)
RES=$OUT/results.tsv
: >"$RES"
NSS="pub inet wifi cell home anchor pve client peer"
PIDS=""

log() { echo "[$(date +%T)] $*"; }
pass() { printf '%s\tPASS\t%s\n' "$1" "$2" >>"$RES"; log "PASS $1 $2"; }
fail() { printf '%s\tFAIL\t%s\n' "$1" "$2" >>"$RES"; log "FAIL $1 $2"; }
skip() { printf '%s\tSKIP\t%s\n' "$1" "$2" >>"$RES"; log "SKIP $1 $2"; }
n() {
 ns=$1; shift
 if [ "$1" = sol ] && [ "$ns" != peer ];then
  u=1000; [ "$ns" = anchor ] && u=1001
  if [ "$2" = start ];then
   systemctl start "sol-managed@$u" || return 1
   wait_until 30 ip netns exec "anc-$ns" setpriv --reuid=$u --regid=$u --clear-groups sol status --dir "$T/$ns" || return 1
   return
  fi
  ip netns exec "anc-$ns" setpriv --reuid=$u --regid=$u --clear-groups --reset-env "$@"
 else
  ip netns exec "anc-$ns" "$@"
 fi
}
bg() { ns=$1; out=$2; shift 2; ip netns exec "anc-$ns" "$@" >"$out" 2>&1 & PIDS="$PIDS $!"; }
sdo() { ns=$1; shift; n "$ns" sol do --dir "$T/$ns" --json "$@"; }
exitop() { ns=$1; shift; sdo "$ns" sol.solnet.exit "$@"; }
jget() { exitprobe get "$1"; }
state() { exitop "$1" --operation status 2>/dev/null | jget state; }

cleanup() {
    for ns in client anchor peer; do
        [ -f "$T/$ns/sol.log" ] && cp "$T/$ns/sol.log" "$OUT/daemon-$ns.log"
    done
    for ns in client anchor peer; do
        [ -d "$T/$ns" ] && n "$ns" sol stop --dir "$T/$ns" >/dev/null 2>&1
    done
    systemctl stop sol-managed@1000 sol-managed@1001 sol-netd@1000.socket sol-netd@1001.socket; for p in $PIDS; do kill "$p" 2>/dev/null; done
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
        bg "$1" "$OUT/dnsmasq-$1.log" dnsmasq --cache-size=0 --keep-in-foreground --no-resolv --no-hosts --bind-interfaces \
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
    chmod 755 "$T"
    # Direct bootstrap probe used the synthetic LAN. Switch to the real
    # guest stub for all further client probes and the client service.
    mv /etc/netns/anc-client/resolv.conf "$T/direct-only"
    mkdir -p /run/systemd/resolved.conf.d
    printf '[Resolve]\nCache=no\nFallbackDNS=\n' >/run/systemd/resolved.conf.d/10-lab.conf
    for spec in "1000 client client" "1001 anchor anchor"; do
        set -- $spec
        mkdir -p "$T/$2" "$T/$2-files"
        chown "$1:$1" "$T/$2" "$T/$2-files"
        chmod 700 "$T/$2"
        for unit in sol-netd sol-managed;do
            dir=/run/systemd/system/$unit@$1.service.d
            mkdir -p "$dir"
            printf '[Service]\nNetworkNamespacePath=/run/netns/anc-%s\nEnvironment=SOL_ROLE=%s\n' "$2" "$3" >"$dir/test.conf"
            if [ "$unit" = sol-managed ];then
                printf 'BindReadOnlyPaths=/etc/netns/anc-%s/resolv.conf:/etc/resolv.conf\nExecStart=\nExecStart=/usr/bin/sol run --dir %s/%s\nRestart=no\nStandardError=append:%s/%s/sol.log\n' "$2" "$T" "$2" "$T" "$2" >>"$dir/test.conf"
                if [ "$2" = client ]; then sed -i '/^BindReadOnlyPaths=/d' "$dir/test.conf"; fi
            fi
        done
    done
    mkdir -p /etc/NetworkManager/conf.d /run/systemd/system/sol-managed@1000.service.d /run/systemd/network
    printf '[keyfile]\nunmanaged-devices=interface-name:c-*;interface-name:sole0\n[main]\ndns=systemd-resolved\n' >/etc/NetworkManager/conf.d/90-lab.conf
    printf '[Match]\nName=a-up a-lab\n[Network]\nKeepConfiguration=yes\nIPv6AcceptRA=no\nLinkLocalAddressing=no\n' >/run/systemd/network/02-guest.network
    for unit in NetworkManager systemd-resolved systemd-networkd;do
        ns=client; [ "$unit" = systemd-networkd ] && ns=anchor
        dir=/run/systemd/system/$unit.service.d
        mkdir -p "$dir"
        printf '[Service]\nNetworkNamespacePath=/run/netns/anc-%s\n' "$ns" >"$dir/guest.conf"
    done
    printf '[Service]\nPAMName=login\nTTYPath=/dev/tty1\nStandardInput=tty\n' >/run/systemd/system/sol-managed@1000.service.d/login.conf
    systemctl stop systemd-networkd.socket
    sed 's/^Wants=systemd-networkd.socket /Wants=/' /usr/lib/systemd/system/systemd-networkd.service >/run/systemd/system/systemd-networkd.service
    systemctl daemon-reload
    systemctl restart systemd-resolved
    systemctl start systemd-logind.service polkit.service systemd-resolved.service NetworkManager.service systemd-networkd.service
    for unit in NetworkManager systemd-resolved systemd-networkd; do
      echo "$unit";systemctl is-active $unit; readlink /proc/$(systemctl show -p MainPID --value $unit)/ns/net
    done
    n client readlink /proc/self/ns/net; n anchor readlink /proc/self/ns/net
    # Provision a real primary NetworkManager connection on the fresh
    # disposable client before starting Sol. No shared uplink or real NIC.
    mac=$(n client ip link show c-wifi | awk '/link\/ether/{print $2}')
    n client ip -6 route del default via 2001:db8:c1::1 dev c-wifi
    n client ip addr flush dev c-wifi
    nmcli connection add save no type bridge ifname uplink bridge.stp no bridge.mac-address "$mac" con-name lab-uplink ipv4.method manual ipv4.addresses 192.168.50.2/24 ipv4.gateway 192.168.50.1 ipv4.dns 192.168.50.1 ipv6.method manual ipv6.addresses 2001:db8:c1::2/64 ipv6.gateway 2001:db8:c1::1 connection.mdns 0 connection.llmnr 0 || return 1
    nmcli -w 45 connection up lab-uplink &
    activating=$!
    wait_until 25 n client ip link show uplink || return 1
    wait "$activating" || return 1
    sleep 2
    # The NM controller can reset its ports on activation. Attach the
    # synthetic veth only once its primary connection has settled.
    n client ip link set c-wifi master uplink up || return 1
    n client ip link set uplink up
    sleep 4
    n client ip -br link
    n client ip -br addr
    nmcli -t connection show --active
    n client ip route
    n client ip -6 route
    n client resolvectl status uplink
    n client cat /etc/resolv.conf | grep ^nameserver
    probe stubdirect >/dev/null
    cat "$OUT/probe-stubdirect.txt"
    if expect_path stubdirect $DIRECT4 $DIRECT6;then pass S0 "public lookup through the real desktop stub";else fail S0 "stub direct"; return 1;fi
    nmcli device; n anchor networkctl --no-pager list

    for spec in "anchor --name Demo --device anchor --listen [2001:db8:a1::10]:35001" "client --join --listen [::]:35002" "peer --join --listen [::]:35003"; do
        set -- $spec; ns=$1; shift
        n "$ns" sol init --dir "$T/$ns" "$@" --transport wg,direct --ui 127.0.0.1:37777 --files "$T/$ns-files" >"$OUT/init-$ns.log" 2>&1 || return 1
        n "$ns" sol start --dir "$T/$ns" >>"$OUT/init-$ns.log" 2>&1 || return 1
    done
    for unit in sol-netd@1000 sol-managed@1000 sol-netd@1001 sol-managed@1001;do
        pid=$(systemctl show -p MainPID --value "$unit")
        echo "$unit pid=$pid"
        grep -E '^Uid:|^CapEff:' /proc/$pid/status
    done
    n client setpriv --reuid=1000 --regid=1000 --clear-groups nmcli general permissions |grep -E 'control|own'
    for user in 1000 1001;do
    setpriv --reuid=$user --regid=$user --clear-groups python3 -c 'import socket,sys
try: socket.socket(socket.AF_UNIX,socket.SOCK_SEQPACKET).connect("/run/sol-netd-1000.sock")
except PermissionError: sys.exit(0)
sys.exit(1)' && pass D$user "direct access to root socket denied" || fail D$user "direct access"
    done
    sdo anchor sol.devices.set --device anchor --anchor on >/dev/null || return 1
    # Only the simulated router restricts WG. Never modify Sol's policy.
    n inet nft -f - <<'NF'
table inet holdwg {
 chain wait { type filter hook forward priority -20; policy accept;
  ip6 daddr 2001:db8:a1::10 udp dport 35001 counter drop
  ip6 saddr 2001:db8:a1::10 udp sport 35001 counter drop
 }
}
NF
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
probe direct >/dev/null
if expect_path direct $DIRECT4 $DIRECT6; then pass L00 "lab: direct client traffic leaves via its own uplink (v4 NAT $DIRECT4, v6 $DIRECT6), DNS via LAN resolver"; else fail L00 "lab topology: $(tr '\n' ';' <"$OUT/probe-direct.txt")"; exit 1; fi

if ! sols; then tail -10 "$T/anchor/sol.log"; tail -10 "$T/client/sol.log"; fail L01 "starting and pairing the Sol daemons (see init-*.log)"; exit 1; fi
if wait_until 90 online client "$AID" && wait_until 60 online peer "$AID"; then pass L01 "three daemons paired; client and second device connected to the Anchor"; else fail L01 "sessions did not come up"; exit 1; fi

# Solnet on both (private /48 + .sol names stay reachable during exit).
sdo anchor sol.solnet.set --state on --proxy 0 >/dev/null
(
for i in $(seq 1 32);do
 if n client ip link show sol0 >/dev/null 2>&1;then
   date; n client resolvectl status sol0
 fi
 sleep 1
done
) >"$OUT/sol0-state.log" 2>&1 &
sdo client sol.solnet.set --state on --system on --proxy 0 >"$OUT/client-solnet.json"
if ! grep -q '"routing":"system"' "$OUT/client-solnet.json"; then
  cat "$OUT/client-solnet.json"|head -c 480
  fail P0 "first activation failed"
  journalctl --no-pager -u NetworkManager | grep sol0 | tail -12
  sdo client sol.solnet.set --system off >/dev/null
  sleep 6
  sdo client sol.solnet.set --system on >"$OUT/client-solnet.json"
fi
 n client sol status --dir "$T/client" >/dev/null
mkdir -p "$T/site"; chmod 755 "$T/site"; echo PRIVATE_SITE_OK >"$T/site/index.html"
bg anchor "$OUT/site.log" busybox httpd -f -p 127.0.0.1:8383 -h "$T/site"
n anchor sol service add web 8383 --http --dir "$T/anchor" >/dev/null
SOLDNS=$(jget dns <"$OUT/client-solnet.json")
ANCHOR_SOLNET=$(sdo client sol.solnet.status | jget "devices[id=$AID].address")
ANCHOR_HOST=$(sdo client sol.solnet.status | jget "devices[id=$AID].host")
private_ok() {
    n client exitprobe fetch "http://[$ANCHOR_SOLNET]:8383/" | grep -q PRIVATE_SITE_OK &&
        [ "$(n client exitprobe dns "$SOLDNS" "$ANCHOR_HOST")" = "$ANCHOR_SOLNET" ]
}
cat "$OUT/client-solnet.json" | head -c 820; n client resolvectl status sol0; n client timeout 12 resolvectl query home.sol; if wait_until 12 private_ok; then pass L02 "Solnet system mode: client reaches the Anchor's private service on its /48 address; $ANCHOR_HOST resolves via $SOLDNS"; else fail L02 "Solnet private path not working before exit (dns=$SOLDNS addr=$ANCHOR_SOLNET)"; fi
cat "$OUT/sol0-state.log"|tail -16
n client resolvectl status
snap before
tail -4 "$T/client/sol.log"

exitop anchor --operation offer >/dev/null || exit 1
exitop anchor --operation authorize --device "$CID" >/dev/null || exit 1
# --- Active exit -----------------------------------------------------------------------------
ip netns exec anc-client tcpdump -n -i any -s 0 -U -w "$OUT/questions.pcap" 'port 53' >"$OUT/dnstcpdump" 2>&1 &
dnspid=$!
ip netns exec anc-wifi tcpdump -n -i c-wifi-p -U -w "$OUT/window.pcap" >"$OUT/uplinkdump" 2>&1 &
windowpid=$!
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
# A UDP request to the stub can legitimately result in TCP upstream.
# Separately exercise forced port-53 capture to the simulated LAN resolver.
if [ "$(n client exitprobe dns 192.168.50.1 capture.lab.test)" = "2001:db8:100::10" ];then pass S3 "captured explicit DNS UDP";else fail S3 "explicit UDP DNS";fi
obs_stop wifi1; obs_stop home1
if expect_path active $VIA4 $VIA6; then pass E01 "v4+v6 HTTP/TCP, UDP, DNS/UDP, DNS/TCP and name lookup all leave via the Anchor (public hosts saw $VIA4 / $VIA6; $(head -1 "$OUT/settle-active.txt"))"; else fail E01 "probe: $(tr '\n' ';' <"$OUT/probe-active.txt")"; [ -n "${LAB_FAILFAST:-}" ] && exit 1; fi
pubsince "$m" >"$OUT/public-active.txt"
if ! grep -Ev " from ($VIA4|$VIA6)( |\$)" "$OUT/public-active.txt" | grep -q . && grep -q '^dns-udp .* from' "$OUT/public-active.txt"; then pass E02 "public observer: every request (incl. DNS at the authoritative server) came from the Anchor's side; none from the client's uplink"; else fail E02 "public observer saw other sources (public-active.txt)"; fi
lk=$(leaks wifi1 192.168.50.2 2001:db8:c1::2 "$start"); ct=$(control wifi1)
if [ "$lk" = 0 ] && [ "$ct" -gt 0 ]; then pass E03 "client uplink observer: 0 packets besides Sol's own peer connections ($ct packets with the Anchor)"; else fail E03 "client uplink: $lk leaked packets (wifi1.leaks.txt), $ct control"; fi
hn=$(tcpdump -n -r "$OUT/home1.pcap" 'src host 192.168.1.10 and (dst host 198.51.100.10 or dst host 198.51.100.20)' 2>/dev/null | wc -l)
h6=$(tcpdump -n -r "$OUT/home1.pcap" 'src host 2001:db8:a1::10 and (dst host 2001:db8:100::10 or dst host 2001:db8:100::20)' 2>/dev/null | wc -l)
if [ "$hn" -gt 0 ] && [ "$h6" -gt 0 ]; then pass E04 "Anchor uplink observer: masqueraded flows from the Anchor's addresses to the public hosts ($hn v4, $h6 v6 packets)"; else fail E04 "Anchor uplink observer: v4 $hn v6 $h6"; fi
n client ip rule
n client ip -6 rule
if online client "$AID"; then echo ONLINE_VERIFIED;else echo ONLINE_FAILED;fi
if online client "$AID" && n client ip rule | grep -q "not from all fwmark 0x534f4c31 lookup 21327"; then pass E05 "Sol control connection survives (Anchor online in the client; marked sockets bypass table 21327)"; else fail E05 "control connection or rules missing"; fi
if private_ok; then pass E06 "private /48 service and .sol name still work while exit is active"; else fail E06 "private path broken during exit"; fi
n client resolvectl status
n client timeout 8 resolvectl query home.sol
n client timeout 8 resolvectl query www.lab.test
n client exitprobe dns 192.168.50.1 home.sol || true
sleep 1
if grep -F 'home.sol' "$OUT/dnsmasq-home.log";then fail S2 "private question reached Anchor resolver";else pass S2 "no private question seen by Anchor upstream";fi
n client nft list table inet sol_exit | grep 'counter packets' | head -6
n client cat /etc/resolv.conf | grep ^nameserver
grep 'solnet: system' "$T/client/sol.log"|tail -8
journalctl -u systemd-resolved --no-pager|tail -18
before=$(daemon_pid client)
helperpid(){ systemctl show -p MainPID --value sol-netd@1000; }
current(){ grep 'exit: tunnel to the Anchor is up' "$T/client/sol.log"|tail -1; }
admin(){ [ "$before" = "$(daemon_pid client)" ] && n client nft list table inet sol_exit >/dev/null; }
probe_case(){
  tag=$1
  log "BEGIN $tag"
  ip netns exec anc-client exitprobe dns 127.0.0.53 "fresh-$tag.lab.test" >"$OUT/fresh-$tag.txt" &
  freshPID=$!
  ip netns exec anc-client exitprobe dns-tcp 127.0.0.53 "tcp-$tag.lab.test" >"$OUT/tcp-$tag.txt" &
  tcpPID=$!
  EXITPROBE_TIMING=1 ip netns exec anc-client exitprobe probe >"$OUT/probe-$tag.txt" 2>"$OUT/times-$tag.txt"
  wait "$freshPID"
  wait "$tcpPID"
  log "FRESH $tag udp=$(cat "$OUT/fresh-$tag.txt") tcp=$(cat "$OUT/tcp-$tag.txt")"
  if [ "$(cat "$OUT/fresh-$tag.txt") $(cat "$OUT/tcp-$tag.txt")" != "2001:db8:100::10 2001:db8:100::10" ];then fail "FRESH-$tag" "DNS lookup";fi
  cat "$OUT/probe-$tag.txt"
  if expect_path "$tag" "$VIA4" "$VIA6";then log "GOOD $tag";else fail "PROBE-$tag" "exit path or DNS";fi
}
restart_only(){
  first=$(helperpid)
  [ "$first" -gt 1 ] || exit 4
  orig=$(current)
  log "KILL $1 helper=$first"
  kill -9 "$first"
  admin && pass "$1-ADMIN" "same admin PID and guard present" || fail "$1-ADMIN" "lost admin/guard"
  sleep 1
  probe_case "$1-during"
  active_client(){ [ "$(state client)" = active ]; }
  wait_until 18 active_client
  probe_case "$1-after"
  if expect_path "$1-after" "$VIA4" "$VIA6" && [ "$first" != "$(helperpid)" ] && [ "$orig" = "$(current)" ] && admin;then pass "$1" "helper replaced and same active transport";else fail "$1" "restart failed or transport changed";fi
}
current
current|grep -q path=direct || { fail START "not direct";exit 1; }
restart_only H1
restart_only H2
hid=$(helperpid)
n client ip -o addr show sole0|head -1
n anchor ip -o addr show | grep '10.90.'
log "RELEASE_WG helper=$hid"
n inet nft list table inet holdwg
n inet nft delete table inet holdwg
n client sol network-changed --dir "$T/client" lab >/dev/null
# Use one guest observer. Wait for a real read operation during handoff.
python3 -S - "$T/client/sol.log" "$hid" "$scenario" <<'WATCH' || { fail MOVE "no supervised handoff"; current; exit 1; }
import os,sys,time
name,pid,mode=sys.argv[1:]
limit=time.monotonic()+420
with open(name) as f:
 while time.monotonic()<limit:
  line=f.readline()
  if not line:
   time.sleep(.03)
   continue
  if "moving the tunnel" not in line: continue
  print("MOVE_EVENT",time.time(),flush=True)
  if mode=="split": break
  until=time.monotonic()+6
  tasks="/proc/"+pid+"/task/"
  while time.monotonic()<until:
   for t in os.listdir(tasks):
    try:
     for child in open(tasks+t+"/children").read().split():
      if open("/proc/"+child+"/comm").read().strip()=="nft":
       os.kill(int(pid),9)
       print("KILLED_DURING_NFT",time.time(),flush=True)
       sys.exit(0)
    except FileNotFoundError: pass
   time.sleep(.002)
  sys.exit(2)
 else: sys.exit(1)
WATCH
log MOVE
probe_case switching
expect_path switching "$VIA4" "$VIA6" && pass SWITCH "handoff probe" || fail SWITCH "handoff probe"
online_wg(){ current|grep -q path=wg && [ "$(state client)" = active ]; }
if wait_until 45 online_wg;then pass MOVED "now WireGuard";else fail MOVED "no recovery";fi
probe_case recovered
expect_path recovered "$VIA4" "$VIA6" && pass RECOVERY "first full probe" || fail RECOVERY "first full probe"
probe_case repeat
expect_path repeat "$VIA4" "$VIA6" && pass REPEAT "second full probe" || fail REPEAT "second full probe"
n client ip -o addr show sole0|head -1
n anchor ip -o addr show | grep '10.90.'
log "POST_MOVE helper=$(helperpid)"
admin && pass ADMIN "same admin and guard" || fail ADMIN "guard or admin"
if [ "$scenario" = split ];then
 [ "$hid" = "$(helperpid)" ] && pass SOLO "same helper during upgrade" || fail SOLO "unexpected helper change"
 restart_only H3
else
 [ "$hid" != "$(helperpid)" ] && pass BOTH "replacement helper" || fail BOTH "helper not restarted"
 restart_only H3
fi
# The private resolver must still own just the Sol suffix on recovery.
n client resolvectl status sol0 >"$OUT/recovered-scope"
cat "$OUT/recovered-scope"
if private_ok && n client timeout 10 resolvectl query home.sol &&
   grep -q 'DNS Domain: ~sol' "$OUT/recovered-scope" &&
   grep -q 'Default Route: no' "$OUT/recovered-scope"; then
  pass SCOPE "private service and scoped system DNS after recovery"
else
  fail SCOPE "lost the private service or DNS scope"
fi
if grep -Ei '[.]sol([ .]|$)' "$OUT/dnsmasq-home.log" "$OUT/dnsmasq-wifi.log";then
  fail PRIVATE "Sol question sent to an uplink resolver"
else
  pass PRIVATE "neither the Anchor nor the desktop LAN resolver saw a Sol question"
fi
grep 'exit: ' "$T/client/sol.log" | tail -14
exitop client --operation status |jget state
journalctl -u sol-netd@1000 --no-pager|tail -8

kill -INT "$dnspid" "$windowpid"; wait "$dnspid"; wait "$windowpid"
echo QUERY_WINDOW
tcpdump -tt -nn -r "$OUT/questions.pcap" 2>/dev/null|grep -E 'lab.test|Flags .R'|tail -90
echo END_QUERY_WINDOW
lk=$(leaks window 192.168.50.2 2001:db8:c1::2 "$start")
if [ "$lk" = 0 ] && [ "$(control window)" -gt 0 ] && grep -q "^0 packets dropped by kernel" "$OUT/uplinkdump";then pass WINDOW "no direct leaks";else fail WINDOW "$lk unexpected packets or incomplete capture";head -5 "$OUT/window.leaks.txt";fi
# --- Home LAN: explicitly offered subnets only --------------------------------------------------
pve_ok() { n client exitprobe fetch https://10.77.0.20:8006/ | grep -q "proxmox-mock src=10.77.0.1"; }
echo "Pre-offer client state $(state client)"
if pve_ok; then fail H01 "private access before subnet offer";else pass H01 "private service denied without subnet";fi
if [ "$(state client)" = active ];then pass H00 "tunnel still active";else fail H00 "tunnel unavailable";fi
exitop anchor --operation offer --subnets 10.77.0.0/24 --share_subnets all >/dev/null
n client ip route add 10.77.0.0/24 dev uplink
if wait_until 40 pve_ok; then pass H02 "authorized exit receives mock Proxmox HTTPS on explicit offer"; else fail H02 "shared private service unavailable"; fi
n client ip route del 10.77.0.0/24 dev uplink
ha=$(systemctl show -p MainPID --value sol-netd@1001)
[ "$ha" -gt 1 ] || exit 1
kill -9 "$ha"
sleep 3
if pve_ok;then pass D8 "approved service through recovered Anchor";else fail D8 "lost approved service";fi
# Revocation.
exitop anchor --operation revoke --device "$CID" >/dev/null
sleep 3
probe revoked >/dev/null
if [ "$(state client)" = blocked ] && expect_blocked revoked; then pass L30 "revoked on the Anchor: client blocked at once, nothing direct"; else fail L30 "revocation: $(state client)"; fi
sleep 5
if [ "$(state client)" = blocked ]; then pass L31 "revoked client does not regain the exit by retrying (no consent inferred from the old authorization)"; else fail L31 "revoked client recovered on its own"; fi
exitop anchor --operation authorize --device "$CID" >/dev/null
if wait_until 60 sh -c "[ \"\$(ip netns exec anc-client setpriv --reuid=1000 --regid=1000 --clear-groups sol do --dir $T/client --json sol.solnet.exit --operation status | exitprobe get state)\" = active ]"; then pass L32 "new explicit authorization: client recovers"; else fail L32 "no recovery after re-authorization"; fi
exitop client --operation off >"$OUT/off.json" 2>&1
snap after
if [ "$(jget state <"$OUT/off.json")" = off ] && diff -u "$OUT/snap-before.txt" "$OUT/snap-after.txt" >"$OUT/off.diff"; then pass L50 "exact Off";else fail L50 "state mismatch";fi
nmcli -t connection show --active; n client resolvectl status sol0; probe stuboff >/dev/null
cat "$OUT/probe-stuboff.txt"
if expect_path stuboff $DIRECT4 $DIRECT6;then pass S1 "stub Off";else fail S1 "stub Off";fi
if private_ok && n client resolvectl query home.sol;then pass P1 "private path after Off";else fail P1 "lost private service after Off";fi
for f in "$OUT"/times-*.txt; do echo "${f##*/}"; cat "$f"; done
echo NM_AUDIT; cut -f2 "$RES"|sort|uniq -c
cat "$OUT/on-start" "$OUT/wifi1.leaks.txt" "$OUT/broker.leaks.txt" "$OUT/off.diff" "$OUT/public-active.txt"
grep 'home.sol' "$OUT/dnsmasq-home.log" |tail -4
! grep -Eq '[[:space:]](FAIL|SKIP)[[:space:]]' "$RES"

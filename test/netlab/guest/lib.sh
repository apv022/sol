# Helpers for the acceptance scripts that run INSIDE the disposable lab VM
# (an Arch userspace with its own kernel; see ../vm). The VM's root network
# namespace is the "Arch client" (APV's laptop). The synthetic internet, the
# homelab/Anchor and other peers are extra network namespaces inside the VM, so
# the client's own systemd, resolved, NSS and browsers never see them except as
# networks. Results go to $OUT (on the 9p share, so the host can read them).

set -u
LAB=/qa/lab
OUT=${OUT:-/qa/out}
QX=/opt/qa-x/wrap
export PATH=/usr/local/sbin:/usr/local/bin:/usr/bin:/usr/sbin:/bin
NS_INET=qa-inet
NS_HOME=qa-home
PUBLIC_NAME=www.netlab-public.com
RTP_NAME=rtp.netlab-public.com
V4ONLY_NAME=v4only.netlab-public.com
PUBLIC4=203.0.113.80
PUBLIC6=2001:db8:80::80
RTP4=203.0.113.81
RTP6=2001:db8:80::81
HOME_LISTEN=198.18.3.2
WIFI_DNS="192.168.71.1 2001:db8:71::1"
MOBILE_DNS="100.72.0.1"
HOMEDIR=/var/lib/qa-home
DISPLAY_NUM=71

# Lab output is shared with the desktop user's processes (curl, probes, browsers).
umask 000
mkdir -p "$OUT"
# The run directory is created by the host; the desktop user writes curl bodies there too.
chmod 0777 "$OUT" 2>/dev/null || :
log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" | tee -a "$OUT/run.log" >&2; }

# result ID STATUS DETAIL [EVIDENCE]: STATUS is pass, fail, could-not-run or info.
result() {
    local det=${3//$'\n'/ }
    det=${det//$'\t'/ }
    det=${det//$'\r'/}
    printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$det" "${4:-}" >>"$OUT/results.tsv"
    log "RESULT $1 $2 $det"
}

# cu runs a command as the desktop user apv with a login-like environment.
cu() {
    runuser -u apv -- env -i HOME=/home/apv USER=apv LOGNAME=apv SHELL=/bin/bash \
        PATH=/usr/local/bin:/usr/bin:/bin XDG_RUNTIME_DIR=/tmp/xdg-apv DISPLAY=":$DISPLAY_NUM" LANG=C.UTF-8 "$@"
}
inet() { ip netns exec "$NS_INET" "$@"; }
homens() { ip netns exec "$NS_HOME" "$@"; }
jq() { "$QX/jq" "$@"; }
ms() { date +%s%3N; }

veth() { # veth NAME_A NS_A NAME_B NS_B   (NS "-" is the client's root namespace)
    ip link add "$1" type veth peer name "$3"
    [ "$2" = - ] || ip link set "$1" netns "$2"
    [ "$4" = - ] || ip link set "$3" netns "$4"
    if [ "$2" = - ]; then ip link set "$1" up; else ip -n "$2" link set "$1" up; fi
    if [ "$4" = - ]; then ip link set "$3" up; else ip -n "$4" link set "$3" up; fi
}

prepare_client() {
    install -m 0755 /qa/bin/sol /usr/local/bin/sol
    install -m 0755 /qa/bin/netlabd /usr/local/bin/netlabd
    mkdir -p /tmp/xdg-apv && chown apv /tmp/xdg-apv && chmod 700 /tmp/xdg-apv
    if [ ! -S "/tmp/.X11-unix/X$DISPLAY_NUM" ]; then
        LD_LIBRARY_PATH=/opt/qa-x/lib setsid /opt/qa-x/bin/Xvfb ":$DISPLAY_NUM" -screen 0 1280x900x24 -ac -nolisten tcp \
            >"$OUT/xvfb.log" 2>&1 </dev/null &
        for _ in $(seq 1 20); do [ -S "/tmp/.X11-unix/X$DISPLAY_NUM" ] && break; sleep 0.5; done
    fi
    {
        uname -a
        cat /etc/qa-brave-version /etc/qa-firefox-version
        pacman -Q systemd glibc sudo python iproute2 nftables curl 2>/dev/null
        sol version 2>&1 | head -2
        grep '^hosts' /etc/nsswitch.conf
        systemctl is-enabled systemd-resolved; systemctl is-active systemd-resolved
    } >"$OUT/versions.txt" 2>&1
}

# build_topology: synthetic internet core, homelab network, client uplinks
# (home Wi-Fi dual-stack; mobile IPv4-only, starts unplugged).
build_topology() {
    ip netns add "$NS_INET"
    ip netns add "$NS_HOME"
    ip -n "$NS_INET" link set lo up
    ip -n "$NS_HOME" link set lo up
    inet sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
    for a in 198.51.100.53/32 $PUBLIC4/32 $RTP4/32; do ip -n "$NS_INET" addr add "$a" dev lo; done
    for a in 2001:db8:53::53/128 $PUBLIC6/128 $RTP6/128; do ip -n "$NS_INET" -6 addr add "$a" dev lo; done
    veth qn-wifi - qn-i-wifi "$NS_INET"
    veth qn-mob - qn-i-mob "$NS_INET"
    veth qn-h-up "$NS_HOME" qn-i-home "$NS_INET"
    ip -n "$NS_INET" addr add 192.168.71.1/24 dev qn-i-wifi
    ip -n "$NS_INET" -6 addr add 2001:db8:71::1/64 dev qn-i-wifi nodad
    ip -n "$NS_INET" addr add 100.72.0.1/24 dev qn-i-mob
    ip -n "$NS_INET" addr add 198.18.3.1/24 dev qn-i-home
    ip -n "$NS_INET" -6 addr add 2001:db8:3::1/64 dev qn-i-home nodad
    ip -n "$NS_HOME" addr add "$HOME_LISTEN/24" dev qn-h-up
    ip -n "$NS_HOME" -6 addr add 2001:db8:3::2/64 dev qn-h-up nodad
    ip -n "$NS_HOME" route add default via 198.18.3.1
    ip -n "$NS_HOME" -6 route add default via 2001:db8:3::1
    ip link set qn-mob down
    ip link set lo up
}

# uplink wifi|mobile: what NetworkManager does when the active connection
# changes: addresses, default routes, and a regenerated regular resolv.conf
# (rc-manager writes the file and replaces it atomically).
uplink() {
    local ns
    case "$1" in
    wifi)
        ip addr flush dev qn-mob 2>/dev/null || :
        ip link set qn-mob down
        ip link set qn-wifi up
        ip addr add 192.168.71.10/24 dev qn-wifi 2>/dev/null || :
        ip -6 addr add 2001:db8:71::10/64 dev qn-wifi nodad 2>/dev/null || :
        ip route replace default via 192.168.71.1 dev qn-wifi metric 600
        ip -6 route replace default via 2001:db8:71::1 dev qn-wifi metric 600
        ns=$WIFI_DNS ;;
    mobile)
        ip addr flush dev qn-wifi 2>/dev/null || :
        ip -6 route flush dev qn-wifi 2>/dev/null || :
        ip link set qn-wifi down
        ip link set qn-mob up
        ip addr add 100.72.0.10/24 dev qn-mob 2>/dev/null || :
        ip route replace default via 100.72.0.1 dev qn-mob metric 700
        ns=$MOBILE_DNS ;;
    esac
    {
        echo "# Generated by NetworkManager"
        echo "search lan"
        for n in $ns; do echo "nameserver $n"; done
    } >/etc/resolv.conf.qa-new
    chmod 0644 /etc/resolv.conf.qa-new
    mv /etc/resolv.conf.qa-new /etc/resolv.conf
    UPLINK=$1
    log "uplink now $1 (resolv.conf nameservers: $(echo $ns))"
    sleep 1
}

# start_services: upstream observer DNS, public web, UDP echo; packet captures
# on the core side of both client uplinks (independent of the client).
start_services() {
    cat >"$OUT/zone.txt" <<EOF
$PUBLIC_NAME $PUBLIC4
$PUBLIC_NAME $PUBLIC6
$RTP_NAME $RTP4
$RTP_NAME $RTP6
$V4ONLY_NAME $PUBLIC4
EOF
    : >"$OUT/upstream-dns.jsonl"
    inet setsid netlabd dns -listen 192.168.71.1,2001:db8:71::1,100.72.0.1,198.51.100.53,2001:db8:53::53,198.18.3.1 \
        -zone "$OUT/zone.txt" -log "$OUT/upstream-dns.jsonl" >"$OUT/dns.out" 2>&1 </dev/null &
    inet setsid netlabd http -listen "$PUBLIC4:80,[$PUBLIC6]:80" -label PUBLIC_WEB -log "$OUT/public-http.jsonl" \
        >"$OUT/http.out" 2>&1 </dev/null &
    inet setsid netlabd udpecho -listen "$RTP4:5004,[$RTP6]:5004" >"$OUT/udpecho.out" 2>&1 </dev/null &
    inet setsid "$QX/tcpdump" -Z root -n -U -i qn-i-wifi -w "$OUT/uplink-wifi.pcap" >"$OUT/tcpdump-wifi.log" 2>&1 </dev/null &
    inet setsid "$QX/tcpdump" -Z root -n -U -i qn-i-mob -w "$OUT/uplink-mobile.pcap" >"$OUT/tcpdump-mobile.log" 2>&1 </dev/null &
    for _ in $(seq 1 30); do
        grep -q READY "$OUT/dns.out" 2>/dev/null && grep -q READY "$OUT/http.out" 2>/dev/null &&
            grep -q READY "$OUT/udpecho.out" 2>/dev/null && return 0
        sleep 0.5
    done
    log "fixtures did not start"; return 1
}

# snapshot NAME: every piece of client network state Sol could touch, one file
# per section under $OUT/state/NAME/ so diffs can be read (and scoped) by section.
snapshot() {
    local d="$OUT/state/$1"
    mkdir -p "$d"
    ip -4 route show table all >"$d/routes4"
    ip -6 route show table all | grep -v '^local\|^multicast\|^anycast' >"$d/routes6"
    { ip rule; ip -6 rule; } >"$d/rules"
    ip -br link | awk '{print $1, $2}' >"$d/links"
    ip -br addr >"$d/addresses"
    nft list ruleset 2>&1 | grep -v 'packets [0-9]* bytes' >"$d/nft"
    { cat /etc/resolv.conf; stat -c '%A %U %F' /etc/resolv.conf; } >"$d/resolv.conf"
    { systemctl is-active systemd-resolved; systemctl is-enabled systemd-resolved; } >"$d/resolved-unit" 2>&1
    if systemctl -q is-active systemd-resolved; then
        resolvectl status 2>&1 | grep -v 'Current DNS Server' >"$d/resolvectl-status"
        # Per-link DNS and routing domains only (global servers come from resolv.conf).
        { resolvectl dns; resolvectl domain; } 2>&1 | grep -v '^Global' >"$d/resolved-links"
    else
        echo "(resolved inactive)" >"$d/resolvectl-status"
        echo "(resolved inactive)" >"$d/resolved-links"
    fi
    # Files only: resolved creates its own (empty) runtime directories when it starts, and
    # resolved left running after Off is documented and reported separately.
    find /etc/systemd/resolved.conf.d /run/systemd/resolved.conf.d /run/systemd/resolve/netif -type f -printf '%p %m %s\n' 2>/dev/null | sort >"$d/resolved-files"
    grep '^hosts' /etc/nsswitch.conf >"$d/nsswitch"
    sysctl net.ipv4.ip_forward net.ipv6.conf.all.forwarding net.ipv4.conf.all.src_valid_mark >"$d/sysctl"
    cat /etc/hosts >"$d/hosts"
}

# state_diff A B [IGNORED_SECTIONS...]: unified diff of two snapshots, by section.
state_diff() {
    local a=$1 b=$2 f name ign rc=0
    shift 2
    for f in "$OUT/state/$a"/*; do
        name=$(basename "$f")
        for ign in "$@"; do [ "$name" = "$ign" ] && continue 2; done
        diff -u --label "$a/$name" --label "$b/$name" "$f" "$OUT/state/$b/$name" || rc=1
    done
    return $rc
}

dnslines() { wc -l <"$OUT/upstream-dns.jsonl"; }
# sol_queries_since N: upstream observer queries for .sol names after log line N.
sol_queries_since() { tail -n "+$(($1 + 1))" "$OUT/upstream-dns.jsonl" | grep -E '"qname":"([^"]*\.)?sol"' || :; }

# public_checks TAG: ordinary internet from the client now, as apps do it
# (glibc lookups through NSS, fresh TCP connections, a fresh RTP-like UDP flow).
public_checks() {
    local tag=$1 d="$OUT/public/$1" t0 t1
    mkdir -p "$d"
    local dns=0 h4=0 h6=0 h=0 u4=0 u6=na want6=0
    ip -6 route show default | grep -q default && want6=1
    # Time the lookup inside the user's shell, so runuser's own start-up is not counted.
    cu bash -c 's=$EPOCHREALTIME; timeout 10 getent ahosts "$1"; r=$?; echo "ms $(( (${EPOCHREALTIME/./}-${s/./})/1000 ))"; exit $r' _ "$PUBLIC_NAME" \
        >"$d/getent.txt" 2>&1 && grep -q "$PUBLIC4" "$d/getent.txt" && dns=1
    t0=0; t1=$(awk '/^ms /{print $2}' "$d/getent.txt")
    cu timeout 10 curl -sS -4 --noproxy '*' -m 8 "http://$PUBLIC_NAME/" -o "$d/curl4.html" \
        -w '%{http_code} %{remote_ip} %{time_total}\n' >"$d/curl4.txt" 2>&1 && grep -q NETLAB_MARKER "$d/curl4.html" && h4=1
    if [ "$want6" = 1 ]; then
        cu timeout 10 curl -sS -6 --noproxy '*' -m 8 "http://$PUBLIC_NAME/" -o "$d/curl6.html" \
            -w '%{http_code} %{remote_ip} %{time_total}\n' >"$d/curl6.txt" 2>&1 && grep -q NETLAB_MARKER "$d/curl6.html" && h6=1
    fi
    cu timeout 12 curl -sS --noproxy '*' -m 10 "http://$PUBLIC_NAME/" -o "$d/curl.html" \
        -w '%{http_code} %{remote_ip} %{time_total}\n' >"$d/curl.txt" 2>&1 && grep -q NETLAB_MARKER "$d/curl.html" && h=1
    local rtp4
    rtp4=$(cu getent ahostsv4 "$RTP_NAME" 2>/dev/null | awk 'NR==1{print $1}')
    if [ -n "$rtp4" ]; then
        cu timeout 15 netlabd udpprobe -target "$rtp4:5004" -count 150 -interval 20ms >"$d/udp4.json" 2>&1 &&
            [ "$(jq -r '.loss_pct < 2' "$d/udp4.json")" = true ] && u4=1
    fi
    if [ "$want6" = 1 ]; then
        u6=0
        cu timeout 15 netlabd udpprobe -target "[$RTP6]:5004" -count 100 -interval 20ms >"$d/udp6.json" 2>&1 &&
            [ "$(jq -r '.loss_pct < 2' "$d/udp6.json")" = true ] && u6=1
    fi
    local s="uplink=${UPLINK:-?} dns=$dns($((t1 - t0))ms) http4=$h4 http6=$h6 http=$h udp4=$u4 udp6=$u6"
    echo "$s" >"$d/summary.txt"
    if [ "$dns" = 1 ] && [ "$h4" = 1 ] && [ "$h" = 1 ] && [ "$u4" = 1 ] && { [ "$want6" = 0 ] || { [ "$h6" = 1 ] && [ "$u6" = 1 ]; }; }; then
        result "public.$tag" pass "$s" "public/$tag"
    else
        result "public.$tag" fail "$s" "public/$tag"
    fi
}

# long_udp_start NAME SECONDS: a voice-call-like flow running in the background
# across later transitions; long_udp_check NAME reads its per-second timeline.
long_udp_start() {
    local rtp4
    rtp4=$(cu getent ahostsv4 "$RTP_NAME" 2>/dev/null | awk 'NR==1{print $1}')
    [ -n "$rtp4" ] || rtp4=$RTP4
    mkdir -p "$OUT/public"
    cu netlabd udpprobe -target "$rtp4:5004" -count $(($2 * 50)) -interval 20ms -wait 2s >"$OUT/public/long-$1.json" 2>&1 &
    eval "LONG_$1=$!"
    log "long UDP flow $1 started for ${2}s"
}
long_udp_wait() { local p; eval "p=\${LONG_$1:-}"; [ -n "$p" ] && wait "$p" 2>/dev/null || :; }
# long_udp_stop NAME: end the flow now (the probe prints its summary on SIGTERM).
long_udp_stop() { pkill -TERM -u apv -f 'netlabd udpprobe' 2>/dev/null || :; long_udp_wait "$1"; }

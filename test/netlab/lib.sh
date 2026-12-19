# Shared helpers for Sol's network acceptance lab. Sourced by acc1.sh and acc2.sh.
# Bash on an Ubuntu/Debian lab host, run as root. Everything this creates is named
# qa-netlab-* (netns, containers, interfaces are qn-*), and teardown removes it.

set -u
NETLAB_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
: "${QA_IMAGE:=qa-archclient}"
: "${QA_DISPLAY:=71}"
CLIENT=qa-netlab-client
NS_INET=qa-netlab-inet
NS_HOME=qa-netlab-home
NS_CLIENT=qa-netlab-client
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

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" | tee -a "$OUT/run.log" >&2; }
die() { log "FATAL: $*"; exit 1; }

# result ID STATUS DETAIL [EVIDENCE]: STATUS is pass, fail, could-not-run or info.
result() {
    printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "${4:-}" >>"$OUT/results.tsv"
    log "RESULT $1 $2 $3"
}

# Run in the client container as root, or as the desktop user apv.
cx() { docker exec -i "$CLIENT" "$@"; }
cu() {
    docker exec -i -u apv -w /home/apv -e HOME=/home/apv -e USER=apv -e LOGNAME=apv \
        -e XDG_RUNTIME_DIR=/tmp/xdg-apv -e DISPLAY=":$QA_DISPLAY" -e PATH=/usr/local/bin:/usr/bin:/bin \
        "$CLIENT" "$@"
}
inet() { ip netns exec "$NS_INET" "$@"; }
homens() { ip netns exec "$NS_HOME" "$@"; }

need_tools() {
    local t missing=
    for t in docker ip nft tcpdump curl jq Xvfb import go timeout; do
        command -v "$t" >/dev/null || missing="$missing $t"
    done
    [ -z "$missing" ] || die "missing host tools:$missing (apt-get install iproute2 nftables tcpdump curl jq xvfb imagemagick; Go toolchain)"
    [ -c /dev/net/tun ] || die "no /dev/net/tun"
    [ "$(id -u)" = 0 ] || die "run as root on a disposable lab host"
}

# resolve_sol SPEC: SPEC is a built sol binary or a source tree; prints a binary path.
resolve_sol() {
    local spec=$1
    if [ -f "$spec" ] && [ -x "$spec" ]; then
        readlink -f "$spec"
        return
    fi
    [ -f "$spec/cmd/sol/main.go" ] || die "--sol must be a sol binary or a Sol source tree"
    local rev
    rev=$(git -C "$spec" rev-parse --short HEAD 2>/dev/null || echo dev)
    mkdir -p "$OUT/bin"
    (cd "$spec" && CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/apv022/sol/internal/daemon.Version=$rev" \
        -o "$OUT/bin/sol" ./cmd/sol) >&2 || die "build failed in $spec"
    echo "$OUT/bin/sol"
}

build_netlabd() {
    mkdir -p "$OUT/bin"
    (cd "$NETLAB_DIR/netlabd" && CGO_ENABLED=0 go build -o "$OUT/bin/netlabd" .) || die "netlabd build failed"
    NETLABD="$OUT/bin/netlabd"
}

build_image() {
    if [ -z "$(docker images -q "$QA_IMAGE")" ] || [ "${QA_REBUILD:-0}" = 1 ]; then
        log "building $QA_IMAGE (pulls archlinux:base-devel, linuxserver/brave, selenium/standalone-firefox)"
        docker build -t "$QA_IMAGE" -f "$NETLAB_DIR/client/Dockerfile" "$NETLAB_DIR" >"$OUT/image-build.log" 2>&1 ||
            die "image build failed, see $OUT/image-build.log"
    fi
    docker image inspect "$QA_IMAGE" --format '{{.Id}}' >"$OUT/image-id"
}

start_display() {
    if [ ! -S "/tmp/.X11-unix/X$QA_DISPLAY" ]; then
        Xvfb ":$QA_DISPLAY" -screen 0 1280x900x24 -ac -nolisten tcp >"$OUT/xvfb.log" 2>&1 &
        XVFB_PID=$!
        for _ in 1 2 3 4 5 6 7 8 9 10; do [ -S "/tmp/.X11-unix/X$QA_DISPLAY" ] && break; sleep 0.5; done
    fi
    [ -S "/tmp/.X11-unix/X$QA_DISPLAY" ] || die "Xvfb :$QA_DISPLAY did not start"
}

screenshot() { DISPLAY=":$QA_DISPLAY" import -window root "$1" 2>/dev/null || :; }

veth() { # veth NAME_A NS_A NAME_B NS_B
    ip link add "$1" type veth peer name "$3"
    ip link set "$1" netns "$2"
    ip link set "$3" netns "$4"
    ip -n "$2" link set "$1" up
    ip -n "$4" link set "$3" up
}

# teardown removes everything the lab created; safe to run twice.
teardown() {
    docker rm -f "$CLIENT" >/dev/null 2>&1 || :
    for ns in "$NS_INET" "$NS_HOME" "$NS_CLIENT" qa-netlab-anchor qa-netlab-peer qa-netlab-pve; do
        if [ -e "/run/netns/$ns" ]; then
            for pid in $(ip netns pids "$ns" 2>/dev/null); do kill -TERM "$pid" 2>/dev/null || :; done
            sleep 0.3
            for pid in $(ip netns pids "$ns" 2>/dev/null); do kill -KILL "$pid" 2>/dev/null || :; done
            ip netns del "$ns" 2>/dev/null || :
        fi
    done
    [ -n "${XVFB_PID:-}" ] && kill "$XVFB_PID" 2>/dev/null || :
    rmdir /sys/fs/cgroup/unified/qa-netlab-* 2>/dev/null || :
}

# start_client boots the Arch client container with no network, the sol binary
# under test and netlabd bind-mounted read-only, and names its netns $NS_CLIENT.
start_client() {
    docker rm -f "$CLIENT" >/dev/null 2>&1 || :
    mkdir -p "$OUT/client"
    chmod 0777 "$OUT/client"
    docker run -d --name "$CLIENT" --hostname qa-arch -e QA_NAME=client --privileged --network none \
        --tmpfs /run --tmpfs /run/lock \
        -v "$SOL:/usr/local/bin/sol:ro" -v "$NETLABD:/usr/local/bin/netlabd:ro" \
        -v "/tmp/.X11-unix/X$QA_DISPLAY:/tmp/.X11-unix/X$QA_DISPLAY" -v "$OUT/client:/qa-out" \
        "$QA_IMAGE" >/dev/null || die "client container did not start"
    local i state
    for i in $(seq 1 40); do
        state=$(cx systemctl is-system-running 2>/dev/null || :)
        case "$state" in running|degraded) break ;; esac
        sleep 0.5
    done
    log "client systemd: $state"
    cx mkdir -p /tmp/xdg-apv && cx chown apv /tmp/xdg-apv && cx chmod 700 /tmp/xdg-apv
    local pid
    pid=$(docker inspect -f '{{.State.Pid}}' "$CLIENT")
    mkdir -p /run/netns
    ip netns attach "$NS_CLIENT" "$pid"
    cx sh -c 'cat /etc/qa-brave-version /etc/qa-firefox-version; pacman -Q systemd glibc sudo python iproute2 2>/dev/null' >"$OUT/client-versions.txt"
}

# build_topology creates the synthetic internet, the homelab network and the
# client's two uplinks (home Wi-Fi dual-stack, mobile IPv4-only; mobile starts unplugged).
build_topology() {
    ip netns add "$NS_INET"
    ip netns add "$NS_HOME"
    ip -n "$NS_INET" link set lo up
    ip -n "$NS_HOME" link set lo up
    ip -n "$NS_CLIENT" link set lo up
    inet sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
    # Public services and the upstream resolver live on the core's loopback.
    for a in 198.51.100.53/32 $PUBLIC4/32 $RTP4/32; do ip -n "$NS_INET" addr add "$a" dev lo; done
    for a in 2001:db8:53::53/128 $PUBLIC6/128 $RTP6/128; do ip -n "$NS_INET" -6 addr add "$a" dev lo; done
    veth qn-wifi "$NS_CLIENT" qn-i-wifi "$NS_INET"
    veth qn-mob "$NS_CLIENT" qn-i-mob "$NS_INET"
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
    ip -n "$NS_CLIENT" link set qn-mob down
}

# uplink wifi|mobile: emulate NetworkManager switching the active connection:
# addresses, default routes and a regenerated regular /etc/resolv.conf.
uplink() {
    local ns
    case "$1" in
    wifi)
        ip -n "$NS_CLIENT" addr flush dev qn-mob 2>/dev/null || :
        ip -n "$NS_CLIENT" link set qn-mob down
        ip -n "$NS_CLIENT" link set qn-wifi up
        ip -n "$NS_CLIENT" addr add 192.168.71.10/24 dev qn-wifi 2>/dev/null || :
        ip -n "$NS_CLIENT" -6 addr add 2001:db8:71::10/64 dev qn-wifi nodad 2>/dev/null || :
        ip -n "$NS_CLIENT" route replace default via 192.168.71.1 dev qn-wifi metric 600
        ip -n "$NS_CLIENT" -6 route replace default via 2001:db8:71::1 dev qn-wifi metric 600
        ns=$WIFI_DNS ;;
    mobile)
        ip -n "$NS_CLIENT" addr flush dev qn-wifi 2>/dev/null || :
        ip -n "$NS_CLIENT" link set qn-wifi down
        ip -n "$NS_CLIENT" link set qn-mob up
        ip -n "$NS_CLIENT" addr add 100.72.0.10/24 dev qn-mob 2>/dev/null || :
        ip -n "$NS_CLIENT" route replace default via 100.72.0.1 dev qn-mob metric 700
        ns=$MOBILE_DNS ;;
    esac
    local conf="# Generated by NetworkManager\nsearch lan\n"
    for n in $ns; do conf="${conf}nameserver $n\n"; done
    # NetworkManager replaces the file atomically (rename).
    printf "$conf" | cx sh -c 'cat >/etc/resolv.conf.qa-new && chmod 0644 /etc/resolv.conf.qa-new && mv /etc/resolv.conf.qa-new /etc/resolv.conf'
    log "uplink now $1 (resolv.conf: $(echo $ns))"
    sleep 1
}

# start_services runs the upstream observer DNS, public web and UDP echo in the
# core, with packet captures on both client uplinks.
start_services() {
    cat >"$OUT/zone.txt" <<EOF
$PUBLIC_NAME $PUBLIC4
$PUBLIC_NAME $PUBLIC6
$RTP_NAME $RTP4
$RTP_NAME $RTP6
$V4ONLY_NAME $PUBLIC4
EOF
    inet "$NETLABD" dns -listen 192.168.71.1,2001:db8:71::1,100.72.0.1,198.51.100.53,2001:db8:53::53,198.18.3.1 \
        -zone "$OUT/zone.txt" -log "$OUT/upstream-dns.jsonl" >"$OUT/dns.out" 2>&1 &
    inet "$NETLABD" http -listen "$PUBLIC4:80,[$PUBLIC6]:80" -label PUBLIC_WEB -log "$OUT/public-http.jsonl" >"$OUT/http.out" 2>&1 &
    inet "$NETLABD" udpecho -listen "$RTP4:5004,[$RTP6]:5004" >"$OUT/udpecho.out" 2>&1 &
    inet tcpdump -n -U -i qn-i-wifi -w "$OUT/uplink-wifi.pcap" >/dev/null 2>&1 &
    inet tcpdump -n -U -i qn-i-mob -w "$OUT/uplink-mobile.pcap" >/dev/null 2>&1 &
    sleep 1
    grep -q READY "$OUT/dns.out" && grep -q READY "$OUT/http.out" && grep -q READY "$OUT/udpecho.out" || die "fixtures did not start"
}

# snapshot NAME: client network state Sol could touch.
snapshot() {
    local f="$OUT/state/$1"
    mkdir -p "$OUT/state"
    {
        echo "## ip -4 route show table all"; ip -n "$NS_CLIENT" -4 route show table all
        echo "## ip -6 route show table all"; ip -n "$NS_CLIENT" -6 route show table all | grep -v '^local\|^multicast\|^anycast'
        echo "## ip rule"; ip -n "$NS_CLIENT" rule; ip -n "$NS_CLIENT" -6 rule
        echo "## links"; ip -n "$NS_CLIENT" -br link | awk '{print $1, $2}'
        echo "## addresses"; ip -n "$NS_CLIENT" -br addr
        echo "## nft"; ip netns exec "$NS_CLIENT" nft list ruleset 2>&1
        echo "## resolv.conf"; cx cat /etc/resolv.conf; cx ls -l /etc/resolv.conf | awk '{print $1, $NF}'
        echo "## resolved"; cx systemctl is-active systemd-resolved; cx systemctl is-enabled systemd-resolved
        echo "## resolvectl status"; cx resolvectl status 2>&1 | grep -v 'Current DNS Server'
        echo "## resolved.conf.d"; cx sh -c 'ls -la /etc/systemd/resolved.conf.d /run/systemd/resolved.conf.d 2>&1'
        echo "## nsswitch hosts"; cx grep '^hosts' /etc/nsswitch.conf
        echo "## sysctl"; ip netns exec "$NS_CLIENT" sysctl net.ipv4.ip_forward net.ipv6.conf.all.forwarding
        echo "## /etc/hosts"; cx cat /etc/hosts
    } >"$f" 2>&1
}

# public_checks TAG: ordinary internet from the client right now (fresh lookups and connections).
public_checks() {
    local tag=$1 d="$OUT/public/$1" ok=1 t0 t1
    mkdir -p "$d"
    t0=$(date +%s%N)
    cu timeout 10 getent ahosts "$PUBLIC_NAME" >"$d/getent.txt" 2>&1 || ok=0
    t1=$(date +%s%N)
    local v4ok=0 v6ok=0
    cu timeout 10 curl -sS -4 --noproxy '*' -m 8 "http://$PUBLIC_NAME/" -o "$d/curl4.html" -w '%{http_code} %{remote_ip} %{time_total}\n' >"$d/curl4.txt" 2>&1 &&
        grep -q NETLAB_MARKER "$d/curl4.html" && v4ok=1
    cu timeout 10 curl -sS -6 --noproxy '*' -m 8 "http://$PUBLIC_NAME/" -o "$d/curl6.html" -w '%{http_code} %{remote_ip} %{time_total}\n' >"$d/curl6.txt" 2>&1 &&
        grep -q NETLAB_MARKER "$d/curl6.html" && v6ok=1
    # Default curl (Happy Eyeballs over whatever the OS offers), as an app would connect.
    local defok=0
    cu timeout 12 curl -sS --noproxy '*' -m 10 "http://$PUBLIC_NAME/" -o "$d/curl.html" -w '%{http_code} %{remote_ip} %{time_total}\n' >"$d/curl.txt" 2>&1 &&
        grep -q NETLAB_MARKER "$d/curl.html" && defok=1
    local rtp4 udpok=0
    rtp4=$(cu getent ahostsv4 "$RTP_NAME" 2>/dev/null | awk 'NR==1{print $1}')
    if [ -n "$rtp4" ]; then
        cu timeout 15 netlabd udpprobe -target "$rtp4:5004" -count 150 -interval 20ms >"$d/udp4.json" 2>&1 &&
            [ "$(jq -r '.loss_pct < 2' "$d/udp4.json")" = true ] && udpok=1
    fi
    local udp6ok=na
    if ip -n "$NS_CLIENT" -6 route show default | grep -q default; then
        udp6ok=0
        cu timeout 15 netlabd udpprobe -target "[$RTP6]:5004" -count 100 -interval 20ms >"$d/udp6.json" 2>&1 &&
            [ "$(jq -r '.loss_pct < 2' "$d/udp6.json")" = true ] && udp6ok=1
    fi
    local dnsms=$(((t1 - t0) / 1000000))
    local summary="dns=$ok(${dnsms}ms) http4=$v4ok http6=$v6ok http=$defok udp4=$udpok udp6=$udp6ok"
    echo "$summary" >"$d/summary.txt"
    local want6=1
    ip -n "$NS_CLIENT" -6 route show default | grep -q default || want6=0
    if [ "$ok" = 1 ] && [ "$v4ok" = 1 ] && [ "$defok" = 1 ] && [ "$udpok" = 1 ] &&
        { [ "$want6" = 0 ] || { [ "$v6ok" = 1 ] && [ "$udp6ok" = 1 ]; }; }; then
        result "public.$tag" pass "$summary" "public/$tag"
    else
        result "public.$tag" fail "$summary" "public/$tag"
    fi
}

# sol_queries_since LINE: upstream observer queries for .sol names after line N of the log.
sol_queries_since() {
    tail -n "+$(($1 + 1))" "$OUT/upstream-dns.jsonl" 2>/dev/null | jq -c 'select(.qname | test("(^|\\.)sol$"))' 2>/dev/null
}
dnslines() { wc -l <"$OUT/upstream-dns.jsonl" 2>/dev/null || echo 0; }

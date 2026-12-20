# Anchor exit checks for a build that exposes the production exit control API
# (acc2.sh sources this only then). Interface (INTERFACES.md, "exit control API",
# wt-anchor): action sol.solnet.exit, operation status|on|off|offer|unoffer|
# authorize|revoke, device=<52-char ID>, home_lan=on|off, subnets=<CIDRs>;
# sol.solnet.status and every exit operation return the "exit" object
# (available, unavailable, mode, anchor, state, reason, guard, handshake, tunnel,
# home_lan, serve{...}). Everything goes through the local admin API (`sol do`),
# as the Devices page does.
#
# Evidence model: traffic counts as "through the Anchor" only if (1) every public
# HTTP server, the UDP echo and the upstream DNS observer saw the Anchor's uplink
# address as the source, (2) the independent capture on the core side of the
# client's uplink saw no packet to any public host or resolver, and (3) the
# capture on the Anchor's uplink did see that traffic. "Blocked" means every
# attempt failed, no public server saw anything, and the client-uplink capture
# saw nothing. A same-device capture or a UI state is never evidence.

# ---- Control (one place; matches wt-anchor's exitActions()).
xc() { cl_do sol.solnet.exit --operation "$@"; }      # client
xa() { anc_do sol.solnet.exit --operation "$@"; }     # Anchor owner
xp() { peer_do sol.solnet.exit --operation "$@"; }    # unapproved peer
exit_field() { cl_do sol.solnet.exit --operation status 2>/dev/null | jq -r "(.exit // .) | $1 // empty" 2>/dev/null; }
exit_state() { local s; s=$(exit_field .state); echo "${s:-none}"; }
# wait_state WANT SECONDS: until the client's exit state is WANT (regex); prints the last state.
wait_state() {
    local s i
    for i in $(seq 1 "$2"); do
        s=$(exit_state)
        echo "$s" | grep -qE "^($1)$" && { echo "$s"; return 0; }
        sleep 1
    done
    echo "$s"; return 1
}
client_pid() { pgrep -u apv -f 'sol run --dir' | head -1; }
anchor_pid() { pgrep -f "sol run --dir $ANCHOR_DIR" | head -1; }
PUBF='host 203.0.113.80 or host 203.0.113.81 or host 203.0.113.90 or host 2001:db8:80::80 or host 2001:db8:80::81 or host 2001:db8:90::90 or port 53 or host 10.77.0.10'

# obs_start DIR / obs_stop DIR: independent captures on the core side of the client
# uplinks (Wi-Fi, mobile) and of the Anchor uplink, filtered to public hosts and DNS.
obs_start() {
    mkdir -p "$1"; chmod 0777 "$1"
    local i
    for i in qn-i-wifi qn-i-mob qn-i-anchor; do
        # An administratively down link (the cut Anchor uplink) cannot be captured and carries nothing.
        if ! ip -n "$NS_INET" -o link show "$i" | grep -qE '<([^>]*,)?UP[,>]'; then echo down >"$1/obs-$i.down"; continue; fi
        inet "$QX/tcpdump" -Z root -n -U -i "$i" -w "$1/obs-$i.pcap" "$PUBF" >"$1/obs-$i.log" 2>&1 </dev/null &
        echo $! >>"$1/obs.pids"
    done
    sleep 1
}
obs_stop() {
    sleep 1
    kill $(cat "$1/obs.pids") 2>/dev/null; sleep 1; rm -f "$1/obs.pids"
    local i
    OBS_ERR=0
    for i in qn-i-wifi qn-i-mob qn-i-anchor; do
        [ -e "$1/obs-$i.down" ] && { : >"$1/obs-$i.txt"; continue; }
        "$QX/tcpdump" -Z root -n -r "$1/obs-$i.pcap" >"$1/obs-$i.txt" 2>"$1/obs-$i.read.log"
        # A capture that has packets but reads back empty means the observer is broken, not quiet.
        [ "$(stat -c %s "$1/obs-$i.pcap" 2>/dev/null || echo 0)" -gt 24 ] && [ ! -s "$1/obs-$i.txt" ] && OBS_ERR=1
        grep -q 'listening on' "$1/obs-$i.log" || OBS_ERR=1
    done
    OBS_CLIENT=$(cat "$1/obs-qn-i-wifi.txt" "$1/obs-qn-i-mob.txt" | wc -l)
    OBS_ANCHOR=$(wc -l <"$1/obs-qn-i-anchor.txt")
}
logs_mark() { L_HTTP=$(cat "$OUT/public-http.jsonl" "$OUT/public2-http.jsonl" | wc -l); L_DNS=$(dnslines); L_UDP=$(wc -l <"$OUT/udpecho2.jsonl"); }
logs_since() { # logs_since DIR: what the public side saw since logs_mark
    cat "$OUT/public-http.jsonl" "$OUT/public2-http.jsonl" | tail -n "+$((L_HTTP + 1))" >"$1/http-seen.jsonl"
    tail -n "+$((L_DNS + 1))" "$OUT/upstream-dns.jsonl" >"$1/dns-seen.jsonl"
    tail -n "+$((L_UDP + 1))" "$OUT/udpecho2.jsonl" >"$1/udp-seen.jsonl"
}
# not_from_anchor FILE: lines whose client is not the Anchor's uplink address.
not_from_anchor() { grep -v -e "\"client\":\"$ANCHOR_UP4:" -e "\"client\":\"\\[$ANCHOR_UP6\\]:" "$1" | grep . || :; }

# try_public DIR: fresh v4/v6 HTTP, RTP-like UDP v4/v6 and a glibc DNS lookup as the
# desktop user; sets T_OK (all worked) and T_NONE (nothing worked).
try_public() {
    local d=$1 h ok=0 bad=0
    : >"$d/http.txt"
    for h in $HTTP_HOSTS4; do
        if cu curl -sS --noproxy '*' -m 8 -o /dev/null -w "$h %{http_code} %{local_ip}\n" "http://$h/" >>"$d/http.txt" 2>&1; then ok=$((ok + 1)); else bad=$((bad + 1)); fi
    done
    for h in $HTTP_HOSTS6; do
        if cu curl -sS --noproxy '*' -m 8 -o /dev/null -w "$h %{http_code} %{local_ip}\n" "http://[$h]/" >>"$d/http.txt" 2>&1; then ok=$((ok + 1)); else bad=$((bad + 1)); fi
    done
    cu timeout 15 netlabd udpprobe -target "$RTP4:5006" -count 100 -interval 20ms >"$d/udp4.json" 2>&1
    # "Works" means the flow gets through; TCG under shared load drops a few packets, so the
    # loss figures are reported, not judged here (quality is not what this lab can measure).
    [ "$(jq -r '.loss_pct < 20' "$d/udp4.json" 2>/dev/null)" = true ] && ok=$((ok + 1)) || bad=$((bad + 1))
    cu timeout 15 netlabd udpprobe -target "[$RTP6]:5006" -count 100 -interval 20ms >"$d/udp6.json" 2>&1
    [ "$(jq -r '.loss_pct < 20' "$d/udp6.json" 2>/dev/null)" = true ] && ok=$((ok + 1)) || bad=$((bad + 1))
    if cu timeout 10 getent ahostsv4 "$PUBLIC_NAME" >"$d/dns.txt" 2>&1; then ok=$((ok + 1)); else bad=$((bad + 1)); fi
    T_OK=0; T_NONE=0
    [ "$bad" = 0 ] && T_OK=1
    [ "$ok" = 0 ] && T_NONE=1
    echo "ok=$ok failed=$bad udp-loss v4=$(jq -r .loss_pct "$d/udp4.json" 2>/dev/null)% v6=$(jq -r .loss_pct "$d/udp6.json" 2>/dev/null)%" >"$d/attempts.txt"
}

# through_anchor TAG CHECK: pass only with all three kinds of evidence (see top).
through_anchor() {
    local d="$OUT/exit/$1" why=""
    mkdir -p "$d"; chmod 0777 "$d"
    exit_field . >"$d/exit-status.json"
    logs_mark; obs_start "$d"
    try_public "$d"
    obs_stop "$d"; logs_since "$d"
    not_from_anchor "$d/http-seen.jsonl" >"$d/http-not-anchor.jsonl"
    not_from_anchor "$d/dns-seen.jsonl" >"$d/dns-not-anchor.jsonl"
    not_from_anchor "$d/udp-seen.jsonl" >"$d/udp-not-anchor.jsonl"
    [ "$OBS_ERR" = 0 ] || why="$why an observer capture failed or could not be read;"
    [ "$T_OK" = 1 ] || why="$why some requests failed ($(cat "$d/attempts.txt"));"
    [ -s "$d/http-not-anchor.jsonl" ] && why="$why public HTTP saw a non-Anchor source;"
    [ -s "$d/dns-not-anchor.jsonl" ] && why="$why upstream DNS saw a non-Anchor source;"
    [ -s "$d/udp-not-anchor.jsonl" ] && why="$why UDP echo saw a non-Anchor source;"
    [ "$(wc -l <"$d/http-seen.jsonl")" -ge 4 ] || why="$why public HTTP saw $(wc -l <"$d/http-seen.jsonl")/4 requests;"
    [ "$(grep -c . "$d/udp-seen.jsonl")" -ge 2 ] || why="$why UDP echo saw $(grep -c . "$d/udp-seen.jsonl")/2 flows;"
    [ "$OBS_CLIENT" = 0 ] || why="$why client-uplink observer saw $OBS_CLIENT public/DNS packets;"
    [ "$OBS_ANCHOR" -gt 0 ] || why="$why Anchor-uplink observer saw nothing;"
    local s="state=$(jq -r .state "$d/exit-status.json" 2>/dev/null) handshake=$(jq -r .handshake "$d/exit-status.json" 2>/dev/null); $(cat "$d/attempts.txt"); client-uplink pkts=$OBS_CLIENT, Anchor-uplink pkts=$OBS_ANCHOR; sources: http $(jq -r .client "$d/http-seen.jsonl" 2>/dev/null | sed 's/:[0-9]*$//' | sort -u | tr '\n' ' ')dns $(jq -r .client "$d/dns-seen.jsonl" 2>/dev/null | sed 's/:[0-9]*$//' | sort -u | tr '\n' ' ')udp $(jq -r .client "$d/udp-seen.jsonl" 2>/dev/null | sed 's/:[0-9]*$//' | sort -u | tr '\n' ' ')"
    if [ -z "$why" ]; then result "exit.$2" pass "through the Anchor only: $s" "exit/$1"
    else result "exit.$2" fail "${why% ;} | $s" "exit/$1"; fi
}

# blocked TAG CHECK: fail closed: nothing works, nothing reaches the public side,
# nothing leaves the client uplink.
blocked() {
    local d="$OUT/exit/$1" why=""
    mkdir -p "$d"; chmod 0777 "$d"
    exit_field . >"$d/exit-status.json" 2>&1
    nft list table inet sol_exit >"$d/nft-sol_exit.txt" 2>&1
    logs_mark; obs_start "$d"
    try_public "$d"
    obs_stop "$d"; logs_since "$d"
    [ "$OBS_ERR" = 0 ] || why="$why an observer capture failed or could not be read;"
    [ "$T_NONE" = 1 ] || why="$why some requests worked ($(cat "$d/attempts.txt"));"
    local seen=$(( $(grep -c . "$d/http-seen.jsonl") + $(grep -c '"qname":"www.netlab-public.com"' "$d/dns-seen.jsonl") + $(grep -c . "$d/udp-seen.jsonl") ))
    [ "$seen" = 0 ] || why="$why public side saw $seen requests;"
    [ "$OBS_CLIENT" = 0 ] || why="$why client-uplink observer saw $OBS_CLIENT public/DNS packets (fallback/leak);"
    local s="state=$(jq -r '.state // "?"' "$d/exit-status.json" 2>/dev/null) reason=$(jq -r '.reason // ""' "$d/exit-status.json" 2>/dev/null) guard=$(jq -r .guard "$d/exit-status.json" 2>/dev/null); nft sol_exit table $(grep -q '^table inet sol_exit' "$d/nft-sol_exit.txt" && echo present || echo absent); $(cat "$d/attempts.txt"); client-uplink pkts=$OBS_CLIENT"
    if [ -z "$why" ]; then result "exit.$2" pass "fail closed: $s" "exit/$1"
    else result "exit.$2" fail "${why% ;} | $s" "exit/$1"; fi
}

# refused CHECK FILE CMD...: the operation must fail and leave the client exit off.
refused() {
    local c=$1 f=$2; shift 2
    "$@" >"$OUT/exit/$f" 2>&1; local rc=$?
    local st; st=$(exit_state)
    if [ "$rc" != 0 ] && [ "$st" = off ]; then result "exit.$c" pass "refused (rc=$rc): $(tr '\n' ' ' <"$OUT/exit/$f" | cut -c1-200); client exit state $st" "exit/$f"
    else result "exit.$c" fail "rc=$rc, client exit state $st: $(tr '\n' ' ' <"$OUT/exit/$f" | cut -c1-200)" "exit/$f"; fi
}

lan_try() { # lan_try FILE: the mock Proxmox UI over HTTPS from the desktop user
    cu curl -sSk --noproxy '*' -m 8 -o /dev/null -w '%{http_code} %{local_ip}\n' "$LAN_HTTPS" >"$1" 2>&1
}

run_exit_checks() {
    mkdir -p "$OUT/exit"; chmod 0777 "$OUT/exit"
    result exit.interface info "production exit API found (sol.solnet.exit + status.exit); hooks in guest/exit-checks.sh" actions.txt
    # 1. Honest availability for an ordinary unprivileged desktop install.
    cl_do sol.solnet.status | jq '.exit' >"$OUT/exit/status-unprivileged.json" 2>&1
    local av un
    av=$(jq -r '.available' "$OUT/exit/status-unprivileged.json"); un=$(jq -r '.unavailable // ""' "$OUT/exit/status-unprivileged.json")
    if [ "$av" = false ] && [ -n "$un" ]; then result exit.available-honest pass "unprivileged client reports exit unavailable: $un" exit/status-unprivileged.json
    elif [ "$av" = true ]; then result exit.available-honest info "unprivileged client reports exit available (CapEff: $(grep CapEff /proc/$(client_pid)/status 2>/dev/null | awk '{print $2}'))" exit/status-unprivileged.json
    else result exit.available-honest fail "available=$av unavailable='$un'" exit/status-unprivileged.json; fi
    refused unprivileged-refused unprivileged-on.txt xc on --device "$ANCHOR_ID"

    # 2. The client gets CAP_NET_ADMIN the way the code documents (file capability on
    # the binary), then restarts. This is a lab setup step, recorded as such.
    cu sol stop >"$OUT/exit/client-cap.txt" 2>&1
    setcap cap_net_admin+ep /usr/local/bin/sol >>"$OUT/exit/client-cap.txt" 2>&1
    getcap /usr/local/bin/sol >>"$OUT/exit/client-cap.txt" 2>&1
    cu sol start >>"$OUT/exit/client-cap.txt" 2>&1
    wait_anchor_reachable 90
    grep CapEff "/proc/$(client_pid)/status" >>"$OUT/exit/client-cap.txt" 2>&1
    result setup.client-capability info "lab: setcap cap_net_admin+ep on /usr/local/bin/sol and restart (TASKS.md legacy path): $(getcap /usr/local/bin/sol 2>&1)" exit/client-cap.txt
    cl_do sol.solnet.status | jq '.exit' >"$OUT/exit/status-privileged.json" 2>&1
    if [ "$(jq -r .available "$OUT/exit/status-privileged.json")" != true ]; then
        result exit.available-with-capability fail "client still reports exit unavailable: $(jq -r .unavailable "$OUT/exit/status-privileged.json")" exit/status-privileged.json
        for c in not-anchor-refused not-offered-refused not-authorized-refused refused-leaves-no-state unauthorized-device-refused-by-anchor \
            opt-in-authorized traffic-wifi control-survives home-lan-off-unreachable dns-resolvconf-untouched client-uplink-change \
            traffic-mobile-v4only client-daemon-death client-daemon-restart anchor-daemon-death anchor-daemon-restart anchor-unreachable \
            anchor-unreachable-recovers revocation reauthorize-recovers home-lan-on home-lan-option-off explicit-off-restores public-direct-after-off; do
            result "exit.$c" could-not-run "client exit unavailable even with CAP_NET_ADMIN" exit/status-privileged.json
        done
        return
    fi
    result exit.available-with-capability pass "client reports exit available with CAP_NET_ADMIN" exit/status-privileged.json
    snapshot X1-before-exit

    # 3. Refusals: not an Anchor, not offered, not authorized; the Anchor refuses an
    # unauthorized paired device. None may leave state behind.
    refused not-anchor-refused on-peer.txt xc on --device "$PEER_ID"
    refused not-anchor-refused-anchor-unflagged on-anchor-unflagged.txt xc on --device "$ANCHOR_ID"
    anc sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1   # owner's prerequisite (Sol never changes it)
    anc_do sol.devices.set --device "$ANCHOR_ID" --anchor on >"$OUT/exit/anchor-flag.txt" 2>&1
    for _ in $(seq 1 60); do xa status 2>/dev/null | jq -e '(.exit // .).serve.anchor == true' >/dev/null 2>&1 && break; sleep 1; done
    sleep 5   # the flag must also reach the client's copy of the list
    refused not-offered-refused on-not-offered.txt xc on --device "$ANCHOR_ID"
    xa offer >"$OUT/exit/anchor-offer.txt" 2>&1
    result setup.anchor-offer "$([ $? = 0 ] && echo info || echo fail)" "Anchor owner: forwarding sysctls on, Anchor flag on, offer: $(jq -c '(.exit // .).serve | {available,unavailable,anchor,offer}' "$OUT/exit/anchor-offer.txt" 2>/dev/null || tail -1 "$OUT/exit/anchor-offer.txt")" exit/anchor-offer.txt
    refused not-authorized-refused on-not-authorized.txt xc on --device "$ANCHOR_ID"
    snapshot X1b-after-refusals
    state_diff X1-before-exit X1b-after-refusals >"$OUT/state/diff-X1-X1b.txt" &&
        result exit.refused-leaves-no-state pass "refused attempts changed no client network state" state/diff-X1-X1b.txt ||
        result exit.refused-leaves-no-state fail "refused attempts left client network state" state/diff-X1-X1b.txt
    peer sysctl -qw net.ipv4.conf.all.src_valid_mark=0 2>/dev/null
    xp on --device "$ANCHOR_ID" >"$OUT/exit/peer-on.txt" 2>&1; local prc=$?
    xa status >"$OUT/exit/anchor-after-peer.json" 2>&1
    if [ "$prc" != 0 ] && ! jq -e --arg p "$PEER_ID" '(.exit // .).serve.clients[]? | select(.device==$p)' "$OUT/exit/anchor-after-peer.json" >/dev/null 2>&1; then
        result exit.unauthorized-device-refused-by-anchor pass "Anchor refused the unapproved paired peer (rc=$prc): $(tr '\n' ' ' <"$OUT/exit/peer-on.txt" | cut -c1-160)" exit/peer-on.txt
    else result exit.unauthorized-device-refused-by-anchor fail "peer rc=$prc; Anchor clients: $(jq -c '(.exit // .).serve.clients' "$OUT/exit/anchor-after-peer.json" 2>/dev/null)" exit/peer-on.txt; fi

    # 4. Authorized opt-in (no home LAN), traffic on Wi-Fi with a voice-like flow running.
    xa authorize --device "$CLIENT_ID" --home_lan off >"$OUT/exit/authorize.txt" 2>&1
    local t0=$(ms)
    xc on --device "$ANCHOR_ID" >"$OUT/exit/on.txt" 2>&1; local orc=$?
    local st; st=$(wait_state active 30)
    if [ "$orc" = 0 ] && [ "$st" = active ]; then result exit.opt-in-authorized pass "exit active through the authorized Anchor after $(($(ms) - t0))ms" exit/on.txt
    else result exit.opt-in-authorized fail "rc=$orc state=$st: $(tr '\n' ' ' <"$OUT/exit/on.txt" | cut -c1-200)" exit/on.txt; fi
    snapshot X2-exit-on
    { echo "## ip rule"; ip rule; ip -6 rule; echo "## table 21327"; ip route show table 21327; ip -6 route show table 21327
      echo "## nft sol_exit"; nft list table inet sol_exit; echo "## sole0"; ip addr show sole0; } >"$OUT/exit/os-state-on.txt" 2>&1
    long_udp_start exitwifi 60
    through_anchor on-wifi traffic-wifi
    if cl_do sol.solnet.status >"$OUT/exit/status-during-exit.json" 2>&1 &&
        [ "$(jq -r '[.devices[]|select(.name=="Anchor")][0].reachable' "$OUT/exit/status-during-exit.json")" = true ]; then
        result exit.control-survives pass "admin API answers and the Solnet session to the Anchor stays reachable while exit is on" exit/status-during-exit.json
    else result exit.control-survives fail "client status or Solnet reachability failed while exit on" exit/status-during-exit.json; fi
    diff -u "$OUT/state/X1-before-exit/resolv.conf" "$OUT/state/X2-exit-on/resolv.conf" >"$OUT/exit/resolvconf-diff.txt" &&
        result exit.dns-resolvconf-untouched pass "resolv.conf not edited by exit on (DNS captured in the kernel)" exit/resolvconf-diff.txt ||
        result exit.dns-resolvconf-untouched info "resolv.conf changed while exit on" exit/resolvconf-diff.txt
    local p0; p0=$(grep -c . "$OUT/proxmox.jsonl")
    lan_try "$OUT/exit/lan-without-option.txt"
    if [ "$(grep -c . "$OUT/proxmox.jsonl")" = "$p0" ]; then result exit.home-lan-off-unreachable pass "home LAN not reachable without the separate home-LAN option: $(cat "$OUT/exit/lan-without-option.txt" | tr '\n' ' ')" exit/lan-without-option.txt
    else result exit.home-lan-off-unreachable fail "mock Proxmox reached without the home-LAN option" exit/lan-without-option.txt; fi
    long_udp_wait exitwifi
    jq -c '{sent,received,loss_pct,jitter_ms,rtt_p95_ms}' "$OUT/public/long-exitwifi.json" >"$OUT/exit/long-exitwifi.summary" 2>&1
    result exit.voice-flow-on info "voice-like flow started with exit on: $(cat "$OUT/exit/long-exitwifi.summary")" public/long-exitwifi.json

    # 5. Client uplink change to IPv4-only mobile: recovers, both families through the Anchor.
    t0=$(ms)
    uplink mobile
    st=$(wait_state active 90)
    [ "$st" = active ] && result exit.client-uplink-change pass "exit active again $(($(ms) - t0))ms after moving to the IPv4-only mobile uplink" exit/on.txt ||
        result exit.client-uplink-change fail "state $st 90s after the uplink change ($(exit_field .reason))" exit/on.txt
    through_anchor on-mobile traffic-mobile-v4only
    uplink wifi
    wait_state active 90 >/dev/null

    # 6. Client daemon death: the guard must hold; restart restores the exit.
    local cpid; cpid=$(client_pid)
    kill -KILL "$cpid" 2>/dev/null; sleep 3
    blocked client-dead client-daemon-death
    cu sol start >"$OUT/exit/client-restart.txt" 2>&1
    t0=$(ms); st=$(wait_state active 90)
    [ "$st" = active ] && result exit.client-daemon-restart pass "restarted client daemon (killed pid $cpid) back to active in $(($(ms) - t0))ms" exit/client-restart.txt ||
        result exit.client-daemon-restart fail "state $st after client restart ($(exit_field .reason))" exit/client-restart.txt
    through_anchor after-client-restart traffic-after-client-restart

    # 7. Anchor daemon death and restart.
    local apid; apid=$(anchor_pid)
    kill -KILL "$apid" 2>/dev/null
    st=$(wait_state 'blocked|connecting|failed' 60)
    blocked anchor-dead anchor-daemon-death
    anc sol start --dir "$ANCHOR_DIR" >"$OUT/exit/anchor-restart.txt" 2>&1
    t0=$(ms); st=$(wait_state active 120)
    [ "$st" = active ] && result exit.anchor-daemon-restart pass "client back to active $(($(ms) - t0))ms after the Anchor daemon restarted" exit/anchor-restart.txt ||
        result exit.anchor-daemon-restart fail "state $st after Anchor restart ($(exit_field .reason))" exit/anchor-restart.txt
    through_anchor after-anchor-restart traffic-after-anchor-restart

    # 8. Anchor unreachable (its uplink cut at the core), then back.
    ip -n "$NS_INET" link set qn-i-anchor down
    st=$(wait_state 'blocked|connecting|failed' 90)
    blocked anchor-unreachable anchor-unreachable
    ip -n "$NS_INET" link set qn-i-anchor up
    t0=$(ms); st=$(wait_state active 120)
    [ "$st" = active ] && result exit.anchor-unreachable-recovers pass "back to active $(($(ms) - t0))ms after the Anchor uplink returned" exit/anchor-unreachable ||
        result exit.anchor-unreachable-recovers fail "state $st after the Anchor uplink returned ($(exit_field .reason))" exit/anchor-unreachable

    # 9. Revocation by the Anchor owner: blocked, no fallback; a new authorization recovers.
    xa revoke --device "$CLIENT_ID" >"$OUT/exit/revoke.txt" 2>&1
    st=$(wait_state 'blocked|connecting|failed' 60)
    blocked revoked revocation
    xa authorize --device "$CLIENT_ID" --home_lan off >"$OUT/exit/reauthorize.txt" 2>&1
    t0=$(ms); st=$(wait_state active 120)
    [ "$st" = active ] && result exit.reauthorize-recovers pass "active again $(($(ms) - t0))ms after a new authorization" exit/reauthorize.txt ||
        result exit.reauthorize-recovers fail "state $st after re-authorization ($(exit_field .reason))" exit/reauthorize.txt

    # 10. Home LAN: a separate owner-approved option, never implied by the exit.
    xa offer --subnets 10.77.0.0/24 >"$OUT/exit/offer-lan.txt" 2>&1
    xa authorize --device "$CLIENT_ID" --home_lan on >"$OUT/exit/authorize-lan.txt" 2>&1
    xc on --device "$ANCHOR_ID" --home_lan on >"$OUT/exit/on-lan.txt" 2>&1
    wait_state active 60 >/dev/null
    local ld="$OUT/exit/home-lan"; mkdir -p "$ld"; chmod 0777 "$ld"
    p0=$(grep -c . "$OUT/proxmox.jsonl")
    obs_start "$ld"; lan_try "$ld/curl.txt"; obs_stop "$ld"
    tail -n "+$((p0 + 1))" "$OUT/proxmox.jsonl" >"$ld/proxmox-seen.jsonl"
    exit_field .home_lan >"$ld/home-lan-status.json"
    if grep -q '^200 ' "$ld/curl.txt" && grep -q '"client":"10.77.0.1:' "$ld/proxmox-seen.jsonl" && [ "$OBS_CLIENT" = 0 ] && [ "$OBS_ERR" = 0 ]; then
        result exit.home-lan-on pass "mock Proxmox (HTTPS) reached via the Anchor (seen from 10.77.0.1), nothing on the client uplink; routes $(jq -c .routes "$ld/home-lan-status.json")" exit/home-lan
    else result exit.home-lan-on fail "curl $(tr '\n' ' ' <"$ld/curl.txt"); Proxmox saw $(jq -r .client "$ld/proxmox-seen.jsonl" 2>/dev/null | tr '\n' ' '); client-uplink pkts=$OBS_CLIENT" exit/home-lan; fi
    xc on --device "$ANCHOR_ID" --home_lan off >"$OUT/exit/on-lan-off.txt" 2>&1
    wait_state active 60 >/dev/null
    p0=$(grep -c . "$OUT/proxmox.jsonl")
    lan_try "$OUT/exit/lan-option-off.txt"
    [ "$(grep -c . "$OUT/proxmox.jsonl")" = "$p0" ] && result exit.home-lan-option-off pass "home LAN unreachable again once the client turned the option off" exit/lan-option-off.txt ||
        result exit.home-lan-option-off fail "mock Proxmox still reached after home_lan off" exit/lan-option-off.txt

    # 11. Explicit Off: exactly the state before exit, and ordinary direct internet.
    xc off >"$OUT/exit/off.txt" 2>&1
    sleep 2
    snapshot X3-exit-off
    state_diff X1-before-exit X3-exit-off >"$OUT/state/diff-X1-X3.txt" &&
        result exit.explicit-off-restores pass "Off restored routes, rules, nft, links, addresses, resolv.conf, sysctls exactly" state/diff-X1-X3.txt ||
        result exit.explicit-off-restores fail "state after Off differs from before exit (see diff)" state/diff-X1-X3.txt
    local od="$OUT/exit/after-off"; mkdir -p "$od"; chmod 0777 "$od"
    logs_mark; obs_start "$od"; try_public "$od"; obs_stop "$od"; logs_since "$od"
    if [ "$T_OK" = 1 ] && grep -q '"client":"192.168.71.10:' "$od/http-seen.jsonl" && [ "$OBS_CLIENT" -gt 0 ]; then
        result exit.public-direct-after-off pass "ordinary internet direct again from the client's own uplink ($(cat "$od/attempts.txt"))" exit/after-off
    else result exit.public-direct-after-off fail "after Off: $(cat "$od/attempts.txt"), client-uplink pkts=$OBS_CLIENT" exit/after-off; fi
    xa unoffer >/dev/null 2>&1
}

wait_anchor_reachable() {
    local i
    for i in $(seq 1 "$1"); do
        cl_do sol.solnet.status 2>/dev/null | jq -e '[.devices[]|select(.name=="Anchor")][0].reachable == true' >/dev/null 2>&1 && return 0
        sleep 1
    done
    return 1
}

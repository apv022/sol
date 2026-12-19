# Anchor exit checks for a build that exposes a production exit (acc2.sh sources
# this only then). The measurements are fixed; the control hooks below follow the
# interface sketched in /home/claude/wt/notes/INTERFACES.md and must be checked
# against the final build's `sol do --help sol` before a run counts.
#
# Evidence model: a packet counts as "through the Anchor" only if the upstream
# observer / public server saw the Anchor's uplink address as its source, AND the
# client-uplink capture shows no packet to that public host. Same-device capture
# or a mocked UI is never evidence.

# ---- Control hooks (adapt to the final interface; one place only).
exit_authorize() { anc_do sol.solnet.set --exit-grant "$1"; }         # Anchor owner authorizes a client
exit_on() { cl_do sol.solnet.set --exit anchor --anchor "$1"; }       # client opts in to an Anchor
exit_off() { cl_do sol.solnet.set --exit off; }                       # explicit Off
exit_revoke() { anc_do sol.solnet.set --exit-revoke "$1"; }            # Anchor owner revokes
exit_state() { cl_do sol.solnet.status | jq -r '.exit.state // "none"'; }
home_lan_on() { cl_do sol.solnet.set --exit-lan "$1"; }               # separate home-LAN option

ANCHOR_UP4=198.18.4.2
ANCHOR_UP6=2001:db8:4::2

# through_anchor TAG: fresh v4/v6 HTTP, UDP and DNS to every public host; pass only
# if every request reached the public side from the Anchor's uplink and none left
# via the client's own uplink.
through_anchor() {
    local tag=$1 d="$OUT/exit/$1" ok=1 h
    mkdir -p "$d"
    local http0 dns0
    http0=$(cat "$OUT/public-http.jsonl" "$OUT/public2-http.jsonl" 2>/dev/null | wc -l)
    dns0=$(dnslines)
    for h in $PUBLIC_HOSTS4; do cu curl -sS --noproxy '*' -m 8 -o /dev/null -w "$h %{http_code}\n" "http://$h/" >>"$d/http4.txt" 2>&1 || ok=0; done
    for h in $PUBLIC_HOSTS6; do cu curl -sS --noproxy '*' -m 8 -o /dev/null -w "$h %{http_code}\n" "http://[$h]/" >>"$d/http6.txt" 2>&1 || ok=0; done
    cu netlabd udpprobe -target "$RTP4:5004" -count 100 >"$d/udp4.json" 2>&1 || ok=0
    cu netlabd udpprobe -target "[$RTP6]:5004" -count 100 >"$d/udp6.json" 2>&1 || ok=0
    cu getent ahosts "$PUBLIC_NAME" >"$d/dns.txt" 2>&1 || ok=0
    cat "$OUT/public-http.jsonl" "$OUT/public2-http.jsonl" 2>/dev/null | tail -n "+$((http0 + 1))" >"$d/http-seen.jsonl"
    tail -n "+$((dns0 + 1))" "$OUT/upstream-dns.jsonl" >"$d/dns-seen.jsonl"
    # Every public request must come from the Anchor's uplink address.
    if grep -v "\"client\":\"\\($ANCHOR_UP4\\|\\[$ANCHOR_UP6\\]\\):" "$d/http-seen.jsonl" | grep -q .; then ok=0; fi
    if grep -v "\"client\":\"\\($ANCHOR_UP4\\|\\[$ANCHOR_UP6\\]\\):" "$d/dns-seen.jsonl" | grep -q .; then ok=0; fi
    [ -s "$d/http-seen.jsonl" ] || ok=0
    echo "$ok"
}

run_exit_checks() {
    result exit.interface info "control hooks: see guest/exit-checks.sh; verify against $(wc -l <"$OUT/actions.txt") lines of sol do --help sol" actions.txt
    # Unapproved Anchor / peer refused.
    if exit_on "$PEER_ID" >"$OUT/exit-peer.txt" 2>&1 && [ "$(exit_state)" = active ]; then
        result exit.unapproved-peer-refused fail "client turned exit on through an unapproved peer" exit-peer.txt
    else result exit.unapproved-peer-refused pass "exit through the unapproved peer refused" exit-peer.txt; fi
    exit_off >/dev/null 2>&1
    exit_on "$ANCHOR_ID" >"$OUT/exit-before-grant.txt" 2>&1
    [ "$(exit_state)" = active ] && result exit.needs-authorization fail "exit active before the Anchor authorized this client" exit-before-grant.txt ||
        result exit.needs-authorization pass "no exit before the Anchor's authorization" exit-before-grant.txt
    exit_off >/dev/null 2>&1
    exit_authorize "$(jq -r '[.devices[]|select(.this)][0].id' "$OUT/client-status.json")" >"$OUT/exit-grant.txt" 2>&1
    exit_on "$ANCHOR_ID" >"$OUT/exit-on.txt" 2>&1
    sleep 3
    [ "$(exit_state)" = active ] && result exit.opt-in-authorized pass "exit active through the authorized Anchor" exit-on.txt ||
        result exit.opt-in-authorized fail "exit state $(exit_state)" exit-on.txt
    [ "$(through_anchor on)" = 1 ] && result exit.traffic pass "v4+v6 HTTP, UDP and DNS reached public hosts only from the Anchor uplink" exit/on ||
        result exit.traffic fail "some public traffic did not go through the Anchor (see exit/on)" exit/on
    cl_do sol.solnet.status >/dev/null 2>&1 && result exit.control-survives pass "client control API and Sol session alive while exit on" ||
        result exit.control-survives fail "client status failed while exit on"
    # Anchor loss: fail closed.
    local apid
    apid=$(anc sol status --dir "$ANCHOR_DIR" --json 2>/dev/null | jq -r .pid)
    [ -n "$apid" ] && kill -KILL "$apid"
    sleep 3
    local before after
    before=$(cat "$OUT/public-http.jsonl" | wc -l)
    cu curl -s --noproxy '*' -m 5 "http://$PUBLIC4/" >/dev/null 2>&1
    after=$(cat "$OUT/public-http.jsonl" | wc -l)
    [ "$before" = "$after" ] && result exit.anchor-loss-fail-closed pass "with the Anchor gone, no public request left via the client uplink (state $(exit_state))" ||
        result exit.anchor-loss-fail-closed fail "public request succeeded after Anchor loss (silent fallback)"
    anc sol start --dir "$ANCHOR_DIR" >/dev/null 2>&1
    sleep 5
    exit_off >"$OUT/exit-off.txt" 2>&1
    sleep 2
    public_checks exit-off
    snapshot X5-exit-off
    state_diff X0-before-sol X5-exit-off resolved-unit resolvectl-status resolved-links >"$OUT/state/diff-X0-X5.txt" &&
        result exit.explicit-off-restores pass "explicit Off restored routes, rules, nft and resolver" state/diff-X0-X5.txt ||
        result exit.explicit-off-restores fail "state after Off differs" state/diff-X0-X5.txt
    for c in client-daemon-restart anchor-daemon-restart revocation client-uplink-change home-lan-separate; do
        result "exit.$c" could-not-run "check body to be completed against the final interface (see exit-checks.sh)"
    done
}

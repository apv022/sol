#!/bin/bash
# Acceptance 1 inside the lab VM: private routing and .sol DNS on an Arch
# client without breaking ordinary internet. Writes $OUT/results.tsv.
# Run by ../run.sh; can be rerun by hand in the VM: bash /qa/lab/guest/acc1.sh
. /qa/lab/guest/lib.sh
. /qa/lab/guest/sol.sh
. /qa/lab/guest/browser.sh
: "${ACC1_BROWSERS:=brave firefox}"

prepare_client
log "acceptance 1 starting; sol $(sol version 2>&1 | head -1)"
build_topology
start_services || { result setup.fixtures fail "synthetic services did not start"; exit 1; }
uplink wifi
snapshot S0-before-sol
public_checks before-sol

# ---- Pair a client and a homelab over the synthetic internet.
start_homelab || { result setup.homelab fail "homelab node did not start" homelab-init.txt; exit 1; }
start_client_sol || { result setup.client fail "client node did not start" client-init.txt; exit 1; }
pair_nodes || { result setup.pair fail "pairing failed" pair.txt; exit 1; }
homens sol service add git 8383 --http --dir "$HOMEDIR" >"$OUT/service-add.txt" 2>&1
home_do sol.solnet.set --state on >"$OUT/home-solnet-on.json" 2>&1
cl_do sol.solnet.set --state on >"$OUT/client-solnet-on.json" 2>&1
if wait_reachable 90; then result setup.paired pass "Homelab reachable over Solnet (user mode)" client-status.json
else result setup.paired fail "Homelab not reachable over Solnet within 90s" client-status.json; fi
HOMELAB_ID=$(jq -r '[.devices[]|select(.name=="Homelab")][0].id' "$OUT/client-status.json")
FULL=$(jq -r '[.devices[]|select(.name=="Homelab")][0].host' "$OUT/client-status.json")
ALIAS=$(jq -r '[.devices[]|select(.name=="Homelab")][0].alias // empty' "$OUT/client-status.json")
log "homelab $FULL alias ${ALIAS:-none}"
echo "$FULL" >"$OUT/homelab-host.txt"
snapshot S1-user-mode

# ---- Off -> On -> Off with a voice-like flow running across all of it.
long_udp_start offonoff 3600
cl_do sol.solnet.set --system on >"$OUT/client-system-on.json" 2>&1
client_status status-system-requested.json
snapshot S2-system-requested
state_diff S1-user-mode S2-system-requested >"$OUT/state/diff-S1-S2.txt" && \
    result off.system-requested-no-change pass "requesting system routing changed no OS state before consent" state/diff-S1-S2.txt || \
    result off.system-requested-no-change fail "OS state changed before consent" state/diff-S1-S2.txt
cu sol network-setup --review >"$OUT/network-setup-review.txt" 2>&1
result setup.review info "helper printed $(wc -l <"$OUT/network-setup-review.txt") lines" network-setup-review.txt
echo 'apv:qa-netlab-pass' | chpasswd
echo 'apv ALL=(ALL:ALL) ALL' >/etc/sudoers.d/10-qa-apv
chmod 0440 /etc/sudoers.d/10-qa-apv
snapshot S2b-before-deny
setup_cmd deny >"$OUT/setup-deny.txt" 2>&1
DENY_RC=$?
snapshot S3-after-deny
if ! ip link show sol0 >/dev/null 2>&1 && state_diff S2b-before-deny S3-after-deny >"$OUT/state/diff-deny.txt"; then
    result setup.denied pass "cancelled sudo (rc=$DENY_RC): no sol0, no OS state change" setup-deny.txt
else
    result setup.denied fail "cancelled sudo left changes (rc=$DENY_RC)" state/diff-deny.txt
fi
public_checks after-deny
T0=$(ms)
setup_cmd approve >"$OUT/setup-approve.txt" 2>&1
SETUP_RC=$?
T1=$(ms)
client_status status-system-on.json
if [ "$SETUP_RC" = 0 ] && ip link show sol0 >/dev/null 2>&1 && grep -q Verified "$OUT/setup-approve.txt"; then
    result setup.approved pass "sol network-setup --sudo verified in $((T1 - T0))ms" setup-approve.txt
else
    result setup.approved fail "setup rc=$SETUP_RC after $((T1 - T0))ms: $(tr -d '\r' <"$OUT/setup-approve.txt" | tail -1)" setup-approve.txt
fi
snapshot S4-system-on
{
    echo "## routing"; jq -c '{routing,system,interface,resolver,dns,system_error,address}' "$OUT/status-system-on.json"
    echo "## resolvectl status sol0"; resolvectl status sol0 2>&1
    echo "## ip -6 route get dns"; ip -6 route get "$(jq -r .dns "$OUT/status-system-on.json")" 2>&1
} >"$OUT/system-on-details.txt"
check_route >"$OUT/check-route.txt" 2>&1
if grep -q 'HTTP 200' "$OUT/check-route.txt"; then result devices.check-route pass "Check route and DNS returned 200" check-route.txt
else result devices.check-route fail "$(tail -2 "$OUT/check-route.txt" | tr '\n' ' ')" check-route.txt; fi
if resolvectl status sol0 2>/dev/null | grep -q 'DNS Domain: ~sol' && resolvectl status sol0 | grep -q 'Default Route: no'; then
    result dns.scoped pass "sol0 has only ~sol and DefaultRoute=no" system-on-details.txt
else result dns.scoped fail "sol0 resolver scope not as expected" system-on-details.txt; fi

# System lookups and curl for each private name, separately.
names="home.sol git.homelab.sol git.$FULL ${ALIAS:+$ALIAS} $FULL"
for n in $names; do
    f="$OUT/lookup-$n.txt"
    t0=$(ms); cu timeout 15 getent ahostsv6 "$n" >"$f" 2>&1; rc=$?; t1=$(ms)
    if [ "$rc" = 0 ]; then result "dns.getent.$n" pass "$(awk 'NR==1{print $1}' "$f") in $((t1 - t0))ms" "lookup-$n.txt"
    else result "dns.getent.$n" fail "rc=$rc after $((t1 - t0))ms" "lookup-$n.txt"; fi
done
dn0=$(dnslines)
for n in home.sol git.homelab.sol "git.$FULL"; do
    f="$OUT/curl-$n.txt"
    cu timeout 20 curl -sS --noproxy '*' -m 15 -D - -o "$OUT/curl-$n.body" "http://$n/" >"$f" 2>&1
    code=$(awk 'NR==1{print $2}' "$f"); loc=$(grep -i '^location:' "$f" | tr -d '\r' | awk '{print $2}')
    cu timeout 25 curl -sS --noproxy '*' -m 20 -L -o "$OUT/curl-L-$n.body" -w '%{http_code} %{url_effective}\n' "http://$n/" >"$OUT/curl-L-$n.txt" 2>&1
    if [ "$code" = 200 ]; then result "http.curl.$n" pass "200 by name, no redirect" "curl-$n.txt"
    elif [ -n "$code" ]; then result "http.curl.$n" fail "first response $code${loc:+ Location $loc} (final: $(cat "$OUT/curl-L-$n.txt"))" "curl-$n.txt"
    else result "http.curl.$n" fail "no HTTP response: $(tail -1 "$f")" "curl-$n.txt"; fi
done
sol_queries_since "$dn0" >"$OUT/curl-sol-queries.jsonl"
result dns.curl-no-leak "$([ -s "$OUT/curl-sol-queries.jsonl" ] && echo fail || echo pass)" \
    "$(wc -l <"$OUT/curl-sol-queries.jsonl") .sol queries reached the upstream observer during curl" curl-sol-queries.jsonl
public_checks system-on-wifi

# ---- Browsers: Home and shared sites separately, each in a clean profile.
cl_do sol.solnet.services --device "$HOMELAB_ID" >"$OUT/homelab-services.json" 2>&1
# "Open without DNS": Devices links a registered site to its per-site localhost origin.
BINDING=$(jq -r '[.services[]? | select(.name=="git")][0].local_site // empty' "$OUT/homelab-services.json" 2>/dev/null)
FALLBACK=${BINDING:+http://web.$BINDING.solnet.localhost:7777/}
echo "$FALLBACK" >"$OUT/fallback-url.txt"
for b in $ACC1_BROWSERS; do
    browse "$b" http://home.sol/ "$b-home" home
    browse "$b" http://git.homelab.sol/ "$b-git-alias" PRIVATE_GIT
    browse "$b" "http://git.$FULL/" "$b-git-full" PRIVATE_GIT
    browse "$b" "http://$PUBLIC_NAME/" "$b-public" PUBLIC_WEB
    if [ -n "$FALLBACK" ]; then
        BROWSE_NOTE="Open without DNS fallback URL (localhost origin), not a direct-name result" browse "$b" "$FALLBACK" "$b-fallback" PRIVATE_GIT
    fi
done
[ -n "$FALLBACK" ] || result fallback.url could-not-run "no local_site for git in sol.solnet.services" homelab-services.json
# Diagnostic: Brave with Solana Name Service resolution set to Disabled (a user-visible
# Brave setting Sol must not change), to see whether DNS works once SNS is out of the way.
if echo " $ACC1_BROWSERS " | grep -q ' brave '; then
    SNS='{"brave":{"sns":{"resolve_method_migrated":true,"resolve_method":1}}}'
    BROWSE_DIAG="Brave SNS set to Disabled" BRAVE_LOCAL_STATE=$SNS browse brave http://home.sol/ brave-home-sns-disabled home
    BROWSE_DIAG="Brave SNS set to Disabled" BRAVE_LOCAL_STATE=$SNS browse brave http://git.homelab.sol/ brave-git-alias-sns-disabled PRIVATE_GIT
fi

# ---- Service discovery and removal timing (separate from the browser checks).
homens setsid netlabd http -listen 127.0.0.1:8384 -label PRIVATE_WIKI -log "$OUT/private-wiki.jsonl" >/dev/null 2>&1 </dev/null &
sleep 1
T0=$(ms)
homens sol service add wiki 8384 --http --dir "$HOMEDIR" >"$OUT/service-add-wiki.txt" 2>&1
td=""; tr_=""; th=""
for i in $(seq 1 120); do
    [ -z "$td" ] && cl_do sol.solnet.services --device "$HOMELAB_ID" 2>/dev/null | grep -q '"wiki"' && td=$(($(ms) - T0))
    [ -z "$tr_" ] && cu getent ahostsv6 wiki.homelab.sol >/dev/null 2>&1 && tr_=$(($(ms) - T0))
    [ -z "$th" ] && cu curl -s --noproxy '*' -m 3 -L http://wiki.homelab.sol/ 2>/dev/null | grep -q 'NETLAB_MARKER PRIVATE_WIKI' && th=$(($(ms) - T0))
    [ -n "$td" ] && [ -n "$tr_" ] && [ -n "$th" ] && break
    sleep 0.5
done
result discovery.add "$([ -n "$th" ] && echo pass || echo fail)" "new share listed after ${td:-never}ms, resolvable ${tr_:-never}ms, HTTP marker ${th:-never}ms" service-add-wiki.txt
T0=$(ms)
homens sol service remove wiki --dir "$HOMEDIR" >>"$OUT/service-add-wiki.txt" 2>&1
tg=""
for i in $(seq 1 60); do
    cu curl -s --noproxy '*' -m 3 -L http://wiki.homelab.sol/ 2>/dev/null | grep -q 'NETLAB_MARKER PRIVATE_WIKI' || { tg=$(($(ms) - T0)); break; }
    sleep 0.5
done
result discovery.remove "$([ -n "$tg" ] && echo pass || echo fail)" "removed share stopped serving after ${tg:-never}ms" service-add-wiki.txt
if [ -n "$FALLBACK" ]; then
    T0=$(ms); cu curl -sS --noproxy '*' -m 15 -L -o "$OUT/fallback.body" -w '%{http_code} %{url_effective}\n' "$FALLBACK" >"$OUT/fallback.txt" 2>&1; T1=$(ms)
    grep -q 'NETLAB_MARKER PRIVATE_GIT' "$OUT/fallback.body" && result fallback.curl pass "Open without DNS reached git in $((T1 - T0))ms (fallback, not direct name)" fallback.txt ||
        result fallback.curl fail "Open without DNS: $(cat "$OUT/fallback.txt")" fallback.txt
fi

# ---- Repair after lost resolver link settings.
resolvectl revert sol0
check_route >"$OUT/check-route-after-revert.txt" 2>&1
grep -q 'HTTP 200' "$OUT/check-route-after-revert.txt" && result devices.check-detects-loss fail "check still passed after resolvectl revert" check-route-after-revert.txt ||
    result devices.check-detects-loss pass "check failed after resolvectl revert: $(grep -o '"message":"[^"]*"' "$OUT/check-route-after-revert.txt" | head -1)" check-route-after-revert.txt
setup_cmd approve >"$OUT/setup-repair.txt" 2>&1
check_route >"$OUT/check-route-after-repair.txt" 2>&1
grep -q 'HTTP 200' "$OUT/check-route-after-repair.txt" && result setup.repair pass "rerun of the command restored the check" setup-repair.txt ||
    result setup.repair fail "check after repair: $(tail -1 "$OUT/check-route-after-repair.txt")" check-route-after-repair.txt

# ---- System routing Off.
cl_do sol.solnet.set --system off >"$OUT/client-system-off.json" 2>&1
sleep 2
snapshot S5-system-off
state_diff S1-user-mode S5-system-off resolved-unit resolvectl-status resolved-links >"$OUT/state/diff-S1-S5.txt"
OFFRC=$?
if ! ip link show sol0 >/dev/null 2>&1; then
    result off.sol0-removed pass "sol0 gone after System routing off" state/diff-S1-S5.txt
else result off.sol0-removed fail "sol0 still present after off" state/diff-S1-S5.txt; fi
# resolved started by setup is expected to stay running (documented); anything else is a leftover.
if [ "$OFFRC" = 0 ] && ! grep -q 'sol0\|~sol' "$OUT/state/S5-system-off/resolved-links"; then
    result off.only-sol-state pass "Off restored routes, rules, nft, links, addresses, resolv.conf, hosts, sysctl; no sol0/~sol left in resolved (resolved itself stays running)" state/diff-S1-S5.txt
else result off.only-sol-state fail "state after Off differs from before On (see diff and S5 resolved-links)" state/diff-S1-S5.txt; fi
public_checks system-off
long_udp_stop offonoff
jq -c '{sent,received,loss_pct,send_errors,first_error,jitter_ms,rtt_p95_ms}' "$OUT/public/long-offonoff.json" >"$OUT/public/long-offonoff.summary" 2>&1
lossy=$(jq -r '[.timeline[]|select(.sent>0 and .recv < .sent*0.9)]|length' "$OUT/public/long-offonoff.json" 2>/dev/null)
result public.long-flow-off-on-off "$([ "${lossy:-1}" = 0 ] && echo pass || echo fail)" "voice-like flow across deny/approve/browsers/off: $(cat "$OUT/public/long-offonoff.summary"); seconds with >10% loss: ${lossy:-?}" public/long-offonoff.json

# ---- IPv4-only mobile uplink, then an uplink change with System routing on.
uplink mobile
wait_reachable 90 && result mobile.session pass "session to Homelab re-established on IPv4-only uplink" client-status.json ||
    result mobile.session fail "Homelab not reachable after moving to mobile uplink" client-status.json
public_checks mobile-system-off
cl_do sol.solnet.set --system on >"$OUT/client-system-on-mobile.json" 2>&1
setup_cmd approve >"$OUT/setup-mobile.txt" 2>&1
grep -q Verified "$OUT/setup-mobile.txt" && result mobile.setup pass "setup verified on IPv4-only uplink" setup-mobile.txt ||
    result mobile.setup fail "setup on mobile: $(tr -d '\r' <"$OUT/setup-mobile.txt" | tail -1)" setup-mobile.txt
snapshot S6-mobile-system-on
public_checks mobile-system-on
for n in home.sol git.homelab.sol; do
    cu timeout 25 curl -sS --noproxy '*' -m 20 -L -o "$OUT/curl-mobile-$n.body" -w '%{http_code} %{url_effective}\n' "http://$n/" >"$OUT/curl-mobile-$n.txt" 2>&1
    eff=$(awk '{print $2}' "$OUT/curl-mobile-$n.txt" 2>/dev/null); eff=${eff#*://}; eff=${eff%%/*}
    if grep -q 'NETLAB_MARKER\|<title>Sol</title>' "$OUT/curl-mobile-$n.body" 2>/dev/null && [ "$eff" = "$n" ]; then
        result "mobile.curl.$n" pass "$(cat "$OUT/curl-mobile-$n.txt")" "curl-mobile-$n.txt"
    elif grep -q 'NETLAB_MARKER\|<title>Sol</title>' "$OUT/curl-mobile-$n.body" 2>/dev/null; then
        result "mobile.curl.$n" fail "content only via redirect to $eff (fallback, not the direct name): $(cat "$OUT/curl-mobile-$n.txt")" "curl-mobile-$n.txt"
    else result "mobile.curl.$n" fail "$(cat "$OUT/curl-mobile-$n.txt")" "curl-mobile-$n.txt"; fi
done
for b in $ACC1_BROWSERS; do
    browse "$b" "http://$PUBLIC_NAME/" "$b-public-mobile" PUBLIC_WEB
    browse "$b" http://git.homelab.sol/ "$b-git-alias-mobile" PRIVATE_GIT
done
long_udp_start change 60
sleep 10
uplink wifi
wait_reachable 90 && result change.session pass "session re-established after uplink change back to Wi-Fi" client-status.json ||
    result change.session fail "Homelab not reachable after uplink change" client-status.json
client_status status-after-change.json
jq -c '{routing,interface,resolver,system_error}' "$OUT/status-after-change.json" >"$OUT/status-after-change.summary"
public_checks after-change-system-on
for n in home.sol git.homelab.sol; do
    cu timeout 25 curl -sS --noproxy '*' -m 20 -L -o "$OUT/curl-change-$n.body" -w '%{http_code} %{url_effective}\n' "http://$n/" >"$OUT/curl-change-$n.txt" 2>&1
    eff=$(awk '{print $2}' "$OUT/curl-change-$n.txt" 2>/dev/null); eff=${eff#*://}; eff=${eff%%/*}
    if grep -q 'NETLAB_MARKER\|<title>Sol</title>' "$OUT/curl-change-$n.body" 2>/dev/null && [ "$eff" = "$n" ]; then
        result "change.curl.$n" pass "$(cat "$OUT/curl-change-$n.txt")" "curl-change-$n.txt"
    elif grep -q 'NETLAB_MARKER\|<title>Sol</title>' "$OUT/curl-change-$n.body" 2>/dev/null; then
        result "change.curl.$n" fail "content only via redirect to $eff (fallback, not the direct name): $(cat "$OUT/curl-change-$n.txt")" "curl-change-$n.txt"
    else result "change.curl.$n" fail "$(cat "$OUT/curl-change-$n.txt")" "curl-change-$n.txt"; fi
done
long_udp_wait change
jq -c '{sent,received,loss_pct,send_errors,first_error,local}' "$OUT/public/long-change.json" >"$OUT/public/long-change.summary" 2>&1
result change.long-flow info "flow bound to the old uplink address across the change (expected to stop; apps reconnect): $(cat "$OUT/public/long-change.summary")" public/long-change.json
for b in $ACC1_BROWSERS; do browse "$b" "http://$PUBLIC_NAME/" "$b-public-after-change" PUBLIC_WEB; done

# ---- Off and stop: only Sol-owned state removed.
cl_do sol.solnet.set --system off >/dev/null 2>&1
cu sol stop >"$OUT/client-stop.txt" 2>&1
sleep 2
snapshot S7-final
state_diff S0-before-sol S7-final resolved-unit resolvectl-status resolved-links >"$OUT/state/diff-S0-S7.txt"
FINRC=$?
if ip link show sol0 >/dev/null 2>&1; then result final.sol0 fail "sol0 present after Off and stop" state/diff-S0-S7.txt
else result final.sol0 pass "no sol0 after Off and stop" state/diff-S0-S7.txt; fi
if [ "$FINRC" = 0 ] && ! grep -q 'sol0\|~sol' "$OUT/state/S7-final/resolved-links"; then
    result final.only-sol-state pass "final state equals the pre-Sol state except systemd-resolved left running (as documented)" state/diff-S0-S7.txt
else result final.only-sol-state fail "final state differs from before Sol (see diff)" state/diff-S0-S7.txt; fi
result final.resolved-left-running info "systemd-resolved: before Sol '$(tr '\n' ' ' <"$OUT/state/S0-before-sol/resolved-unit")', after '$(tr '\n' ' ' <"$OUT/state/S7-final/resolved-unit")'" state/S7-final/resolved-unit
public_checks final
homens sol stop --dir "$HOMEDIR" >/dev/null 2>&1
log "acceptance 1 done"

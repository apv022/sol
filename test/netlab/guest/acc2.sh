#!/bin/bash
# Acceptance 2 inside the lab VM: internet through an authorized Anchor (VPN exit).
#
# Topology (all synthetic, inside the VM): the client (VM root namespace, Arch)
# on home Wi-Fi; an Anchor namespace on its own uplink; an unapproved paired
# peer on a third network; a "home LAN" behind the Anchor (10.77.0.0/24, the
# approved private subnet) with a mock Proxmox HTTPS endpoint; several public
# v4/v6 hosts; independent packet observers on the client uplink and on the
# Anchor uplink, plus the logging upstream DNS observer.
#
# The exit interface is discovered from the build under test:
#   - production: sol.solnet.set gains exit fields / status gains "exit" (INTERFACES.md)
#   - lab only:   sol.solnet.exit (sol_exit_lab tag) is recorded as a lab, never a pass
# When neither exists, every exit check is recorded as fail/could-not-run with the reason.
. /qa/lab/guest/lib.sh
. /qa/lab/guest/sol.sh
NS_ANCHOR=qa-anchor
NS_PEER=qa-peer
NS_LAN=qa-lan
ANCHOR_DIR=/var/lib/qa-anchor
PEER_DIR=/var/lib/qa-peer
anc() { ip netns exec "$NS_ANCHOR" "$@"; }
anc_do() { anc sol do --dir "$ANCHOR_DIR" --json "$@"; }
peer_do() { ip netns exec "$NS_PEER" sol do --dir "$PEER_DIR" --json "$@"; }
PUBLIC_HOSTS4="203.0.113.80 203.0.113.81 203.0.113.90"
PUBLIC_HOSTS6="2001:db8:80::80 2001:db8:80::81 2001:db8:90::90"

prepare_client
log "acceptance 2 starting; sol $(sol version 2>&1 | head -1)"
build_topology
# Extra public hosts and the Anchor side.
ip -n "$NS_INET" addr add 203.0.113.90/32 dev lo
ip -n "$NS_INET" -6 addr add 2001:db8:90::90/128 dev lo
ip netns add "$NS_ANCHOR"; ip netns add "$NS_PEER"; ip netns add "$NS_LAN"
for ns in "$NS_ANCHOR" "$NS_PEER" "$NS_LAN"; do ip -n "$ns" link set lo up; done
veth qn-a-up "$NS_ANCHOR" qn-i-anchor "$NS_INET"
veth qn-p-up "$NS_PEER" qn-i-peer "$NS_INET"
veth qn-a-lan "$NS_ANCHOR" qn-lan "$NS_LAN"
ip -n "$NS_INET" addr add 198.18.4.1/24 dev qn-i-anchor
ip -n "$NS_INET" -6 addr add 2001:db8:4::1/64 dev qn-i-anchor nodad
ip -n "$NS_ANCHOR" addr add 198.18.4.2/24 dev qn-a-up
ip -n "$NS_ANCHOR" -6 addr add 2001:db8:4::2/64 dev qn-a-up nodad
ip -n "$NS_ANCHOR" route add default via 198.18.4.1
ip -n "$NS_ANCHOR" -6 route add default via 2001:db8:4::1
ip -n "$NS_INET" addr add 198.18.5.1/24 dev qn-i-peer
ip -n "$NS_PEER" addr add 198.18.5.2/24 dev qn-p-up
ip -n "$NS_PEER" route add default via 198.18.5.1
ip -n "$NS_ANCHOR" addr add 10.77.0.1/24 dev qn-a-lan
ip -n "$NS_LAN" addr add 10.77.0.10/24 dev qn-lan
ip -n "$NS_LAN" route add default via 10.77.0.1
# Mock Proxmox web UI (HTTP marker on the Proxmox port; TLS is not what is tested here).
ip netns exec "$NS_LAN" setsid netlabd http -listen 10.77.0.10:8006 -label MOCK_PROXMOX -log "$OUT/proxmox.jsonl" >/dev/null 2>&1 </dev/null &
start_services || { result setup.fixtures fail "synthetic services did not start"; exit 1; }
inet setsid netlabd http -listen "203.0.113.90:80,[2001:db8:90::90]:80" -label PUBLIC_WEB2 -log "$OUT/public2-http.jsonl" >/dev/null 2>&1 </dev/null &
inet setsid "$QX/tcpdump" -Z root -n -U -i qn-i-anchor -w "$OUT/uplink-anchor.pcap" >"$OUT/tcpdump-anchor.log" 2>&1 </dev/null &
uplink wifi
snapshot X0-before-sol
public_checks before-sol

# Pair client, Anchor and an unapproved peer.
mkdir -p "$ANCHOR_DIR-files" "$PEER_DIR-files"
anc sol init --dir "$ANCHOR_DIR" --name Demo --device Anchor --listen 198.18.4.2:35001 --ui 127.0.0.1:37777 --files "$ANCHOR_DIR-files" >"$OUT/anchor-init.txt" 2>&1
anc sol start --dir "$ANCHOR_DIR" >>"$OUT/anchor-init.txt" 2>&1
start_client_sol
link=$(anc sol invite --dir "$ANCHOR_DIR" --join); cu sol pair "$link" >"$OUT/pair.txt" 2>&1
ip netns exec "$NS_PEER" sol init --dir "$PEER_DIR" --join --device Peer --listen 198.18.5.2:35003 --ui 127.0.0.1:37778 --files "$PEER_DIR-files" >"$OUT/peer-init.txt" 2>&1
ip netns exec "$NS_PEER" sol start --dir "$PEER_DIR" >>"$OUT/peer-init.txt" 2>&1
link=$(anc sol invite --dir "$ANCHOR_DIR" --join); ip netns exec "$NS_PEER" sol pair --dir "$PEER_DIR" "$link" >>"$OUT/pair.txt" 2>&1
unset link
anc_do sol.solnet.set --state on >/dev/null 2>&1
peer_do sol.solnet.set --state on >/dev/null 2>&1
cl_do sol.solnet.set --state on >/dev/null 2>&1
sleep 5
cl_do sol.solnet.status >"$OUT/client-status.json" 2>&1
ANCHOR_ID=$(jq -r '[.devices[]|select(.name=="Anchor")][0].id // empty' "$OUT/client-status.json")
PEER_ID=$(jq -r '[.devices[]|select(.name=="Peer")][0].id // empty' "$OUT/client-status.json")
[ -n "$ANCHOR_ID" ] && [ -n "$PEER_ID" ] && result setup.paired pass "client, Anchor and peer on one signed list" client-status.json ||
    result setup.paired fail "pairing incomplete" pair.txt

# ---- Discover the exit interface of this build.
sol do --help sol >"$OUT/actions.txt" 2>&1
mode=none
if jq -e 'has("exit")' "$OUT/client-status.json" >/dev/null 2>&1; then mode=production
elif grep -q 'sol.solnet.exit' "$OUT/actions.txt"; then mode=lab; fi
echo "$mode" >"$OUT/exit-interface.txt"
case "$mode" in
none)
    result exit.available fail "exit not available in normal build: no exit state in sol.solnet.status and no exit action (sol do --help sol)" actions.txt
    reason="exit not available in this build"
    for c in opt-in-authorized unapproved-peer-refused v4-http v6-http udp dns no-fallback control-survives anchor-loss-fail-closed \
        client-daemon-restart anchor-daemon-restart revocation client-uplink-change explicit-off-restores home-lan-separate; do
        result "exit.$c" could-not-run "$reason" exit-interface.txt
    done ;;
lab)
    result exit.available fail "only the sol_exit_lab action is present; a lab build is not a production exit (not a pass)" actions.txt ;;
production)
    . /qa/lab/guest/exit-checks.sh
    run_exit_checks ;;
esac
cu sol stop >/dev/null 2>&1
for d in "$ANCHOR_DIR" ; do anc sol stop --dir "$d" >/dev/null 2>&1; done
ip netns exec "$NS_PEER" sol stop --dir "$PEER_DIR" >/dev/null 2>&1
snapshot X9-final
state_diff X0-before-sol X9-final resolved-unit resolvectl-status resolved-links >"$OUT/state/diff-X0-X9.txt" &&
    result final.only-sol-state pass "no lasting client state after stop" state/diff-X0-X9.txt ||
    result final.only-sol-state fail "client state differs after stop" state/diff-X0-X9.txt
log "acceptance 2 done (exit interface: $mode)"

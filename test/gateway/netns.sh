#!/bin/bash
# Disposable, no host routes or firewall changes. Run as an ordinary Linux user.
set -euo pipefail
if [[ ${1:-} != --isolated ]]; then
  test "$#" -eq 1 || { echo 'Usage: bash test/gateway/netns.sh ./bin/sol'; exit 2; }
  exec unshare --user --map-root-user --net --pid --fork --mount-proc bash "$0" --isolated "$1"
fi
test "$$" = 1 && test "$(id -u)" = 0 || exit 2
# A fresh namespace has only loopback.
test "$(ip -o link show | wc -l)" = 1
ip link set lo up
unshare --net sleep 600 & edge=$!
unshare --net sleep 600 & client=$!
trap 'kill "$edge" "$client" 2>/dev/null || true' EXIT
for target in "$edge" "$client"; do
  for _ in {1..50}; do
    [[ $(readlink /proc/"$target"/ns/net) != "$(readlink /proc/self/ns/net)" ]] && break
    sleep .05
  done
  nsenter -t "$target" -n ip link set lo up
done
vm(){ nsenter -t "$edge" -n "$@"; }
guest(){ nsenter -t "$client" -n "$@"; }
ip link add home type veth peer name uplink
ip link set uplink netns "$edge"
ip address add 10.88.0.1/30 dev home
ip link set home up
vm ip address add 10.88.0.2/30 dev uplink
vm ip link set uplink up
vm ip link add external type veth peer name visitor
vm ip link set visitor netns "$client"
vm ip address add 10.89.0.1/30 dev external
vm ip link set external up
guest ip address add 10.89.0.2/30 dev visitor
guest ip link set visitor up
if guest ip route get 10.88.0.1 2>/dev/null; then exit 1; fi
if ip route get 10.89.0.2 2>/dev/null; then exit 1; fi
echo "PASS isolated home, VM and public client. No route from visitor to home or home to visitor."
export GATEWAY_TEST_EDGE=$edge GATEWAY_TEST_CLIENT=$client
python3 "$(dirname "$0")/cli.py" "$2"

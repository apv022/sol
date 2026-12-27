#!/bin/bash
set -eu
if [[ ${1:-} != --inside ]]; then
  test "$#" -eq 2
  exec unshare --user --map-root-user --net --pid --fork --mount-proc bash "$0" --inside "$@"
fi
test "$$" = 1
test "$(ip -o link show | wc -l)" = 1
ip link set lo up
unset CHUTNEY_PATH CHUTNEY_DATA_DIR
exec python3 -Bu "$(dirname "$0")/tor_lab.py" "$2" "$3"

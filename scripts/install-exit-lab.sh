#!/bin/sh
# Install only in a new, private directory on a disposable Linux runner.
set -eu
[ "$(uname -s)" = Linux ] && [ "${SOL_EXIT_DISPOSABLE:-}" = 1 ] &&
    [ "$#" = 1 ] && [ -n "$1" ] || {
    echo 'Use SOL_EXIT_DISPOSABLE=1 scripts/install-exit-lab.sh /new/absolute/directory' >&2
    exit 2
}
case "$1" in /*) ;; *) exit 2 ;; esac
umask 077
mkdir "$1"
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOOS=linux
go build -tags sol_exit_lab -o "$1/sol" ./cmd/sol
go build -o "$1/exitprobe" ./scripts/exitprobe
install -m 700 scripts/exit-netns-fixture.sh "$1/exit-netns-fixture.sh"

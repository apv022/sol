#!/bin/sh
# qa-browser.sh brave|firefox ARGS...: run a donor browser with its own library
# tree but the Arch client's glibc, NSS and resolver configuration.
set -eu
which=$1; shift
case "$which" in
brave)
    export LD_LIBRARY_PATH=/opt/qa-donor/brave/lib XKB_CONFIG_ROOT=/opt/qa-donor/brave/share/X11/xkb \
        XDG_DATA_DIRS=/opt/qa-donor/brave/share:/usr/share
    exec /opt/brave.com/brave/brave "$@" ;;
firefox)
    export LD_LIBRARY_PATH=/opt/firefox:/opt/qa-donor/firefox/lib XKB_CONFIG_ROOT=/opt/qa-donor/firefox/share/X11/xkb \
        XDG_DATA_DIRS=/opt/qa-donor/firefox/share:/usr/share
    exec /opt/firefox/firefox "$@" ;;
*) echo "usage: qa-browser.sh brave|firefox ARGS" >&2; exit 2 ;;
esac
# Note: LD_LIBRARY_PATH applies only to the browser processes. Do not run Arch
# shell tools with it (Debian's libreadline breaks Arch's bash).

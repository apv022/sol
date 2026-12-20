#!/bin/bash
# Lab-only command runner inside the disposable lab VM. The host drops scripts
# into /qa/ctl/in (a 9p share from the lab host); each runs as root and leaves
# its output in /qa/ctl/out/NAME.out and exit status in /qa/ctl/out/NAME.rc.
# The VM has no network NIC, so this share is its only control channel.
mkdir -p /qa/ctl/in /qa/ctl/out
date -u +%FT%TZ >/qa/ctl/agent-ready
while :; do
    for f in /qa/ctl/in/*.sh; do
        [ -e "$f" ] || continue
        n=$(basename "$f" .sh)
        mv "$f" "/qa/ctl/run-$n.sh" || continue
        (
            bash "/qa/ctl/run-$n.sh" >"/qa/ctl/out/$n.out" 2>&1
            echo $? >"/qa/ctl/out/$n.rc.tmp"
            mv "/qa/ctl/out/$n.rc.tmp" "/qa/ctl/out/$n.rc"
        ) </dev/null &
    done
    sleep 0.3
done

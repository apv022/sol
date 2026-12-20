# Real-browser checks inside the lab VM. Sourced after lib.sh.
#
# Browsers run headful on Xvfb as the desktop user, with clean profiles, no
# proxy and no automation driver: the URL is passed on the command line like a
# user opening a link. Brave gets --remote-debugging-port only so the lab can
# read the tab's final URL and title from /json/list (plain HTTP, no page
# scripting). Firefox's final URL and title come from its session store after
# a graceful exit; Brave's tab content is also captured with DevTools
# Page.captureScreenshot (read-only). Name resolution in both is the client's own: Arch glibc,
# /etc/nsswitch.conf, /etc/resolv.conf and systemd-resolved (see client/Dockerfile).
#
# Profiles: each browser's template profile is created by one launch to
# about:blank and a clean exit (first-run work done once, nothing configured);
# every case starts from a fresh copy of it.
# Brave runs with --disable-gpu: the VM has no GPU and its GPU process crashes
# under TCG (blank screenshots). It changes rendering only, not networking or DNS.

# Seconds each case waits after launch (Firefox starts slowly under TCG).
BRAVE_WAIT=${BRAVE_WAIT:-45}
FIREFOX_WAIT=${FIREFOX_WAIT:-120}

browser_cmd() { # browser_cmd brave|firefox PROFILE URL
    case "$1" in
    brave) echo /usr/local/sbin/qa-browser.sh brave --user-data-dir="$2" --no-first-run --no-default-browser-check \
        --remote-debugging-port=9222 --remote-debugging-address=127.0.0.1 --disable-gpu --window-size=1270,880 --window-position=0,0 "$3" ;;
    firefox) echo /usr/local/sbin/qa-browser.sh firefox --profile "$2" --no-remote --new-instance -width 1270 -height 880 "$3" ;;
    esac
}

# stop_browser NAME: graceful SIGTERM to the browser's main process, then wait.
stop_browser() {
    local pat
    case "$1" in brave) pat=/opt/brave.com/brave/brave ;; firefox) pat=/opt/firefox/firefox ;; esac
    pkill -TERM -u apv -f "^$pat" 2>/dev/null || :
    for _ in $(seq 1 60); do pgrep -u apv -f "^$pat" >/dev/null || return 0; sleep 1; done
    pkill -KILL -u apv -f "^$pat" 2>/dev/null || :
    sleep 1
}

make_template() { # make_template brave|firefox
    local p=/home/apv/qa-template-$1
    [ -d "$p" ] && return 0
    cu mkdir -p "$p"
    log "creating $1 template profile (first run, about:blank)"
    cu setsid $(browser_cmd "$1" "$p" about:blank) >"$OUT/browser-template-$1.log" 2>&1 </dev/null &
    if [ "$1" = firefox ]; then sleep 120; else sleep 45; fi
    stop_browser "$1"
    rm -f "$p/SingletonLock" "$p/SingletonSocket" "$p/SingletonCookie" "$p/lock" "$p/.parentlock"
}

# browse BROWSER URL TAG EXPECT: EXPECT is "home" (Sol UI) or a marker label.
browse() {
    local b=$1 url=$2 tag=$3 expect=$4 d="$OUT/browser/$3"
    local host=${url#*://}; host=${host%%/*}
    mkdir -p "$d"
    chmod 0777 "$d"
    make_template "$b"
    local p=/home/apv/qa-prof-$tag
    rm -rf "$p"
    cp -a "/home/apv/qa-template-$b" "$p"
    # Diagnostic cases only: merge a Brave "Local State" fragment (e.g. SNS Disabled)
    # to separate the browser's own .sol handling from DNS. Never an acceptance pass.
    if [ -n "${BRAVE_LOCAL_STATE:-}" ] && [ "$b" = brave ]; then
        jq --argjson add "$BRAVE_LOCAL_STATE" '. * $add' "$p/Local State" >"$p/Local State.new" && mv "$p/Local State.new" "$p/Local State"
        echo "$BRAVE_LOCAL_STATE" >"$d/diagnostic-local-state.json"
    fi
    chown -R apv: "$p"
    # The system's view first, as a user would check it.
    { echo "## getent ahosts $host"; cu timeout 10 getent ahosts "$host"; echo "rc=$?"
      echo "## resolvectl query $host"; timeout 10 resolvectl query "$host" 2>&1; echo "rc=$?"; } >"$d/system-lookup.txt" 2>&1
    local dn0 gl0 t0
    dn0=$(dnslines)
    gl0=$(wc -l <"$OUT/private-git.jsonl" 2>/dev/null || echo 0)
    "$QX/tcpdump" -Z root -n -l -A -s0 -i any 'tcp port 80 or tcp port 443 or tcp port 7777 or port 53' >"$d/wire.txt" 2>"$d/tcpdump.log" &
    local tdp=$!
    sleep 1
    t0=$(ms)
    cu setsid $(browser_cmd "$b" "$p" "$url") >"$d/browser.log" 2>&1 </dev/null &
    local final="" title="" waited=0 BROWSER_WAIT=$BRAVE_WAIT
    [ "$b" = firefox ] && BROWSER_WAIT=$FIREFOX_WAIT
    # Always wait the whole window: a stalled navigation must have time to send
    # (or never send) its request. Brave's tab title and URL are sampled throughout.
    : >"$d/tab-timeline.txt"
    while [ "$waited" -lt "$BROWSER_WAIT" ]; do
        sleep 3; waited=$((waited + 3))
        if [ "$b" = brave ] && curl -s -m 2 http://127.0.0.1:9222/json/list >"$d/tabs.json" 2>/dev/null; then
            title=$(jq -r '[.[]|select(.type=="page")][0].title // empty' "$d/tabs.json")
            final=$(jq -r '[.[]|select(.type=="page")][0].url // empty' "$d/tabs.json")
            echo "${waited}s $final | $title" >>"$d/tab-timeline.txt"
        fi
    done
    DISPLAY=":$DISPLAY_NUM" "$QX/xwd" -root -silent >"$d/screen.xwd" 2>/dev/null || :
    # Brave's X11 window can stay blank under TCG even when the tab has rendered;
    # the DevTools capture shows the tab's content (pages and interstitials).
    [ "$b" = brave ] && netlabd cdpshot -timeout 20s -html "$d/page.html" -out "$d/page.png" >"$d/cdpshot.log" 2>&1
    stop_browser "$b"
    if [ "$b" = firefox ]; then
        local s="$p/sessionstore.jsonlz4"
        [ -f "$s" ] || s="$p/sessionstore-backups/recovery.jsonlz4"
        if [ -f "$s" ]; then
            netlabd mozlz4 "$s" >"$d/session.json" 2>/dev/null
            # The tab that was opened for this URL: the selected tab of the first window.
            final=$(jq -r '.windows[0] as $w | $w.tabs[($w.selected // 1) - 1] as $t | $t.entries[($t.index // 1) - 1].url // empty' "$d/session.json")
            title=$(jq -r '.windows[0] as $w | $w.tabs[($w.selected // 1) - 1] as $t | $t.entries[($t.index // 1) - 1].title // empty' "$d/session.json")
        fi
    fi
    sleep 1
    kill "$tdp" 2>/dev/null; wait "$tdp" 2>/dev/null
    sol_queries_since "$dn0" >"$d/upstream-sol-queries.jsonl"
    tail -n "+$((dn0 + 1))" "$OUT/upstream-dns.jsonl" >"$d/upstream-all-queries.jsonl"
    tail -n "+$((gl0 + 1))" "$OUT/private-git.jsonl" 2>/dev/null >"$d/private-marker-requests.jsonl"
    local first_http location leaks marker=0 hit=0
    first_http=$(grep -m1 -oE 'HTTP/1\.[01] [0-9]{3}[^.]*' "$d/wire.txt" | head -1 | tr -d '\r')
    location=$(grep -m1 -oE '^Location: [^ ]+' "$d/wire.txt" | tr -d '\r' | sed 's/^Location: //')
    leaks=$(wc -l <"$d/upstream-sol-queries.jsonl")
    # HTTPS upgrade attempts (TCP SYNs to port 443) during the case, any destination.
    local https_syn
    https_syn=$(grep -cE '\.443: Flags \[S\]' "$d/wire.txt" || :)
    hit=$(wc -l <"$d/private-marker-requests.jsonl")
    local final_host=${final#*://}; final_host=${final_host%%/*}
    local verdict reason
    case "$expect" in
    home) [ "$title" = Sol ] && marker=1 ;;
    *) case "$title" in *"NETLAB $expect"*) marker=1 ;; esac ;;
    esac
    if [ "$marker" = 1 ] && [ "$final_host" = "$host" ] && [ "$leaks" = 0 ]; then
        verdict=pass; reason="direct name kept, expected page"
    elif [ "$marker" = 1 ] && [ "$final_host" != "$host" ]; then
        verdict=fail; reason="reached content only via redirect to $final_host (fallback, not the direct name)"
    elif [ "$marker" = 1 ]; then
        verdict=fail; reason="content reached but $leaks private-name queries leaked upstream"
    elif [ -n "$location" ] && [ -z "$final" ]; then
        verdict=fail; reason="first response redirected to $location (fallback, not the direct name); final URL not recorded (see screenshot)"
    else
        verdict=fail; reason="expected page not shown"
    fi
    jq -n --arg browser "$b" --arg url "$url" --arg final "$final" --arg title "$title" --arg first "$first_http" \
        --arg location "$location" --argjson leaks "$leaks" --argjson marker_requests "$hit" --argjson waited "$waited" --argjson https_syn "${https_syn:-0}" \
        --arg verdict "$verdict" --arg reason "$reason" \
        '{browser:$browser,url:$url,final_url:$final,title:$title,first_http:$first,location:$location,
          upstream_sol_queries:$leaks,private_marker_requests:$marker_requests,https_syns:$https_syn,waited_s:$waited,verdict:$verdict,reason:$reason}' >"$d/summary.json"
    # Brave's GPU process can crash under TCG and take the browser down ("GPU process isn't
    # usable. Goodbye."); say so, since the URL/title then come from the last DevTools sample.
    if [ "$b" = brave ] && grep -q "GPU process isn't usable" "$d/browser.log" 2>/dev/null; then
        reason="$reason; NOTE: Brave exited early (GPU process crash under TCG), last DevTools sample $(tail -1 "$d/tab-timeline.txt" | awk '{print $1}')"
    fi
    [ -n "${BROWSE_NOTE:-}" ] && reason="$BROWSE_NOTE: $reason"
    [ -n "${BROWSE_DIAG:-}" ] && { reason="DIAGNOSTIC ($BROWSE_DIAG), not acceptance: $verdict, $reason"; verdict=info; }
    local sys
    sys=$(awk '/^## getent/{getline; print $1; exit}' "$d/system-lookup.txt")
    result "browser.$tag" "$verdict" "$reason; system lookup=${sys:-none}; first HTTP=${first_http:-none}${location:+ -> $location}; final=${final:-none}; title=${title:-none}; .sol queries upstream=$leaks; marker hits=$hit; TCP SYNs to :443=${https_syn:-0}" "browser/$tag"
}

# Sol node helpers inside the lab VM. Sourced after lib.sh.
# Homelab: a root node in its own namespace (qa-home), named "Homelab", with a
# private HTTP marker shared as "git". Client: the desktop user's node in the
# VM's root namespace, default directory, default transports, default UI port.

home_sol() { homens sol "$@"; }
home_do() { homens sol do --dir "$HOMEDIR" --json "$@"; }
cl_do() { cu sol do --json "$@"; }

start_homelab() {
    mkdir -p "$HOMEDIR-files"
    homens sol init --dir "$HOMEDIR" --name Demo --device Homelab --listen "$HOME_LISTEN:35001" \
        --ui 127.0.0.1:37777 --files "$HOMEDIR-files" >"$OUT/homelab-init.txt" 2>&1 || return 1
    homens sol start --dir "$HOMEDIR" >>"$OUT/homelab-init.txt" 2>&1 || return 1
    : >"$OUT/private-git.jsonl"
    homens setsid netlabd http -listen 127.0.0.1:8383 -label PRIVATE_GIT -log "$OUT/private-git.jsonl" \
        >"$OUT/private-git.out" 2>&1 </dev/null &
}

start_client_sol() {
    cu sol init --join --device Laptop >"$OUT/client-init.txt" 2>&1 || return 1
    cu sol start >>"$OUT/client-init.txt" 2>&1
}

pair_nodes() {
    local link
    link=$(homens sol invite --dir "$HOMEDIR" --join 2>>"$OUT/pair.txt") || return 1
    cu sol pair "$link" >>"$OUT/pair.txt" 2>&1 || return 1
    unset link
}

# wait_reachable SECONDS: until the client's directory shows Homelab reachable over Solnet.
wait_reachable() {
    local i
    for i in $(seq 1 "$1"); do
        cl_do sol.solnet.status >"$OUT/client-status.json" 2>/dev/null &&
            [ "$(jq -r '[.devices[]|select(.name=="Homelab")][0].reachable' "$OUT/client-status.json")" = true ] && return 0
        sleep 1
    done
    return 1
}

client_status() { cl_do sol.solnet.status >"$OUT/$1" 2>&1; }

# setup_cmd approve|deny: run the copied Devices command in a terminal (a pty from
# script(1)) as the desktop user; sudo asks for apv's password. "deny" answers
# the prompt with Ctrl-C, as a user cancelling would.
setup_cmd() {
    local input
    case "$1" in
    approve) input='qa-netlab-pass\n' ;;
    deny) input='\003' ;;
    esac
    (sleep 8; printf "$input"; sleep 120) | cu timeout 150 script -qec 'sol network-setup --sudo' /dev/null
}

# check_route: the Devices "Check route and DNS" button, as the local signed-in
# browser sends it (same-user loopback session cookie, same Origin, Sec-Fetch-Site).
check_route() {
    local jar=/tmp/qa-cookies.txt
    rm -f "$jar"
    cu curl -sS --noproxy '*' -c "$jar" -o /dev/null http://127.0.0.1:7777/ >/dev/null 2>&1
    cu curl -sS --noproxy '*' -b "$jar" -X POST -H 'Origin: http://127.0.0.1:7777' -H 'Sec-Fetch-Site: same-origin' \
        -H 'Content-Type: application/json' -d '{}' -w '\nHTTP %{http_code}\n' http://127.0.0.1:7777/admin/v1/solnet/check-route
}

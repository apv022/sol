#!/bin/bash
# Sol network acceptance lab: host driver.
#
#   test/netlab/run.sh --sol PATH [--acc 1|2|all] [--out DIR] [--browsers "brave firefox"]
#   test/netlab/run.sh --commit REV [--repo /home/claude/sol] [--acc ...]
#
# PATH is a built sol binary (linux/amd64, ideally CGO_ENABLED=0) or a Sol source
# tree (built here with CGO_ENABLED=0). --commit checks REV out of --repo into a
# clean detached worktree under /var/tmp/qa-netlab-src/ and builds that. Produces DIR/results.tsv, DIR/results.md
# (pass / fail / could-not-run / info, one row per check) and all evidence.
# Runs as root on a disposable Linux host with Docker, QEMU and Go. See README.md.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
sol_spec= acc=all out= browsers="brave firefox" commit= repo=/home/claude/sol
while [ $# -gt 0 ]; do
    case "$1" in
    --sol) sol_spec=$2; shift 2 ;;
    --acc) acc=$2; shift 2 ;;
    --out) out=$2; shift 2 ;;
    --browsers) browsers=$2; shift 2 ;;
    --commit) commit=$2; shift 2 ;;
    --repo) repo=$2; shift 2 ;;
    *) echo "usage: $0 --sol PATH|--commit REV [--repo DIR] [--acc 1|2|all] [--out DIR] [--browsers LIST]" >&2; exit 2 ;;
    esac
done
if [ -n "$commit" ]; then
    full=$(git -C "$repo" rev-parse --verify "$commit^{commit}") || { echo "unknown commit $commit in $repo" >&2; exit 2; }
    sol_spec=/var/tmp/qa-netlab-src/${full:0:12}
    if [ ! -d "$sol_spec" ]; then
        mkdir -p /var/tmp/qa-netlab-src
        git -C "$repo" worktree add --detach "$sol_spec" "$full" >/dev/null || { echo "worktree for $full failed" >&2; exit 1; }
    fi
fi
[ -n "$sol_spec" ] || { echo "--sol or --commit is required" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "run as root on a disposable lab host" >&2; exit 2; }
out=${out:-/var/tmp/qa-netlab-runs/$(date -u +%Y%m%dT%H%M%SZ)}
mkdir -p "$out/bin" "$out/lab" "$out/out"
out=$(cd "$out" && pwd)
exec > >(tee -a "$out/host.log") 2>&1
for t in docker qemu-system-x86_64 qemu-img go socat convert apt-get dpkg-deb jq tcpdump Xvfb xwd xkbcomp; do
    command -v "$t" >/dev/null || { echo "missing host tool: $t (apt-get install qemu-system-x86 qemu-utils socat imagemagick jq tcpdump xvfb x11-apps x11-xkb-utils)" >&2; exit 2; }
done

# The sol binary under test.
if [ -f "$sol_spec" ] && [ -x "$sol_spec" ]; then
    cp "$sol_spec" "$out/bin/sol"
    echo "sol binary: $sol_spec" >"$out/sol-under-test.txt"
elif [ -f "$sol_spec/cmd/sol/main.go" ]; then
    rev=$(git -C "$sol_spec" rev-parse HEAD 2>/dev/null || echo unknown)
    dirty=$(git -C "$sol_spec" status --porcelain 2>/dev/null | head -1)
    (cd "$sol_spec" && CGO_ENABLED=0 go build -trimpath \
        -ldflags "-X github.com/apv022/sol/internal/daemon.Version=${rev:0:7}${dirty:+-dirty}" -o "$out/bin/sol" ./cmd/sol) ||
        { echo "sol build failed" >&2; exit 1; }
    echo "sol source: $sol_spec at $rev${dirty:+ (dirty)}" >"$out/sol-under-test.txt"
else
    echo "--sol must be a sol binary or a Sol source tree" >&2; exit 2
fi
sha256sum "$out/bin/sol" >>"$out/sol-under-test.txt"
(cd "$here/netlabd" && CGO_ENABLED=0 go build -o "$out/bin/netlabd" .) || { echo "netlabd build failed" >&2; exit 1; }
cp -r "$here/guest" "$out/lab/"
git -C "$here" rev-parse HEAD >"$out/lab-revision.txt" 2>/dev/null || :

# Client image and VM disk (cached).
: "${QA_IMAGE:=qa-archclient}"
if [ -z "$(docker images -q "$QA_IMAGE")" ] || [ "${QA_REBUILD:-0}" = 1 ]; then
    echo "building $QA_IMAGE"
    docker build -t "$QA_IMAGE" -f "$here/client/Dockerfile" "$here" >"$out/image-build.log" 2>&1 ||
        { echo "image build failed, see $out/image-build.log" >&2; exit 1; }
fi
disk=$(QA_IMAGE=$QA_IMAGE "$here/vm/build-rootfs.sh" "${QA_CACHE:-/var/tmp/qa-netlab-cache}") || { echo "VM disk build failed" >&2; exit 1; }
echo "VM disk: $disk"

. "$here/vm/vm.sh"
trap 'vm_stop' EXIT
echo "booting lab VM (TCG without KVM: slow)"
vm_boot "$disk" "$out" || { printf 'setup.vm\tcould-not-run\tlab VM did not boot\tvm/console.log\n' >>"$out/out/results.tsv"; exit 1; }

run_acc() { # run_acc N TIMEOUT
    echo "acceptance $1: running in the VM (timeout $2 s)"
    vm_run "$2" "OUT=/qa/out ACC1_BROWSERS='$browsers' ACC2_BROWSERS='$browsers' bash /qa/lab/guest/acc$1.sh >/qa/out/acc$1.log 2>&1"
    local rc=$?
    [ "$rc" = 124 ] && printf 'acc%s.timeout\tfail\tacceptance %s did not finish in %ss\tacc%s.log\n' "$1" "$1" "$2" "$1" >>"$out/out/results.tsv"
    return 0
}
case "$acc" in
1) run_acc 1 "${QA_ACC1_TIMEOUT:-9000}" ;;
2) run_acc 2 "${QA_ACC2_TIMEOUT:-5400}" ;;
all)
    run_acc 1 "${QA_ACC1_TIMEOUT:-9000}"
    # Fresh VM for acceptance 2 (no namespaces, capabilities or state left from acceptance 1).
    vm_stop; mv "$out/out/results.tsv" "$out/out/results-acc1.tsv"; mkdir -p "$out/out/acc1"
    for f in "$out/out"/*; do [ "$f" = "$out/out/acc1" ] || mv "$f" "$out/out/acc1/"; done
    vm_boot "$disk" "$out" || { printf 'setup.vm\tcould-not-run\tlab VM did not reboot for acceptance 2\tvm/console.log\n' >>"$out/out/results.tsv"; exit 1; }
    run_acc 2 "${QA_ACC2_TIMEOUT:-5400}"
    awk -F'\t' 'BEGIN{OFS="\t"} {$4 = ($4 == "" ? "" : "acc1/" $4); print}' "$out/out/acc1/results-acc1.tsv" | cat - "$out/out/results.tsv" >"$out/out/results.all" && mv "$out/out/results.all" "$out/out/results.tsv" ;;
esac
vm_stop
trap - EXIT
if [ "$acc" != 1 ]; then
    # Android client for the exit: an emulator needs KVM (or hours of TCG) and the SDK host.
    why="no /dev/kvm on the lab host"
    [ -e /dev/kvm ] && why="KVM present but the Android SDK/emulator images are not available offline here"
    printf 'exit.android-client\tcould-not-run\t%s; Android SDK download host (dl.google.com) blocked by the egress proxy; same-device capture is not substituted\t\n' "$why" >>"$out/out/results.tsv"
fi

# Screenshots to PNG, then the table.
find "$out/out" -name '*.xwd' | while read -r f; do convert "$f" "${f%.xwd}.png" 2>/dev/null && rm -f "$f"; done
{
    echo "# Sol network acceptance: $(head -1 "$out/sol-under-test.txt")"
    echo
    echo "Lab revision $(cat "$out/lab-revision.txt" 2>/dev/null), VM disk $(basename "$disk"), $(date -u +%FT%TZ)."
    echo
    echo "| Check | Result | Detail | Evidence |"
    echo "|---|---|---|---|"
    awk -F'\t' '{gsub(/\|/,"\\|",$3); printf "| %s | %s | %s | %s |\n", $1, $2, $3, $4}' "$out/out/results.tsv"
    echo
    awk -F'\t' '{n[$2]++} END {for (k in n) printf "%s: %d  \n", k, n[k]}' "$out/out/results.tsv"
} >"$out/results.md"
cp "$out/out/results.tsv" "$out/results.tsv"
echo "results: $out/results.md"

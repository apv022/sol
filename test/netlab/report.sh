#!/bin/bash
# Regenerate DIR/results.md and DIR/results.tsv from a lab run directory
# (run.sh calls this at the end; it can be rerun by hand on any run directory).
#   test/netlab/report.sh DIR [VM_DISK_KEY]
set -uo pipefail
out=$(cd "$1" && pwd)
disk=${2:-$(awk '/^VM disk:/{print $3}' "$out/host.log" 2>/dev/null | tail -1)}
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
    shopt -s nullglob
    sums=("$out"/out/acc1/browser/*/summary.json "$out"/out/browser/*/summary.json)
    if [ "${#sums[@]}" -gt 0 ]; then
        echo
        echo "## Browser cases"
        echo
        echo "| Case | System lookup | First HTTP / Location | :443 SYNs | Final URL | Title | .sol upstream | Verdict |"
        echo "|---|---|---|---|---|---|---|---|"
        for f in "${sums[@]}"; do
            [ -f "$f" ] || continue
            dir=$(dirname "$f")
            sys=$(awk '/^## getent/{getline; print $1; exit}' "$dir/system-lookup.txt" 2>/dev/null)
            jq -r --arg case "$(basename "$dir")" --arg sys "${sys:-none}" \
                '"| \($case) | \($sys) | \(.first_http // "" | if . == "" then "none" else . end)\(if (.location // "") != "" then " -> " + .location else "" end) | \(.https_syns // "n/a") | \(.final_url) | \(.title) | \(.upstream_sol_queries) | \(.verdict) |"' "$f"
        done
    fi
} >"$out/results.md"
cp "$out/out/results.tsv" "$out/results.tsv"
echo "results: $out/results.md"

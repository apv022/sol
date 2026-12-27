#!/bin/bash
# Read only pinned commits from local app repositories. No fetch, build scripts,
# installation, real user profiles, routing or publisher credentials.
set -euo pipefail
umask 077
root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GOPATH="$(go env GOPATH)" GOCACHE="$(go env GOCACHE)" HOME="$tmp"
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
unset SOL_API SOL_AGENT_KEY SOL_APP_TOKEN SOL_DIR SOL_APP_DATA SOL_APP_LISTEN SOL_TOKEN
run_example(){
 local name=$1 repo=$2 sha=$3
 mkdir -p "$tmp/$name"
 git -C "$repo" --no-replace-objects archive "$sha" | tar -xf - -C "$tmp/$name"
 (
 cd "$tmp/$name"
 mkdir adopter
 cp "$root/test/console/adapters/common.go.txt" adopter/common_test.go
 cp "$root/test/console/adapters/$name.go.txt" adopter/app_test.go
 go mod edit -replace "github.com/apv022/sol=$root"
 echo "Checking $name at $sha"
 go test -mod=readonly -race -count=1 -v ./adopter
 )
}
run_example ares "${1:?path to Ares repository}" 84a183e47ad71f0fb28741498078bc934288da9e
run_example raytube "${2:?path to RayTube repository}" ee27230869b919ab9c75f89375cff37c6109e237

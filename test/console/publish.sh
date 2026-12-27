#!/bin/sh
# Run only in an archive of the reviewed SolCrypt revision, without downloads.
set -eu
test "$#" -eq 1 || { echo "usage: $0 /path/to/solcrypt" >&2; exit 2; }
rev=11c6f8ebb6c01fd7ceea92ce411165b166f2813e
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git -C "$1" archive "$rev" >"$tmp/src.tar"
tar -xf "$tmp/src.tar" -C "$tmp"
cp "$(dirname "$0")/publish_test.go.txt" "$tmp/publish_test.go"
cd "$tmp"
GOWORK=off GOPROXY=off GOTOOLCHAIN=local go test -mod=readonly -race -count=1 -tags consolepublish -run '^TestConsolePublicNote$' -v .

#!/bin/sh
# Usage: test/console/relay.sh [--nip11] ./bin/sol [path/to/solcrypt]
set -eu
info=no
if [ "${1:-}" = --nip11 ]; then info=yes; shift; fi
[ "$#" -eq 1 ] || [ "$#" -eq 2 ] || exit 2
src=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GOWORK=off GOTOOLCHAIN=local
(cd "$src/relay" && go build -buildvcs=false -mod=readonly -o "$tmp/probe" .)
if [ "$#" -eq 2 ]; then
  mkdir "$tmp/signer"
  git -C "$2" archive 11c6f8ebb6c01fd7ceea92ce411165b166f2813e >"$tmp/src.tar"
  tar -xf "$tmp/src.tar" -C "$tmp/signer"
  cp "$src/relay/solcrypt_test.go.txt" "$tmp/signer/relay_test.go"
  (cd "$tmp/signer" && GOPROXY=off go test -mod=readonly -count=1 -run '^TestGatewayDisposableNote$' .)
  test -s "$tmp/signer/event.json"
fi
python3 -B "$src/../gateway/relay.py" "$1" "$tmp/probe" "$info"

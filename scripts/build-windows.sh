#!/bin/sh
# Builds Sol.exe, the Windows launcher (design/WINDOWS.md), with its payload: the Linux sol of
# this version (tor embedded unless SOL_NO_TOR=1) and the pinned Alpine minirootfs.
#
#   scripts/build-windows.sh [OUT]      (default: bin/Sol.exe; SOL_VERSION overrides the version)
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
out=${1:-bin/Sol.exe}
version=${SOL_VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
pay=cmd/solwin/payload
mkdir -p "$pay" "$(dirname "$out")"

tags=bundled
if [ "${SOL_NO_TOR:-}" = 1 ]; then
	tags=
elif [ ! -d internal/runtime/bin/linux-amd64 ]; then
	sh scripts/fetch-tor.sh
fi
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags "$tags" \
	-ldflags "-X github.com/apv022/sol/internal/daemon.Version=$version" -o "$pay/sol-linux" ./cmd/sol
sh scripts/fetch-alpine.sh "$pay/alpine.tar.gz"
printf '%s\n' "$version" > "$pay/VERSION"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags payload -ldflags "-H=windowsgui" -o "$out" ./cmd/solwin
echo "built $out ($version)"

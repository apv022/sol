#!/bin/sh
# Downloads the Alpine minirootfs that Sol.exe imports as its WSL distro (design/WINDOWS.md)
# and checks it against the pinned SHA-256. A file already there with the right checksum is
# kept. Moving to a new Alpine: change both lines below, from
# https://dl-cdn.alpinelinux.org/alpine/v<x.y>/releases/x86_64/<file>.sha256, and review.
#
#   scripts/fetch-alpine.sh OUT     (default: cmd/solwin/payload/alpine.tar.gz)
#
# Needs: sh, curl, sha256sum (or shasum).
set -eu

ALPINE_VERSION=3.25.0
ALPINE_SHA256=2ca566adec81d9e0002c2a50366c3a139236bfc9b5763165fd02809613bab568

root=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-$root/cmd/solwin/payload/alpine.tar.gz}
branch=v$(echo "$ALPINE_VERSION" | cut -d. -f1-2)
url=https://dl-cdn.alpinelinux.org/alpine/$branch/releases/x86_64/alpine-minirootfs-$ALPINE_VERSION-x86_64.tar.gz

sum() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

if [ -f "$out" ] && [ "$(sum "$out")" = "$ALPINE_SHA256" ]; then
	exit 0
fi
mkdir -p "$(dirname "$out")"
tmp=$out.download
curl -fsSL --proto =https -o "$tmp" "$url"
got=$(sum "$tmp")
if [ "$got" != "$ALPINE_SHA256" ]; then
	rm -f "$tmp"
	echo "fetch-alpine: checksum mismatch for $url: got $got, want $ALPINE_SHA256" >&2
	exit 1
fi
mv "$tmp" "$out"
echo "fetch-alpine: alpine-minirootfs $ALPINE_VERSION ok"

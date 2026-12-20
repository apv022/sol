#!/bin/sh
# Stage the pinned UIs under their original paths so relative SDK imports
# resolve against the very kit and JS SDK being shipped.
set -eu
tmp=$(mktemp -d)
trap 'find "$tmp" -depth -delete' EXIT
ln -s "$PWD/ui" "$tmp/ui"
ln -s "$PWD/sdk" "$tmp/sdk"
for id in files notes photos tasks calendar; do
  dir=$(go list -f '{{.Dir}}' "github.com/apv022/sol-$id")
  dest="$tmp/apps/$id"
  mkdir -p "$dest"
  ln -s "$dir/ui" "$dir/test" "$dest"
  if [ -d "$dir/testdata" ]; then ln -s "$dir/testdata" "$dest"; fi
done
go build -o "$tmp/browser" ./cmd/browsertest
# Every suite an app ships: test/ and any test/<name>/ with its own index.html.
suites=$(cd "$tmp" && for d in apps/*/test apps/*/test/*/; do [ -f "$d/index.html" ] && echo "${d%/}"; done)
(cd "$tmp" && ./browser $suites)

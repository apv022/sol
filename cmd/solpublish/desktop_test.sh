#!/usr/bin/env bash
# Native package smoke. Run from the checkout on an isolated dev machine.
set -euo pipefail
umask 077
tmp=$(mktemp -d)
shutdown() {
  if [[ -n "${pid:-}" ]]; then kill -INT "$pid" || true; wait "$pid" || true; fi
  rm -rf "$tmp"
}
trap shutdown EXIT
mkdir "$tmp/stage"
go build -trimpath -buildvcs=false -o "$tmp/stage/comet" ./sdk/go/publish/example
platform="$(go env GOOS)-$(go env GOARCH)"
cd "$tmp"
unset SOL_API SOL_AGENT_KEY SOL_APP_TOKEN
export HOME="$tmp" SOL_DIR="$tmp/host" SOL_NOTIFY=off SOL_NO_BROWSER=1
publisher=$("${SOL:?}" channel new example --out signing.key | awk '/^Channel / {print $3}')
common=(--app comet --publisher "$publisher" --repository example/comet)
previous=(--first)
for version in 1.0.0 1.1.0; do
  input=("${common[@]}" --version "$version")
  "${SOLPUBLISH:?}" init "${input[@]}" --example --exec comet --out stage/app.json
  "$SOLPUBLISH" pack --dir stage --out "$version.tar"
  "$SOLPUBLISH" pack --dir stage --out "$version.again"
  cmp "$version.tar" "$version.again"
  args=("${input[@]}" "${previous[@]}" --artifact "$platform=$version.tar")
  "$SOLPUBLISH" sign "${args[@]}" --key signing.key --out "$version.bin"
  "$SOLPUBLISH" verify "${args[@]}" --record "$version.bin" | tee verify.log
  digest=$(shasum -a 256 "$version.tar" | awk '{print $1}')
  grep -Fx "sol app bootstrap comet example/comet $publisher $digest" verify.log
  if [[ "$version" == 1.1.0 ]]; then
    if "$SOLPUBLISH" verify "${input[@]}" --previous 1.0.0.bin --artifact "$platform=$version.tar" --record "$version.bin"; then
      echo 'accepted an unexpected compatibility claim' >&2
      exit 1
    fi
  fi
  previous=(--previous "$version.bin" --no-data-change-from "$version")
  mv stage/app.json "$version.json"
done
"$SOL" init --name developer --device localhost --transport clearnet --listen 127.0.0.1:0 --ui 127.0.0.1:0 --files "$tmp/files" >/dev/null
"$SOL" run >daemon.log 2>&1 & pid=$!
for i in {1..120};do
  if "$SOL" status >/dev/null 2>&1;then break;fi
  sleep .25
done
mkdir app
tar xf 1.0.0.tar -C app
"$SOL" app install app
"$SOL" do comet.version --json | grep -F 1.0.0
"$SOL" app trust-updates comet 1.0.0 example/comet "$publisher"
"$SOL" app revoke-updates comet 1.0.0
echo 'PASS reproducible pack, two signed releases, native SDK action, explicit local trust and revocation'

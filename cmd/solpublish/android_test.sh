#!/usr/bin/env bash
# Offline Android integration. Supply SOL, SOLPUBLISH, ANDROID_HOME and a JDK.
set -euo pipefail
umask 077
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
tools=${ANDROID_HOME:?}/build-tools/35.0.0
publisher=$("${SOL:?}" channel new example --out signing.key | awk '/^Channel / {print $3}')
keytool -genkeypair -keystore disposable.jks -alias tester -keyalg RSA -dname CN=Test \
  -storepass disposable -keypass disposable -validity 10 >/dev/null
build(){
  cat >AndroidManifest.xml <<XML
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="org.example.comet" android:versionCode="$2" android:versionName="$1">
  <uses-sdk android:minSdkVersion="26" android:targetSdkVersion="35"/>
  <application android:hasCode="false"/>
</manifest>
XML
  "$tools/aapt2" link --manifest AndroidManifest.xml -I "$ANDROID_HOME/platforms/android-35/android.jar" -o unsigned.apk
  "$tools/apksigner" sign --ks disposable.jks --ks-pass pass:disposable --out "$3.apk" unsigned.apk
}
reject(){
  if "$@"; then echo "Unexpected acceptance" >&2; exit 1; fi
}
build 1.0.0 10 initial
cert=$("$tools/apksigner" verify --print-certs initial.apk | awk '/^Signer #1 certificate SHA-256 digest:/ {print $NF}')
common=(--publisher "$publisher" --app comet --repository example/comet)
identity=(--package org.example.comet --cert "$cert")
current=("${common[@]}" --version 1.0.0)
"${SOLPUBLISH:?}" init "${current[@]}" "${identity[@]}" --out first.json
first=("${current[@]}" --first --artifact android-arm64=initial.apk --android-manifest first.json --build-tools "$tools")
"$SOLPUBLISH" sign "${first[@]}" --key signing.key --out first.bin
"$SOLPUBLISH" verify "${first[@]}" --record first.bin
next=("${common[@]}" --version 1.1.0)
"$SOLPUBLISH" init "${next[@]}" "${identity[@]}" --out next.json
"$SOLPUBLISH" init "${next[@]}" --package org.example.comet --cert "$(printf '%064d' 0)" --out wrong.json
"$SOLPUBLISH" init "${next[@]}" --package org.other.comet --cert "$cert" --out other.json
up=("${next[@]}" --previous first.bin --previous-apk initial.apk --build-tools "$tools")
build 1.1.0 10 stale
reject "$SOLPUBLISH" sign "${up[@]}" --android-manifest next.json --artifact android-arm64=stale.apk --key signing.key --out next.bin
build 1.1.0 11 next
for manifest in wrong.json other.json; do
  reject "$SOLPUBLISH" sign "${up[@]}" --android-manifest "$manifest" --artifact android-arm64=next.apk --key signing.key --out next.bin
done
up+=(--android-manifest next.json --artifact android-arm64=next.apk)
"$SOLPUBLISH" sign "${up[@]}" --key signing.key --out next.bin
"$SOLPUBLISH" verify "${up[@]}" --record next.bin
printf 'PASS Android app and channel signatures, package and certificate checks, increasing version code\n'

#!/usr/bin/env bash
# Runs the Android shell's pure-logic tests on a plain JDK (no emulator, no android.jar): the
# classes listed in SRC have no Android types, and each test is a class with a main that exits
# non-zero on failure. Uses the toolchain's JDK (TC, default ~/sol-mobile/.toolchain) or PATH's.
set -euo pipefail
cd "$(dirname "$0")"
TC=${TC:-$HOME/sol-mobile/.toolchain}
[ -x "$TC/jdk/bin/javac" ] && export PATH=$TC/jdk/bin:$PATH
SRC="../app/src/app/sol/AnchorRequest.java ../app/src/app/sol/VpnPolicy.java ../app/src/app/sol/PhotoPolicy.java ../app/src/app/sol/WebInsets.java ../app/src/app/sol/ApkPolicy.java ../app/src/app/sol/DeviceAccess.java ../app/src/app/sol/PagePolicy.java ../app/src/app/sol/MenuPins.java ../app/src/app/sol/NoticePolicy.java ../app/src/app/sol/WifiDirectPolicy.java ../app/src/app/sol/BlePolicy.java ../app/src/app/sol/DriveListing.java ../app/src/app/sol/NotesAudio.java ../app/src/app/sol/SharePolicy.java ../app/src/app/sol/DnsPolicy.java ../app/src/app/sol/RecFiles.java ../app/src/app/sol/HomeShortcut.java ../app/src/app/sol/ShortcutIcon.java"
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
javac -Xlint:-options -source 11 -target 11 -d "$OUT" $SRC $(find app -name '*Test.java')
for t in $(cd app && find . -name '*Test.java' | sed 's|^\./||; s|\.java$||; s|/|.|g'); do
  java -cp "$OUT" "app.$t"
done

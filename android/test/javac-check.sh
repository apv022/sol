#!/usr/bin/env bash
# Compile-checks the whole Android shell (app/src) without the Android SDK, for machines where
# dl.google.com is out of reach. ANDROID_JAR must point at an Android framework jar, for example
# Robolectric's org.robolectric:android-all:14-robolectric-10818077 from Maven Central (verify its
# .sha1 there). R.java is a stub generated from the R.<type>.<name> references in the sources,
# since aapt2 is part of the SDK. This is weaker than android/build.sh: android-all also holds
# hidden framework APIs, so a hidden-API call compiles here and fails against the SDK's
# android.jar, and nothing is dexed, linked or packaged.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ANDROID_JAR:?set ANDROID_JAR to an Android framework jar}"
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
mkdir -p "$OUT/gen/app/sol"
{
  echo "package app.sol;"
  echo "public final class R {"
  for type in $(grep -oh 'R\.[a-z]*\.[A-Za-z_0-9]*' app/src/app/sol/*.java | cut -d. -f2 | sort -u); do
    echo "  public static final class $type {"
    n=0
    for name in $(grep -oh "R\.$type\.[A-Za-z_0-9]*" app/src/app/sol/*.java | cut -d. -f3 | sort -u); do
      n=$((n+1)); echo "    public static final int $name = 0x7f0$n;"
    done
    echo "  }"
  done
  echo "}"
} >"$OUT/gen/app/sol/R.java"
javac -Xlint:-options -source 11 -target 11 -nowarn -classpath "$ANDROID_JAR" -d "$OUT/classes" \
  $(find app/src -name '*.java') "$OUT/gen/app/sol/R.java"
echo "javac-check: $(find "$OUT/classes" -name '*.class' | wc -l) classes compiled against $(basename "$ANDROID_JAR")"

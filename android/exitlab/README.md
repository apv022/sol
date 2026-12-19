# Android capture fixture

Build this standalone test only for a fresh API 30 AOSP x86_64 AVD
(Android SDK built for x86_64, ranchu) in a VM or container without
external networking. The package name, manifest and test key are independent
of Sol. It permits only its own UID on the test VPN. It has no peer,
no physical device path and no production signing step.

Run from this directory with a JDK and Android SDK 35. Use an empty
temporary directory and a disposable local test key.

```sh
set -eu
out=$(mktemp -d)
b="$ANDROID_HOME/build-tools/35.0.0"
j="$ANDROID_HOME/platforms/android-35/android.jar"
javac -source 11 -target 11 -classpath "$j" -d "$out" Lab.java
"$b/d8" --min-api 29 --lib "$j" --output "$out" "$out"/app/sol/exitlab/*.class
"$b/aapt" package -f -M AndroidManifest.xml -I "$j" -F "$out/lab.apk"
cd "$out"
"$b/aapt" add lab.apk classes.dex
keytool -genkeypair -alias test -storepass disposable -keypass disposable -dname CN=Disposable -keyalg RSA -keystore test.jks -validity 1
"$b/apksigner" sign --ks test.jks --ks-pass pass:disposable --out capture.apk lab.apk
adb -e install --no-incremental capture.apk
adb -e shell am start -n app.sol.exitlab/.Lab
```

Use the test emulator's VPN consent dialog. Read only
`adb -e logcat -d -s SolCapture`. Success requires captured, worker loss
captured and closed. The first two markers require TCP and UDP packets
on ports 53 and 8088 in both address families, including after replacing
the worker descriptor. The service keeps the original descriptor until
the drill ends. This checks packet capture without forwarding. It cannot
prove OS resolver selection, lockdown on service death, paired transit
or Internet access. Discard the AVD and temporary directory.

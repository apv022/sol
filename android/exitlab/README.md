# Android capture fixture

Build this standalone test only for a fresh API 30 AOSP x86_64 AVD
(Android SDK built for x86_64, ranchu) in a VM or container without
external networking. The package name, manifest and test key are independent
of Sol. It permits only its own UID on the test VPN. It has no peer,
no physical device path and no production signing step.

In the isolated environment start `python3 resolver.py` on an unused
loopback UDP port 53. Launch the AVD with `-dns-server 127.0.0.1` so its
simulated cellular network can resolve lab.test. Use an environment where
unprivileged loopback port 53 is available. The responder never recurses.

Run from this directory with Bash, a JDK and Android SDK 35. Use an empty
temporary directory and a disposable local test key.

```bash
set -eu
out=$(mktemp -d)
b="$ANDROID_HOME/build-tools/35.0.0"
j="$ANDROID_HOME/platforms/android-35/android.jar"
javac -source 11 -target 11 -classpath "$j" -d "$out" Lab.java ../app/src/app/sol/{VpnPolicy,DnsPolicy,VpnRoutes,PlatformDns}.java
"$b/d8" --min-api 29 --lib "$j" --output "$out" "$out"/app/sol/*.class
"$b/aapt" package -f -M AndroidManifest.xml -I "$j" -F "$out/lab.apk"
cd "$out"
"$b/aapt" add lab.apk classes.dex
keytool -genkeypair -alias test -storepass disposable -keypass disposable -dname CN=Disposable -keyalg RSA -keystore test.jks -validity 1
"$b/apksigner" sign --ks test.jks --ks-pass pass:disposable --out capture.apk lab.apk
adb -e install --no-incremental capture.apk
adb -e shell am start -n app.sol.exitlab/app.sol.Lab
```

Accept VPN consent only on the test emulator. Inspect
`adb -e logcat -d -s SolCapture`. Require all markers in order.

* `platform answer 1` and `platform answer 28` exercise the production
  same-UID socket and Android resolver before capture. Check both synthetic
  query types at the loopback responder.
* `private platform DNS` and `private Sol DNS` use identical routes,
  address, MTU, app scope and family policy. Only DNS registration varies.
  Each requires the expected presence or absence of the Sol server in
  LinkProperties and a numeric packet in the private TUN. Never request
  a private name during the platform-only control.
* `captured`, `worker loss captured` and `closed` require UDP and TCP on
  ports 53 and 8088 in both families, including after replacing the worker
  descriptor. The service retains its own descriptor until the drill ends.

This fixture does not pair a phone, forward packets to an Anchor, certify
calls or verify lockdown on service death. Discard the AVD and temporary
directory and stop the test resolver.

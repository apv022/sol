# Sol Mobile 0.3.0 verification

Generated from Sol android/, previous mobile commit 147a90d. ARM64 APK validated against beta 9 package and certificate, code 20009 to 30099. Package Manager accepted the in-place replacement. Both ARM executables failed under x86 native translation. Physical ARM startup, Android confirmation and return to Home remain unverified.
Android 14 native x86_64 debug 0.3.0 to 0.3.1 in-place upgrade passed with unchanged identity, config, peer hostnames and marker file. With VPN active the emulator reached a paired .sol service and fresh public HTTPS. Off/on routing state and public HTTPS after restart passed. Still test cellular handover, clipped controls on device, private SSH, Brave and Discord.

## Solnet VPN: DNS, lifecycle and Internet via Anchor (2026-12-19, wt-android)

Root cause of "public DNS fails / new calls fail with routing on" (reproduced with the real node
and an emulated shell, `android/test/vpnlab/private-dns.sh`, Go node + emulated shell, not
Android): the node forwarded public names to the resolvers captured once at VPN handoff, never
the `dns-servers` file the shell rewrites on network changes, so after Wi-Fi to cellular every
lookup went to the old network's resolver (SERVFAIL after ~2.4 s) while open connections kept
working. Also fixed: oversized answers were dropped (no reply), DNS over TCP and Private DNS's
port 853 probe were black-holed. Before: 5 of 9 checks failed; after: 9 of 9 pass.

Shell: SolnetVpn follows the node's wish (status `vpn`, `solnet_vpn` event) through VpnPolicy
(JVM-tested). Solnet off then on rebuilds the VPN. Revocation turns System routing and any exit
off in the node. Always-on starts the node and waits for it. Exit mode (gated) routes
everything, keeps its descriptor so the block survives a node crash, and is handed over again.

What could not run here: android/build.sh (needs the Android SDK from dl.google.com, blocked), an
emulator (no /dev/kvm, SDK blocked), and anything on a phone. The Java was compile-checked with
`android/test/javac-check.sh` against Robolectric's android-all 14 (Maven Central); VpnPolicy and
DnsPolicy run on a plain JDK (`android/test/run.sh`).

Smallest safe Pixel checks for APV (a debug or draft build; nothing here was run on a phone):
- [ ] Private mode, Wi-Fi: System routing on; in Brave or Vanadium open a never-visited public
  site, then the private .sol service; then a new voice call (Discord or ChatGPT).
- [ ] Network change: with routing on, turn Wi-Fi off (cellular only), open another never-visited
  site and start a new call; turn Wi-Fi back on and repeat. This is the case that failed.
- [ ] Private DNS: Settings > Network > Private DNS on Automatic (default) and on a hostname:
  note whether .sol still resolves (Strict hostname is expected to bypass the .sol resolver).
- [ ] Solnet off then on in Sol: the key icon comes back and System routing shows on.
- [ ] Revoke: Settings > VPN > Sol > Disconnect; Sol's switch shows off and browsing works.
- [ ] Always-on: Settings > VPN > Sol > Always-on, reboot; the VPN comes back with Sol. Then
  "Block connections without VPN" on: Sol itself must still sync (it is the VPN app). Turn both
  off afterwards.
- [ ] Internet via Anchor needs a build with `-tags sol_android_exit` (not the release build) and
  an authorized Anchor; check public IP shows the Anchor's, then kill Sol from Android's app info
  and see whether browsing is blocked (only with "Block connections without VPN") or direct.

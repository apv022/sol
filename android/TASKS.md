# Sol Mobile 0.3.0 verification

Generated from Sol android/, previous mobile commit 147a90d. ARM64 APK validated against beta 9 package and certificate, code 20009 to 30099. Package Manager accepted the in-place replacement. Both ARM executables failed under x86 native translation. Physical ARM startup, Android confirmation and return to Home remain unverified.
Android 14 native x86_64 debug 0.3.0 to 0.3.1 in-place upgrade passed with unchanged identity, config, peer hostnames and marker file. With VPN active the emulator reached a paired .sol service and fresh public HTTPS. Off/on routing state and public HTTPS after restart passed. Still test cellular handover, clipped controls on device, private SSH, Brave and Discord.

## Photos

- [x] Native MediaStore album selection, partial-access state, persisted job and receipts, Wi-Fi policy, exclusive Files intake, Off and revocation status. JVM policy tests and debug compilation.
- [ ] Full access, Off, Wi-Fi retry, restart, paired background import and restore passed on API 34 (see root TASKS.md). Verify limited access, mid-transfer revoke and physical signed in-place upgrade before shipping.

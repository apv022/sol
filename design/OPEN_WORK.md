# Open work (handoff, 2026-12-06)

Where things stand. Start here, then [PQ_IDENTITY.md](PQ_IDENTITY.md) and PROTOCOL.md for the
latest protocol. Released: **v0.2.0-beta.6** on apv022/sol and apv022/sol-mobile (2026-12-06,
built from `df760ab`; `main` = `82251f4`, which reverts two later commits back to exactly that
code, see §CI). beta.6 is a clean break: post-quantum keys (ML-DSA-87) and encryption (X25519 +
ML-KEM-768), protocol v4, older nodes cannot connect.

## CI: intermittent failures (fix these first)

`main` passes CI, but not every run: a rerun of the failed job usually passes. Each item below
was seen on GitHub Actions on 2026-12-06. Find the root cause, fix, prove with
`go test -race -count=50` (and `GOMAXPROCS=2`, the CI runners are small), never by relaxing an
assertion or a timeout alone.

1. **`TestBLELink` (internal/e2e/ble_test.go:83), macOS and Windows: "timed out waiting for a
   session over BLE".** Root cause found: `session.Manager.NoteBLE` drops a Bluetooth LE link
   whose device has no keeper yet; a daemon that just started can learn of the link before its
   keepers are up. ML-DSA signing at start-up is slow under `-race` (16 ms a signature on a
   desktop, more on CI runners), which opened the window. The fix was written and then rolled
   back at APV's request (only to get back to a known-green commit, not because it was wrong):
   commit **`57b0778`** "Keep a Bluetooth LE link noted before its device's keeper starts"
   (NoteBLE always records the hint for NearbyTTL; a keeper that starts later uses it; anonymous
   contacts are still filtered out by `endpointsFor`; a test in internal/session/nearby_test.go).
   Re-apply it with `git cherry-pick 57b0778` (it is in history, reverted by `82251f4`).
   This is a real bug on phones too, not only a test problem.
2. **"TempDir RemoveAll cleanup: ... directory not empty"** (TestConformance subtests,
   TestPairPersistsPeers, TestPortSharing, TestEventsCommand), all OSes. Cause: `lastseen.json`
   (internal/daemon/daemon.go `markSeen`/`saveLastSeen`, added in beta.6) is written after or
   while a daemon closes. `df760ab` already stops writes once `d.ctx` is cancelled and saves once
   in Close, but two races remain: (a) a `markSeen` that checked "not closing" just before
   `Close` cancelled can still be writing when Close returns; (b) Close always writes, and
   `sol stop` returns before a background daemon has exited. Commit **`cbec549`** (rolled back)
   fixed (b) by saving in Close only when sessions ended while closing. The full fix: do the
   closing check and the write under `seenMu` together, keep a dirty flag, and let Close take
   `seenMu` for the final save, so no write can outlive Close. Cherry-pick `cbec549` and add that.
3. **`TestFallbackAndReturn` (internal/session/paths_test.go), all OSes.** Older than beta.6.
   Two symptoms: "timed out waiting for a session over tor" (no Tor session within 10 s after
   direct is refused) and "path states: []" (the Tor session reports "best path" but the side
   that dialed it has no failure record for direct). An earlier change only relaxed the reason
   check; that is not a fix. Suspects: the session draining change (053c5a2: a replaced session
   drains, `Retired()`, the keeper waits on it) changing which session is current or delaying the
   redial; hedged dialing; the tie-break. Instrumentation from an earlier investigation is on
   branch `wip/fallback-flake` (not for main).
4. **`TestChannels` (internal/e2e/channels_test.go:252), Linux: "sol: not_found: no earlier
   version of demo is kept".** Seen once on `82251f4`, passed on rerun. Not investigated: the
   rollback finds no kept earlier version, so the update that should have kept one has probably
   not finished (or happened twice) when the test rolls back.

Also check while there: ML-DSA under `-race` makes every test that signs a lot slower; the 15 s
`eventually` in internal/e2e may be tight on CI for other tests too. Prefer waiting for a real
condition over raising timeouts.

## Post-quantum follow-ups ([PQ_IDENTITY.md](PQ_IDENTITY.md))

- **Upgrade on a real phone:** the in-place upgrade from an Ed25519-era data directory
  (internal/daemon/upgrade.go) is tested on desktop and in `TestUpgradeFromEd25519`, never on
  Android. Check that the Android shell starts the daemon on an old data directory (it must not
  treat `identity.ErrOldKeyring` as "not set up": `daemon.Initialised` already counts it) and that
  the phone's app data comes along.
- **Smaller handshakes for Bluetooth and Tor:** a handshake between known devices is about 14 KB
  (two ML-DSA-87 signatures, the device key, the key exchange, both bundles). (a) Bundles by
  reference: the Hello and Request carry the SHA-256 of the bundle each side holds for the other,
  and a bundle is sent only when stale. (b) Resumption tickets: a session hands out a single-use
  ticket (HKDF of its keys, 24 hours) and a reconnect does a symmetric-only handshake (fresh
  ML-KEM exchange mixed with the ticket, no signatures), about 2.5 KB. Protocol change: bump the
  wire version and document it in PROTOCOL.md.
- **Feed entry signatures:** every entry carries a 4.6 KB ML-DSA-87 signature. Entries are hash
  chained, so signing only a chain's newest entry (keeping one signature per chain) would cut
  storage and sync size. Do it only if storage or sync time shows the need.
- **Demoting an admin device:** `PATCH devices/{id} {admin:false}` clears the flag and the device
  drops P when it adopts the new list; an offline or stolen device keeps P until P is rotated
  with the words (`RotatePerson`). The UI says so. Better: offer the rotation right there (ask
  for the words), or rotate P automatically when another admin is online and the person agrees.

## Features left from the plan

- **Channels UI:** "Get more apps" and Updates on the Apps page; Settings › Apps shows each app's
  channel, version, policy and Rollback (actions and admin endpoints exist).
- **Android APK updates through channels:** the shell downloads the APK, checks its sha256 against
  the release and its package and signing certificate against the app's binding, installs with
  PackageInstaller (REQUEST_INSTALL_PACKAGES; no prompt on Android 12+ for apps Sol installed),
  and reports the installed release to the daemon (new admin endpoint, so the pinned seq moves).
- **Channels follow-ups:** blob relay between my devices, garbage collection of stored artifacts,
  a "channel moved" record for a leaked key.
- **Wi-Fi Direct and BLE:** built, never run on real phones. Needs two Android 10+ phones: discovery,
  group join without a dialog, sessions over the p2p link, BLE adverts and L2CAP, battery cost.
- **`sol ssh`:** works (tested with two daemons and a stand-in sshd). Possible next steps: an
  action for agents (it is interactive today, so CLI only), and a Sharing-page shortcut "Let
  <person> ssh in" that adds the `ssh` service for port 22.
- **Virtual network (Tailscale-like):** after reliability, per APV.
- **Agent:** design draft in design/apps/AGENT.md with four open questions for APV (name/repo, web
  tools in v1, default key scope, voice). Build only after APV answers.
- **Music sharing app:** APV wants it next after the agent; not designed yet.
- **Profile:** the app API has no avatar field yet (note in API.md).

## Raypass

- A stable release key exists at `~/.config/raypass-release/` (back it up). It still has to be
  stored as the repo secrets RAYPASS_KEYSTORE_B64, RAYPASS_KEY_ALIAS (`raypass-release`) and
  RAYPASS_KEYSTORE_PASS on apv022/raypass (blocked for the agent; APV runs the `gh secret set`
  commands). After the first release with it: uninstall the old Raypass once, then in Sol remove
  Raypass under Settings › Connected apps and connect it again (its signing key changed).

## Housekeeping

- **Delete the old test repos** `apv022/sol-test` and `apv022/solmob-test` (unused; the `test`
  remote is gone). The agent's token lacks `delete_repo`; APV runs
  `gh auth refresh -h github.com -s delete_repo`, then
  `gh repo delete apv022/sol-test --yes && gh repo delete apv022/solmob-test --yes`.

## How a release is made (as done for beta.6)

1. `main` green on CI (Linux, macOS, and the Windows WSL2 job). Add a `## v0.2.0-beta.N (beta)` section to CHANGELOG.md.
2. Desktop binaries, tor embedded, for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64:
   `GOOS=.. GOARCH=.. CGO_ENABLED=0 go build -trimpath -tags bundled -ldflags "-X github.com/apv022/sol/internal/daemon.Version=v0.2.0-beta.N" -o sol-<os>-<arch> ./cmd/sol`
   (the tor folders are in internal/runtime/bin; `scripts/fetch-tor.sh` refetches them).
   Windows: `SOL_VERSION=v0.2.0-beta.N sh scripts/build-windows.sh sol-windows-amd64.exe` (the
   launcher with the linux/amd64 sol and the pinned Alpine inside; design/WINDOWS.md).
3. Android: `SOL_KEYSTORE=~/.config/sol-release/sol-release.p12 SOL_KEY_ALIAS=sol-release
   SOL_KEYSTORE_PASS="$(cat ~/.config/sol-release/keystore.pass)" SOL_VERSION=0.2.0-beta.N
   RELEASE=1 android/build.sh` gives `android/build/sol-release.apk`, published as
   `sol-android-arm64.apk`. Check the signer is unchanged (phones only update in place with the
   same key): `PATH=~/sol-mobile/.toolchain/jdk/bin:$PATH
   ~/sol-mobile/.toolchain/sdk/build-tools/35.0.0/apksigner verify --print-certs <apk>`; the
   certificate SHA-256 is `94c19905dcdafc2da652e5b54785b0d9d94bc7a472a032a833973b8db5aa9602`.
4. `sha256sum sol-* > SHA256SUMS`; tag `v0.2.0-beta.N` (annotated) on `main` and push it;
   `gh release create` on apv022/sol with the binaries, the APK and SHA256SUMS (notes: install
   lines, then the changelog section).
5. apv022/sol-mobile is generated from `android/`: `git subtree split --prefix=android`, push
   fast-forward only to its `main` (nothing to push if `android/` did not change; last pushed at
   65080db), then `gh release create v0.2.0-beta.N -R apv022/sol-mobile --target main` with the
   same APK and its SHA256SUMS. Both repos use the same version number.
6. Download the published assets back and check them with `sha256sum -c`.

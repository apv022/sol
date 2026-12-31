# TASKS.md

## Android documentation sync

- [x] Rejoin the Android subtree and merge the original sol-mobile README and phone tour commit. Verified that the Android split matches sol-mobile main at 28ecc97746a573eab34ddbff4190c9b77eeb9578.

## Sol Nostr
- [x] Register the personal Nostr reader in Apps alongside other builtins. Preserve external registrations and removal markers. Keep relay operation in Console, with no automatic subscription or publication.
- [ ] Check a physical Android device and an installed compatible signer after distribution.

## Home review branch

- [x] Bundle four original Home wallpapers, start new profiles on Solstice and preserve uploaded pictures and legacy defaults. Test both orientations, offline selection, upgrades and CLI settings.

- [x] Keep the full Home picture and glass layout. Open the existing picture picker, profile and storage settings directly. Offer independent font and spacing choices without changing the selected photo or accent. Check upgrades with disposable profiles and narrow screens.

- [x] Find real actions and paired app locations in Settings. Focus the destination without triggering it, restore the last result on Back and distinguish Sol Home pins from Android launcher placement. Explain empty, unavailable and denied host directories without revealing hidden apps.

## Sol Console branch

- [x] Put Console in the sidebar and phone tabs. Consolidate service management, routes and app nodes, preserve old links and verify [terminal equivalents](design/CONSOLE_CLI.md) in paired disposable profiles.

- [x] Separate Private Share, Host and Publish in Console. Manage multiple scoped HTTP routes per registered service. Reuse the contact-only HTTPS edge and add local Tor v3 and i2pd router handoffs, private route credentials, limits and revocation. See [operations](design/CONSOLE.md).
- [x] Offer optional [SDK node hooks](design/CONSOLE_NODES.md) and owner-only controls alongside independent HTTP services. Exercise a disposable application across an upgrade and verify no implicit route.
- [x] Record the [interoperability decision](design/CONSOLE_DECISIONS.md) and exercise an approved Nostr event only in an isolated signer and relay fixture.
- [x] Add opt-in [relay routes](design/CONSOLE_RELAYS.md). Check both grants, signed NIP-01 round trips, NIP-11, NIP-42, private Tor circuits, credential failures, lifecycle and revocation. Keep HTTP modes unchanged.
- [ ] Before live use verify router isolation, key recovery and end-to-end client access in an owner-approved Tor and I2P environment. No external deployment in this branch.
- [ ] Ares and RayTube need separate app-side adapters and lifecycle tests. Managed backups and enforced app storage/bandwidth budgets remain outside this HTTP implementation.

## Stream rejection

- [x] Preserve ErrReset when a peer rejects a stream between the window reservation and queued write. Reproduce this order directly and repeat the live stream-limit check without weakening it.

## Native app publishing and updates

- [x] Provide signed SDK package publication, verified first install and source-bound desktop updates, Android connection and installer checks, paired-host offer review and explicit direct-to-channel adoption. See [publisher setup](design/APP_PUBLISH.md) and [migration](design/API.md#moving-a-direct-installation-onto-a-followed-publisher).
- [ ] Gitbox operator must verify data compatibility and authorize the first official signed git offer. Keep public ingress off for a real installation until upgrade, access and rollback have been verified.

## Public Gateway

- [ ] Verify the hostname rotation hint and [rollback drill](design/PUBLIC_GATEWAY.md#rehearse-a-hostname-change-before-google-cloud-cutover) on a Linux release runner. The loopback CLI drill passed with the TCP app API and in-process apps. Unix socket creation was denied on the review host, blocking the stock daemon and full checks. Repeat the complete paired browser lifecycle before release.

- [x] Add paired, service-scoped origin grants and Linux HTTPS routes with local CLI and Settings management. Exercise separate home, gateway and visitor networks, Git clone and authenticated push, renewal, restart and revocation. Provider DNS and public CA validation remain operator steps. See [operations](design/PUBLIC_GATEWAY.md).

## Notes proportions

- [x] Pin Notes 19d0f21 for a compact phone header and idle recorder. Checked both themes, enlarged text and editor focus with a reduced viewport. Recording behavior stays unchanged.

## Home shortcuts and navigation

- [x] Extend Android Home, Apps, and the tab surface through system bars with one inset per edge. Keep old hosted controls safe and document CSS opt-in for paired pages.

- [x] Confirm the synthetic Android shortcut using the clickable Launcher3 placement button and verify the one-shot callback and saved host.

- [x] Display one local Android package with separate grant controls. Use signer-checked package artwork and authenticated per-host icons for shortcuts, confirm Android placement through the launcher, and keep Sol Home pins independent.

- [x] Search registered apps and settings, pin an exact device to Sol Home, and offer the Android launcher action from the live registration. Keep signed installs and access changes separate. Exercise two manual installations with no followed channels and one host offline.
- [x] Combine the Android menu and desktop directory. Keep connected Android packages available without a running web process, and cover native launch and both pin destinations.

## Minimize sensitive audit metadata

- [x] Classify action audit metadata from the manifest, minimize legacy audit responses and local Inbox records, preserve signed feeds, and cover sensitive and ordinary calls with disposable regression fixtures.

## Android Sol mark

- [x] Match the launcher and notification geometry to the Home favicon. Check the installed launcher drawable during the disposable Android upgrade.

## Files sorting

- [x] Bundle Files c7859b493290 alongside Photos 02a7b8c38bd5. Folders and search remember the browser’s name, modified date or size order without writing to the drive.

## Screenshot dates and live Photos

- [x] Preserve Android screenshot wall time when MediaStore and EXIF have no capture. Repair recognized backed-up screenshots from selected albums by hash without rewriting files. Notify Photos of owner tree changes without exposing Files entries. Reject unauthorized Files subscriptions before opening a stream.

## Ares updates from the phone's Settings (2026-12-23, shipped in v0.3.32)

APV: Ares updated on the desktop but not from Sol on the Pixel. Ares's Android app connects as `ares-mobile`, Sol's pinned
releases know `ares`, and Settings left out what it did not know without a word. On a phone that only plays its own music,
Ares never connects, so it was missing there too. Reproduced in `TestAresAndroidUpdate` before the fix.

- [x] A pinned app is found by its Android package, not by the id it connects under, and its row, offer and receipt use the
  release's name (`ares`). Nothing to reconnect. `updateTargets` and `androidTargets` in `internal/daemon/latest.go`.
- [x] Ares is also offered when it is not connected, only if its APK has the certificate in `androidCert` (read from the
  published 0.1.45; 0.1.40 and 0.1.41 have the same). `KNOWN` in `UpdateInstaller.java` makes the shell look for it.
- [x] Unchanged: the publisher's key, the package, the signer the app connected with, the APK's hash, version code and signer.
- [x] The emulator drill (`android/test/upgrade/run`, on `validation/android-*` and before every release) now also updates a
  stand-in for Ares through Android's own confirmation.
- [x] Released in v0.3.32 on APV's yes. The published arm64 build offers and downloads the real Ares 0.1.45, connected or not,
  and 0.3.31 is offered 0.3.32. The phone needs the new Sol before it lists Ares.
- [ ] Try it on APV's Pixel with the real Ares.
- [ ] Not from this change: `TestMaxPeerStreams` in `internal/mux` fails now and then, on main too. A write just after the
  peer's reset arrives says "use of closed network connection" instead of `ErrReset`. A re-run of the failed job passes.

## Security pass (2026-12-23, shipped in v0.3.31)

Written so that anyone can carry on from here. What changed is described where it belongs:
design/API.md, design/PROTOCOL.md, design/CHANNELS.md, android/README.md. SolCrypt's half
shipped in its v0.3.6. The update from 0.3.30 was tried on Linux with the published files.

- [x] Approvals: a dry run, an answer that holds a secret, an action on behalf of another app, and an agent's changes to
  people, devices and routes all go through the person. Secrets are masked whatever case their name has.
- [x] Peers: addresses, sizes, streams and windows that another device sends are checked and bounded.
- [x] A removed contact's shares, certificate and addresses are forgotten on every device.
- [x] App updates that ask for more access wait in the Inbox (one updated by hand in Settings goes ahead with a notice).
- [x] Android: `PagePolicy.java` says what each page may ask of the shell; join links are filled in and wait for a tap.
- [x] Wi-Fi Direct's advertisement has a new format (version 2). **Two phones link over Wi-Fi Direct only when both have
  it**; every other route works between old and new versions.
- [ ] Try on a physical phone: a join link, sharing a file to Sol, opening an app from a notice, removing Sol while its
  VPN is on, and a Wi-Fi Direct link between two updated phones.
- [ ] Next protocol version: put the ids inside the encrypted part of the handshake.
- [ ] Give each parallel test its own port: `fixedAddr` in `internal/e2e/offload_kill_test.go` picks at random, and two tests
  once met on one ("address already in use"). A re-run of the failed job passes.
- [ ] DNS over TCP on an Android exit, for answers too large for UDP (a plain bug).

Also tried: 0.3.28 and 0.3.30 with this branch, both ways (pairing, files, a contact, a restart), and Ares, Raychat, Gitbox,
Raygent and SolCrypt running on it.

Checks: `make check`, `go test -race ./internal/e2e`, `bash android/test/run.sh`, `scripts/bundle-browser.sh`, and the UI suites
in a browser. The APK builds and upgrades on an emulator when `HEAD` is pushed to `validation/android-<name>`.

## Offloading to another device
- [x] Free this device's copy of files only after a chosen device read its own back, compared the hash and promised to keep it. Daemon, SDK (`sol.OffloadFiles` and friends), Files actions and UI. Specs: design/API.md §4 and §6, design/PROTOCOL.md §Offloading blobs, design/apps/FILES.md "Offload".
- [x] Test on real daemons: killed at every step and at random, a disk that fills up mid-copy, slow and stalled links, damaged copies, an older Sol and going back to one, two devices offloading to each other, three at random.
- [x] A device or Sol that stops in the middle is away, not a refusal: the job goes on when it is back.
- [x] Let a drill build update an app that is not pinned yet, and try Ares's whole update (check, offer, download, install, roll back, refused fakes) with a throwaway key on Linux and through the Android receipt.
- [x] Files never takes a tree it could not read in full for deletions: a start cut short (Sol stopping, or not answering) left the folder empty until the next start. Older than offloading; found by its random stop test.
- [x] Use Solnet's network stack for WireGuard paths too: a late packet could crash Sol while the tunnel closed.
- [x] Cancel means what it says: nothing more is freed once it is answered, and the job never calls a file kept whose copy is gone. Cancelled at every step, at random and before a power cut.
- [x] Trust Ares's own channel key (made by APV, public fingerprint in `internal/daemon/latest.go`), so Settings, `sol update` and the phone offer its signed releases.
- [x] Warn before removing a device that keeps files offloaded from this one, with the number of files.
- [ ] Warn on the device that keeps the files too, before Sol is removed from it (its copies move aside with the old identity, nothing is deleted).
- [ ] Let a device that others rely on hand its promises to a third one.
- [ ] Try the approval screen for an app's folders and offloading from a phone on a physical Pixel.

### Handoff, 2026-12-22 (nothing is half done; everything is on main)

**Shipped in v0.3.29** (`4973a27`, bundles sol-files `690f054`; SDK: `go get github.com/apv022/sol@v0.3.29`):
offloading with its check (list above); Files no longer empties a synced folder when Sol stops while it is
starting; no crash from a late packet while a WireGuard path closes; a warning before removing a device that
keeps offloaded files; updates know Ares's Android package. The first two of those fixes are for faults that
0.3.28 has too.

**Where it is**
- Daemon: `internal/blob/holds.go` (promises and records on disk), `internal/blobnet/offload.go` (ask, check, free,
  bring back, release), `internal/appapi/offload.go` (the calls), `internal/daemon/offload.go`.
- SDK: `sdk/go/sol/offload.go`; the fake is `sdk/go/sol/memsol/offload.go`.
- Files, in the sol-files repo: `offload.go` (jobs, cancel, what leaves the folder), `ui/offload.js`, and `whole()` in
  `model.go`, which keeps a tree that was not read in full from counting as deletions.
- Rules worth keeping: a copy goes only after the other device re-read and promised; what is meant to be gone is on
  disk before the file is; no new app scope (an older Sol skips an app whose manifest names a scope it does not know).

**How it is tested**
- `go test -race -run Offload ./internal/e2e` (real daemons; `offload_kill_test.go` runs them as processes and kills
  them at every step and at random). Unit: `internal/blob/holds_test.go`, `sdk/go/sol/offload_test.go`.
- sol-files: `offload_test.go`, `cancel_test.go` (cancel at every step), `start_test.go` (stop at every step of a start).
- Ares's update: `TestAresAndroidUpdate` in `internal/daemon/latest_test.go`; `cmd/sol/bulk_update_test.go` on Linux.
- By hand for 0.3.29, not in the repo: upgrade of two syncing devices from the released 0.3.28 with every file kept, a
  full disk, an older Sol on the other side, real Ares bundles updated from Settings with a throwaway key.
- Push `HEAD:refs/heads/validation/android-<sha>` to build the APK and upgrade it on an emulator without releasing.
  Seven WireGuard/STUN tests in `internal/transport` fail on a machine with only loopback; they pass on GitHub.

**Known limits**
- The promise is between devices: resetting or losing the device that keeps offloaded files loses them if no other
  device has a copy. Phones do not keep files for others. The other device needs 0.3.29 or later.
- Not tried on a physical phone or on APV's own devices.
- 0.3.28 and older could publish the emptied folder as deleted. Those files are in Files' Trash, 30 days by default.

**Ares's updates.** Pinned in `publisher` in `internal/daemon/latest.go`; `cmd/sol/bulk_update_test.go` covers it. APV holds
the private key, which is the secret `ARES_CHANNEL_KEY_B64` in the Ares repo; never commit it or pin a test key. Ares's
`android-release.yml` signs `sol-channel.bin` from 0.1.41 on. A release without that file is not offered. Check with
`sol update --app ares --check`. The list in `sdk/go/cliupdate/update.go` is only for `sol update` and `raygent update`.

**Releasing:** a push to main publishes a signed release, except when only docs, `TASKS.md` or tests changed
(`paths-ignore` in `.github/workflows/latest.yml`). It waits for that push's CI. When the macOS job is cancelled for lack
of a runner, re-run the failed jobs. To change Files: push sol-files, then `go get github.com/apv022/sol-files@<sha>` here.

## App icons, Dec 22 (APV: "use the actual apps icon", "for the ones that are bundled in, they just use black or white")

**Shipped in v0.3.30** (`473e258`), with Ares's update key and the Solnet crash fix below. Checked with the published
Linux build: `sol update` from 0.3.29, `sol restart`, every file kept, icons shown. Until Ares publishes its first signed
release (0.1.41), its row in Settings says "release record unavailable (HTTP 404)". Ares's workflow should pin `473e258`.

- [x] Sidebars (Home's and the Sol group inside each app), the grid, the menu and the phone's sheet show an installed app's own icon: the image app.json names, else the one its page declares. Raygent, Raychat, SolCrypt, Ares, Gitbox and RayCut all had one that Sol ignored. `internal/apphost/appicon.go`.
- [x] The same for apps on my other devices, asked over the path that opens the app, so an older Sol there is fine. Kept in `<dir>/app-icons/` for when that device is away. `internal/daemon/app_icons.go`.
- [x] Bundled apps: a white glyph in dark mode, a black one on a lighter tile in light mode, never the accent. `--dark` in `ui/kit/tokens.css` is the switch; an always dark theme sets it.
- [x] A connection reset before Solnet accepted it crashed all of Sol (`TestAcceptReset`); CI hit it once and it was there before 0.3.29.
- [ ] Update Ares from the phone's Settings once 0.1.41 is out: the Android half has only its automated test. Look at the icons on APV's own devices and a phone. Installed launchers and notifications still draw a plain square for an app that has only an SVG (`ownIcon` in `internal/apphost/pwa.go`).

## Nostr: finding people and apps you are not paired with (proposal, not started)

**Asked for by APV, 2026-12-22, on a call:** "the peer based like connections, right? They should
be on Nostra relays" and "Make Soul like Nostra native", with the architecture left to us. (Speech
to text: Nostra is Nostr, Soul is Sol, Aries is Ares.) This section is a plan. Nothing is built, the
choices marked **APV** are not made, and it doesn't authorise a build. The first step is a spec.

**Short answer: both, split in one place.** Sol owns the one relay client, the keys, the permission
and the privacy rules. Each app owns what its records say and checks them itself. Relays carry a
small signed "here is how to reach me" and nothing else. Music, files, chats and calls stay on
Sol's own connections and on Tor onions.

### What it adds, and what it must not touch

Devices and contacts already find each other without a relay: bundles, introductions through your
own devices, LAN beacons and Tor. That stays as it is and never depends on Nostr. The gap is
**strangers**: an artist you haven't paired with, a seller, someone who wants to write to you first.

- **Off until used.** With no app allowed to use it, Sol opens no relay connection. Every relay
  being down or blocked must change nothing for pairing, contacts, sync, sharing or updates.
- **Never on a relay:** person and device IDs, device lists, bundles, contacts, petnames, folder or
  file names, LAN, WireGuard or public IP addresses, a device's own onion, pair links and invites (an
  invite is a secret), and any app data the person didn't choose to publish.
- `design/VISION.md` says "No global directory of people. You find people through people." Records
  here are for a public role somebody chose to publish (an artist, a shop, a request address), not
  for people in general. The spec has to say so there, or drop the idea.
- The README's "No servers" and "Strangers get nothing" need one honest sentence each once this
  exists: relays are other people's servers, and a published onion answers strangers on purpose.

### The record

A Nostr event is only the envelope. Its content is a small app record signed by the **app's own
key**, and only that signature is trusted:

- `app`, `type`, `v`; the publisher's app key; a sequence number; not-before and expiry times
- where to go: one or more onion addresses made for this purpose, or a mirror
- optionally the hash and size of a larger document to fetch from there
- the app signature over all of it, under its own domain string

Proposed envelope: an addressable event of kind 30078 (NIP-78, app data), whose `d` tag Sol sets to
`io.solarae.sol/<app id>/<name>`, plus an `expiration` tag (NIP-40). An app can't choose another
app's prefix. The spec decides between this and a kind of our own.

Why this shape:

- **Rotation becomes simple.** The Nostr key only posts; it isn't the identity. The app's signed
  document names the current Nostr public key, so a lost key is replaced by signing a new document.
- **Relays can lie by omission, not by content.** They can hide, delay or replay a record. The
  sequence number and signed expiry catch replays; asking several relays catches some hiding.
  NIP-40 lets a relay keep an expired event, so the reader checks the signed expiry itself.
- **It fits.** Sol's own identity records don't: one ML-DSA-87 signature is 4.6 KB, and relays set
  their own message limits. Aim for under 2 KB, and never publish a Sol bundle.

### Who does what

| | Sol | The app (Ares first, then Raychat, the marketplace, RayTube) |
|---|---|---|
| Relays | the list, connections, back-off, limits, over Tor | none: no relay client of its own |
| Nostr key | makes, stores, signs with, rotates; the app never sees it | names the public key in its own signed document |
| Record | checks size, prefix, expiry and the Nostr signature | builds it, signs it with its own key, verifies what comes back |
| Reaching the publisher | the public onion (`sol.onions.host`, exists today) and Tor | its own read-only listener behind that onion |
| Spam and blocking | rate limits, duplicate removal, a per-app block list of keys | what a request means, who may make one, what the person sees |

Sketch of the API, to be settled in `design/API.md` first (rule 2): publish a record, withdraw it,
look one up by publisher, and watch a set of publishers through the events stream, each also a
`sol do` action. `memsol` gets a fake relay, so apps test without a network.

**Permission.** The manifest names the record types an app wants to publish and to read, for example
`"nostr": {"publish": ["artist"], "read": ["artist"]}`. The person sees them in plain words, and
publishing the first record of a type is approved like `sol.onions.host` is. Sol refuses any other
type. Don't add a new value to `scopes` without a plan: an older Sol skips an app whose manifest
names a scope it doesn't know (see `internal/appapi/offload.go`).

**Which device publishes.** An addressable event is one slot per key, so two devices posting at once
overwrite each other. One device publishes, normally the Anchor that serves the content, and the
others send it their changes. A phone only looks things up; it holds no relay connection open.

### Keys

- Nostr signs with Schnorr over secp256k1 (NIP-01). Sol's identity doesn't use it, and Go's standard
  library doesn't have it. A NIST-curve or Ed25519 key won't do.
- One random key per app and public role. **Not derived from the 24 words, the person key or a device
  key**, and never shown beside a Sol identity unless the person links them on purpose.
- Kept 0600 by the daemon, never logged and never handed to an app or its UI. Copy it to the
  person's other admin devices only over the existing private sync, so losing one device doesn't
  lose the role. The words don't bring it back: that needs an explicit export, or a rotation.
- Rotate: make a new key, publish under it, have the app sign a document naming it, then ask relays
  to drop the old record. Relays may ignore deletion (NIP-09), so expiry is the real limit.
- Using somebody's existing Nostr account is a different thing (signing posts as them). Leave it out.

### Privacy, stated plainly

Relays are reached over Tor by default, with separate Tor circuits per app and per role. Tor hides
the IP address. A relay still sees which key posts and when, the record itself, which records are
asked for, and which lookups arrive on one connection. It can keep all of that for good.

- Look up with no key at all. If a relay demands sign-in (NIP-42), use a throwaway key or skip it.
- Asking for one artist tells that relay somebody wants that artist. Batching and spreading lookups
  over relays helps a little; don't claim it hides them.
- Several roles posting at the same second from one circuit look like one person. Spread them out.
- Published means public. Withdrawing asks relays to forget; it doesn't make them.
- NIP-44 encryption has no forward secrecy and no post-quantum security (its own text says so), and
  Sol's sessions have the latter. So don't send private messages through relays, encrypted or not.

### How it connects to what is already open here

- **Ares, artists you don't know** ("Peer-to-peer Spotify alternative" below). Ares already has most
  of it: Ed25519-signed catalogs with a sequence number, endpoints and mirrors, follows by artist key,
  signed withdrawals, optional indexes, and a read-only listener on an onion from Sol. The new part is
  small: publish "artist key, catalog hash, sequence, onions", so a follow survives a moved address
  and a new artist can be found without a configured index. Only artists who publish are listed.
  Never what somebody listens to, saves, likes or gets through yt-dlp.
- **Raychat, a request without a contact** ("Open design question: Sol identity" below). The record
  is a request address: an onion used for nothing else. The request goes straight to it over Tor, not
  through a relay, and waits in a separate list. Accepting it answers with an ordinary **anonymous
  invite** on that same connection (PROTOCOL.md, Anonymous contacts), so the two become anonymous
  contacts and see no address of each other. Both must be online; see the questions.
- **Marketplace.** A listing is a record plus a page on the seller's onion. Precise location, buyer
  messages and payment never go in one. That section ties reputation to "persistent Sol identities";
  it should be a seller key instead, for the same reason as above.
- **App channels** already have signed records and onions. Leave them alone.

### Steps, in order. Each one ships alone and leaves main green

1. [ ] **Spec.** `design/NOSTR.md`, the API.md and ADMIN.md parts, a threat model, the exact record
   bytes, and the VISION and README wording. APV answers the questions below. *Test:* signed example
   records, good and bad, checked in as fixtures.
2. [ ] **The signature.** BIP-340 sign and verify behind one small internal package. *Tests:* the
   official BIP-340 vectors including the failing ones, event IDs from NIP-01, malformed keys and
   signatures, fuzzing, `-race`.
3. [ ] **Relay client with a fake relay.** WebSocket (RFC 6455, client side only) and the NIP-01
   messages; no UI and nothing that uses it. *Tests:* a relay that drops, stalls, floods, repeats,
   reorders, sends oversized or invalid frames, or never ends its list; back-off without busy loops;
   everything bounded; no goroutine left after stop; Sol unchanged with every relay down.
4. [ ] **Tor and keys.** Relay connections through Sol's Tor, a circuit per role, key storage, sync to
   my devices, export and rotation. *Tests:* no direct connection and no DNS lookup when Tor is off or
   failing (it stops, it never falls back); circuits differ; file modes; a log and event scan for key
   material; a restart and a kill during rotation leave exactly one working key.
5. [ ] **API, permission and SDK.** Actions, manifest field, approval, limits, `memsol`, Settings page
   with relays, what is published right now, and Withdraw. *Tests:* another app's prefix, an unlisted
   type and an unapproved publish are refused; an older Sol still runs the app; removing an app
   withdraws its records; a byte-level check that nothing from the "never on a relay" list is sent.
6. [ ] **Ares: publish and look up artists**, in the Ares repo on a released SDK. *Tests:* two
   strangers' Sols with a local relay: publish, find, play over the onion, move the onion, still
   follow; replayed, expired, forged and withdrawn records refused; relay off, playback continues.
7. [ ] **Raychat requests.** Needs the open design question settled. *Tests:* accept, decline, block,
   a flood of requests, and neither side learning an address, device list or Sol identity early.
8. [ ] **Marketplace listings**, when that app is ready for them.

Try steps 6 to 8 on real public relays only with throwaway roles, and only after APV says yes:
what is posted there can't be taken back.

### Questions

1. **APV: the crypto dependency.** Rule 3 in AGENTS.md allows no third-party Go packages, and signing
   needs one or our own. Suggested: vendor a reviewed BIP-340 implementation (btcec's `schnorr`
   package and the secp256k1 code under it are the ones to look at first; check licence and version)
   as a written exception. Our own version is hard to make safe against timing leaks.
2. **APV: which relays.** Suggested: ship an empty list plus a few suggestions to tick, as Ares does
   with indexes, and allow your own relay on your own Anchor. A filled-in default is easier, and makes
   those relays see every Sol user who publishes.
3. **APV: how native.** Suggested: no switch to find. It is off until you approve an app's first
   public record, and that approval turns it on for that app.
4. **Requests while the other side is offline.** Leave it out at first and say "not online". Later:
   an Anchor that is always on, rather than messages parked on a relay.
5. **Spam.** Is a proof-of-work tag (NIP-13) worth it for requests, or do limits, a separate list and
   blocking do? Decide with Raychat, not before.
6. **Finding by name.** Relays may offer search, but names aren't unique and anyone can claim one.
   Start with links and keys. Ares search by name stays with its music index and signed catalogs.
7. **Tor details to check before the spec promises them.** `internal/transport/tor.go` only dials
   onions today and sends no SOCKS login, so a circuit per role needs both the login and a check that
   Tor keeps those streams apart. Most relays are ordinary web addresses, reached through Tor exits,
   and some block those. Prefer relays that offer an onion.

## Signed update after 0.3.26
- [x] Keep the daemon alive to flush the successful self-update response when the detached restart worker wins the race. Test normal and worker-first ordering with corrupt downloads, continuity and peer reconnection.

## Routing after 0.3.26
- [x] Verify Android system DNS questions in the tunnel, the upstream question sequence through failure and recovery, worker loss and restoration of the original default, routes and DNS.
- [x] Handle default-drop ip/ip6 filter FORWARD chains while preserving existing denies. Check iptables-nft management, crash recovery, explicit Off and host policy restoration in disposable guests.
- [x] Distinguish tagged host rules from live Anchor counters in the read-only network diagnostic.
- [x] Delegate public DNS in private routing to the current Android network on API 29+. Exercise the Android exit adapter, dual-stack transit, .sol isolation and blocked DNS when the tunnel goes away.
- [x] Share the production VPN builder with a disposable Android DNS control and dual-stack capture fixture. See design/ROUTING_CANDIDATE.md for the upstream comparison and physical checklist.

## Linux system networking after 0.3.25
- [x] Prevent a slow reverse lookup blocking unrelated pipelined TCP DNS queries. The paired desktop recovered after cable loss. With a stalled PTR the same TCP stream resolved fresh A and AAAA in 60 ms. The uplink capture showed no direct probes and both Off snapshots matched.
- [x] Embed the exact network package and redistribution terms in the Linux release. Provide an explicit administrator install, update, rollback and removal for one owner. Keep the user daemon unprivileged.
- [x] Test both roles and startup failure in paired disposable guests. Compare nftables forward, DNS, NAT and reply counters with and without a later default-drop chain. See scripts/exitlab/README.md.
- [ ] Confirm the actual Pixel failure with paired Android and before/after Anchor forwarding evidence. A synthetic filter reproduced the symptom on Linux. No physical cause has been established.
- [ ] Separate Home report on 0.3.25, solarae resolves home.sol to its private address and serves the HTTP recovery page, but port 443 refuses connections before TLS. Check the existing daemon directory for the operator-provided pair described in design/SOLNET.md and startup warnings. Keep localhost recovery and browser trust policy intact.

## Private DNS after 0.3.24
- [x] Reject ordinary upstream files and unknown resolvers without a sudo loop. Keep Open without DNS available for registered sites. Check the isolated localhost origin with Firefox.
- [x] Verify a pinned regular file backed by the NetworkManager dnsmasq plugin and an existing local zone. Leave the resolver and uplink untouched. Test mixed DNS, scope loss and rollback alongside the resolved stub in scripts/exitlab/dns-backends.
- [x] Approved and published separately as 0.3.25 at 936aa26. Verified the signed releases and assets.

## Beta verification
- [x] Pin Photos 16a020f for the continuous gallery and adjacent viewer. Verify the module checksums.
- [x] On paired Linux guests verify signed-in Devices as an ordinary user after package replacement, automatic reconnect, announced LAN access, blocked egress on loss and clean Off.
- [ ] On Pixel test paired VPN consent, LAN access, Wi-Fi to mobile handoff, loss, recovery and Off. Check Photos WebView scrolling, swipe, Back, dates and video. The Android upgrade drill does not test these paths.

## Local browser origins
- [x] Start Home on a neutral canvas and use the selected theme instead of the independent wallpaper catalog, so a cold browser origin does not display the default sky on the way to a custom image.
- [x] During the deliberate Gitbox disconnect, retry only an unavailable discovery read within the existing deadline. Keep the exact download count, health and rollback assertions.
- [x] Exercise installed Gitbox and independent HTTP registrations on isolated HTTPS origins. Use distinct artifact bytes in the mirror test and wait for a replacement session after disconnect.
- [ ] Verify registered service and native launcher origins, cookie isolation, alias retirement and direct-port and hashed fallbacks on the release candidate.
- [ ] Secure Home uses an explicit TLS pair, original host socket, distinct sessions and a credential-free browser check. Verify fallback, lifecycle, browser and platform release gates before publication.

- [x] Subscribe Devices to solnet_exit so the displayed Anchor state follows loss and recovery without a manual status check.
## Validation follow-up
- [x] Publish Windows launcher requests by same-volume rename after close so the first watcher event can claim Stop. Retain the 30-second timeout and hosted WSL check.
- [x] Bind each Anchor DNS relay on the assigned tunnel address and stable unprivileged port 21327. Reuse port 61000 before and after restart in the guest to exercise surviving NAT mappings.
- [x] Check Android VPN events on the Linux handoff implementation and require no VPN state on other platforms. Read Android guard state from the descriptor and reconcile after late consent.
- [x] Resolve the hosted Linux DNS TCP teardown race. The MIT packet adapter reads the existing gVisor queue directly. Keep the pinned WireGuard transport and gVisor revision. Run repeated race checks and rerun hosted validation.

## Internet via Anchor
- [x] Reopen the local Devices event stream after VPN route changes or terminal socket failure. Reload a fresh snapshot and never revive a signed-out or retired subscription.
- [x] Remove the stale Devices action snapshot that hid later live status after link loss. Keep approval guidance separate from transport failures and show reconnect and Off instructions.
- [x] Include optional Linux network service archives in the signed checksum inventory. Check architectures, unit contents and version. No installation or automatic enablement.
- [x] Distinguish NetworkManager denial in a background service from an inactive user login. Verify operator-selected resolved-client coexistence, a legacy sol0 conflict and service restart in the desktop guest.
- [x] Save the managed Linux recovery fixture in scripts/exitlab. Separate restarts and the switch exposed transient interruptions. The corrected combined run passed 40 checks including DNS over UDP and TCP, no direct or private DNS leak observed, automatic recovery, revocation and exact Off. This uses a shared kernel and a synthetic login.
- [ ] Check a real desktop login against an independent networkd Anchor with DHCP, RA, competing routes and same-LAN and remote uplinks. Verify Android consent, denial, traffic, network changes, recovery and revocation on an accelerated AVD.
- [ ] Gate the dedicated systemd service on root-only descriptor handoff, crash recovery and exact Off, including a NetworkManager desktop and networkd Anchor. Keep the main binary unprivileged. Verify package update and rollback before enabling distribution.
- [ ] Next patch candidate. Verify CLI-only Anchor offers and exact device revocation, paused legacy subnet policies, single route choice on Android and desktop, temporary setup and networkd rollback on an isolated guest.
- [x] Integrate the controller, WireGuard transport and per-client subnet grants from dotpass. Keep the private foreground helper separate. No new system privileges at install.
- [x] Require local routing consent, current signed Anchor role and an explicit grant. Android Devices confirms changes natively. Keep the existing admin HTTP checks.
- [x] Capture the Linux switch boundary, hold the Anchor through the first handover probes and observe recovery independently. Reject missing results, failed assertions and competing routes.
- [ ] Physical carrier handover, always-on lockdown and real-device testing remain outside the Dev emulator scope.

## Android Photos
- [x] Keep existing receipts, select multiple albums and offer all accessible media with separate consent. Save new originals directly under Photos with capture time or Undated and the full content hash. Require Photos backup format 2 before importing.
- [x] Pin Photos b990286: newest-first timeline by normalized capture time in local date groups, verified file-name dates or Undated, All, Camera, Screenshots and Videos filters, video posters from on-device bytes and on-tap streaming with offline and unsupported-format messages. No shell, backup or storage change.
- [ ] Check on a physical Pixel and an Android emulator. Only a Chromium stand-in with a SolAndroid stub ran: evening screenshots under the right day, a cached clip with poster and duration, an uncached clip on tap with the other device on and off, an HEVC or other undecodable clip offering Open original, and a Files listing that stays unchanged.

## Exact-source release CI
- [x] Signed Latest requires the main push run of ci.yml on the same SHA, including both platform builds, race, WSL2 and govulncheck. Wait for pending checks. Fail on missing, skipped or unsuccessful checks, changed main, or a superseded attempt. Recheck before signing, staging and promotion.
- [x] Retain serialized releases, owner-only release trigger, fresh source proof, cross-vet, Java, browser, packaging, signing and provenance checks. Include the disposable upgrade workflow before release. A pin commit needs its own main push CI. A token push that triggers no CI cannot qualify. Rerun all jobs if only a subset was retried.
- [ ] Verify both hosted workflows and the signed pair on the actual promoted SHA. Local fixtures cannot establish these results.

## Joining computer storage
- [x] Require a Files choice in computer setup and save it before pairing. CLI users can select `sol init --join --files-mode open` or `keep`. Omission on the CLI preserves existing automation. The pinned app calls its on-demand storage profile "android" in files.status even on a computer. This profile preserves Notes and explicit keep overrides.
- [x] Two synthetic peers without an Anchor tested both choices, new names after restart, only the opened file fetched, retained cache and offline behavior. No changes to Tasks or Calendar.

## Solnet on changing networks
- [ ] Test the user-owned volatile NetworkManager profile, DNS changes, prior sol0 conflicts and Off independently of the exit. Gate the native exit on marked-peer, DNS and persistent kill switch guarantees.
- [x] Adapt dotpass e56062c private routing and TCP DNS to the current main. Keep WireGuard, the fixed foreground helper and resolvectl. Vendored dnsmessage handles DNS messages. No new privileged service, D-Bus client, web proxy or exit protocol.
- [x] Disposable Android 34 emulator, Devices screen and real VPN consent. Solnet Off removed routing and On established a fresh interface. Verified local and public lookups, no resolvers on Wi-Fi loss, restored public DNS and explicit VPN Off. No physical phone or cellular handover claim.
- [x] Disposable Linux VM with systemd-resolved, home.sol AAAA on sol0 and route rollback. No host routing changes.


## Retained private app history
- [x] Add reviewed Files tree checkpoints for unambiguous private paths. Verify fresh join, on-demand open, stale review and rejection of removed chains. Keep existing copies when a delayed download crosses a policy change.

- [x] [Local review and checkpoint](design/ADMIN.md#retained-private-collection-history) for private Tasks and Calendar collections on a managing replica with retained data. Keep device removal, signatures and app merge rules in force. Test mixed authors, a fully retired writer, retries, edits, tombstones, recurring exceptions and restart on disposable replicas.
- [ ] Publish matching app revisions before integrating their pins. Require full release CI on that exact set. Confirm recovery separately on disposable native Android and desktop builds. Shared and unsupported collections remain out of scope.

## Conformance and release checks
- [x] Ubuntu bulk update run 50553715849 found a port reuse race. CLI fixtures use the production default listener fallback and exercise a busy default through restarts.
- [x] Main Linux run 50553715768 failed at the live stream assertion. Require Bob to observe each writer before advancing the fixture. Verify exact event hashes, senders and resume ID. Only the initial matching catch-up may precede the live stream.
- [ ] Validate the four reviewed module commits as a single tuple. On a disposable KVM guest verify signed beta handoff and a started Notes service take across background and return. Save retry and prompt cancellation have separate tests.
- [ ] Validate upgrade from a locally signed beta via Android system confirmation on a disposable accelerated runner.

- [x] Validate the exact existing entry on Bob’s wide subscription regardless of share notification order. Still require both feed and person events.
- [x] Require reusable platform CI on the release SHA before signing. App dispatches cannot advance pins. Stage all reviewed app revisions together in a normal Sol commit after validating the tuple.
- [ ] Confirm macOS, Linux and Windows results against the exact SDK and app set.

## Android SDK and installed channels

- [x] [SDK contract](design/API.md#android-client-capabilities) and [three-device checks](design/SDK_CHECKS.md). Scope notification taps to the verified binding, order launcher shortcuts by local pins and authorize microphone and export per local app and operation. Keep legacy bundled declarations only until the apps supply them.
- [x] Validate declared update methods and retain the chosen channel and format. Require matching package, installed signer and verified offer for Android handoff. Keep manual installs unbound and automatic upgrades off on new channel installs.
- [ ] Exercise Android system confirmation, launcher ordering, notice taps, capture, export and revoke on a working disposable Android system. Build and host tests alone cannot confirm OS behavior.
- [ ] After a declared Gitbox build is publicly usable, test migration and retire the exact old manifest exception. Verify publisher-signed offers separately from release provenance.

## Native Apps on paired devices

- [x] Generalized signed hosted updates from a492fb0. TestChannels uses a second manifest, a non-Anchor laptop, one-use approval and a signed mirrored update. TestSolnetSiblingServices checks two services and independent authentication. See the [named decision inventory](design/APP_INVENTORY.md) for scope and remaining integration boundaries.

- [x] [Contract and disposable checklist](design/API.md#hosted-native-uis-and-updates). Baseline b8244b44a92607d483f89603d7fa69b241986638. One native entry per app with explicit location, separate Shared Services, same-person authorization on discovery and open. Keep Raygent's own path, SolCrypt local and Studio excluded.
- [x] Linux test Anchor, paired desktop Chromium launcher, Pixel 5 browser emulation (update and reopen) and Gitbox v0.3.0 release bytes. Synthetic private commit, disposable signed upgrade, concurrent retry with interrupted client, fresh browser status and failed-health rollback. Remote Sol core is read-only. No remote core offer data.
- [ ] Public Gitbox v0.3.0 includes a bundle and provenance. Manual git 0.2.0 has no trusted channel binding. Gitbox needs a followed publisher signing Sol app releases for git with platform hashes and rollback compatibility for each eligible predecessor. Migrate existing manual installations only after verifying backup and restore. Never infer a publisher from an app ID.
- [ ] Verify Android WebView on hardware or an emulator. Java shell checks alone do not establish that flow. Leave Studio, Ares playback and platform-specific controls for separate validation.

## Local installed app updates

- [x] Run `sol update --apps --check` and `sol update --apps` on a disposable Linux Anchor with signed test offers. `TestBulkUpdateAnchor` covers Raygent upgrade, older Raychat, invalid SolCrypt signature, Gitbox without a channel and with a signed channel, removed app, rollback, unfollow, partial failure, restart, retained state and successful current-only exit.
- [x] Keep Ares 0.1.5 and RayTube 0.1.1 standalone commands separate. Attested archives lack a Sol signed channel offer. Skip unmanaged local bundles without that trust path and preserve managed Studio settings. Built-ins ship with Sol.
- [ ] Support managed Studio migration only with a compatible trusted offer and verified preservation of the data path and device allowlist. Verify released builds separately.

## Explicit local CLI updates

- [x] Retrieve Ares build evidence inline from GitHub by SHA-256 when blob storage is inaccessible. Keep the GitHub CLI signature, tag commit, workflow identity and hosted-runner requirements.

- [x] Checked the testing set in apv022/repos repos.md against installers and release workflows. README lists the separate CLI, bundled, managed, APK, library and source paths. Projects outside the testing set such as muhssg have no established Sol publisher contract. Checksums alone do not establish publisher identity.
- [x] Personal Sol and Raygent CLI update tests use build overlays and disposable homes. Check-only, invalid signature, incompatible platform, incomplete bytes, offline response, competing invocations, interruption, rollback copy, stable version ordering and retained config are covered. To include Raygent run `SOL_TEST_RAYGENT=/absolute/path/to/raygent go test -race ./sdk/go/cliupdate` with a Go workspace including both updated checkouts.
- [x] Separate app updates call only the local daemon with the selected offer and no peer argument. Test the CLI against a fixture local admin, and retain the existing signed daemon and restart tests.
- [ ] Track release availability independently. The personal CLI commands need a build containing this source. Verify macOS on hardware. The Ares CLI verified and swapped in the published 0.1.4 Linux binary using inline attestation evidence. That older binary predates the command.


## Terminal setup, site addresses and exit gates

- [x] Desktop Linux now offers `sol network-setup --review`, `sol network-setup --sudo` and an authenticated read-only Devices check. The old graphical helper and repeated resolver prompts are retired. One terminal elevation per setup or repair. No persistent privilege grant. Existing installations with a capability keep their current privileges.
- [x] Isolated Arch userspace, Linux 6.12.117, Python 3.14 and resolved 262.2. Denied sudo left no TUN. With a synthetic test account the command attached sol0, configured ~sol and verified resolved and NSS. Home returned 200 after redirect. This resolver retained settings across restart, so separately removing link settings tested the failed check and repair. Off and node stop removed the interface. No full systemd boot, KDE password exchange or live device test.
- [ ] Physical report on the previous flow included multiple prompts, no clear DNS result, Brave timeout and Firefox lookup failure. Verify on desktop after an actual reboot with regular resolv.conf and initially inactive resolved. Check normal DNS before, during and after Off.
- [ ] A shared site opened via its normal pretty link but did not retain that name. Synthetic Firefox UI checks confirm a portless href and separate fallback. The paired TUN probe sees Sol send a 302 to an isolated localhost origin. The reverse proxy test confirms a later absolute upstream Location is preserved. Keep Home and site address retention open. Do not weaken origin or admin checks.
- [x] In the tagged Linux drill, separate local Anchor enablement from one-use grants and client selection. A real WireGuard tunnel carried dual-stack TCP, UDP and DNS to a fenced observer. Verified resolver restart, refusal, bypass blocks, same-session recovery, host loss, client crash and Off. Drained in-flight handshake probes before closing a WireGuard netstack after a race-enabled shutdown failure.
- [x] Standalone Android 11 AOSP x86_64 emulator, API 30, external network disabled. After VPN consent and relaunch the [single-app test](android/exitlab/README.md) captured both IP families with TCP and UDP on ports 53 and 8088, retained capture on worker fd replacement and closed the descriptor. No paired Android forwarding or OS DNS result is implied.
- [ ] General Internet access stays unavailable. A combined restart did not resume authorization. Reconnection on a changed uplink, scoped OS provisioning, DNS leak tests outside the fixture, reboot persistence and Android lockdown with a real paired tunnel and explicit Off are still gates. See [exit review](design/ANCHOR_EXIT_REVIEW.md).

## Private names in Brave (#8)

- [x] Earlier release provided Devices → Apply .sol DNS after initial setup. Superseded by terminal repair. Check the exact sol0 AAAA answer and NSS lookup. Use the existing authenticated local consent flow to start an inactive resolver. Do not enable it at boot or edit upstream DNS.
- [x] Offer Open without DNS on reachable registered sibling sites through the existing per-site localhost origin. Brave's [Ask mode](https://github.com/brave/brave-core/blob/442e7f3bb2826cd609f1b12ac79c6cfc4f30803e/components/decentralized_dns/content/decentralized_dns_navigation_throttle.cc#L68-L83) defers .sol navigation. Devices explains the optional SNS choice. Sol does not change browser settings.
- [x] Offline QEMU with Arch userspace, Linux 6.12.117, resolved 262.2, real TUN and two disposable Sol nodes. Authenticated repair passed on setup, resolver restart and TUN recreation. Ordinary DNS and HTTP stayed on the fixture upstream. Headless Brave 1.101.66 with SNS Disabled reached a shared HTTP site by portless name. Separate offline Arch container with paired nodes reached the isolated site origin with fresh, strict Secure DNS and SNS-disabled profiles. Synthetic tests used supplemental Debian libraries and disposable browser profiles.
- [ ] Keep #8 open for physical desktop acceptance. Test terminal consent, reboot and the affected browser profile. Home still redirects to the authenticated localhost origin. Do not expose the admin API on the shared .sol namespace.

## Linux permission recovery, names and disposable exit

- [x] APV reported that replacing the Linux binary with 0.3.11 lost CAP_NET_ADMIN again. Devices showed System routing as Not running until manual setcap and restart. Keep fresh installs and replacements unprivileged. Offer **Authorize system routing** from the local signed-in browser for the signed current personal installation. Recheck the process and kernel route after approval. Disposable VM tested signed 0.3.10 → 0.3.11 → 0.3.10, simulated consent with the real kernel capability writer, and unprivileged versus authorized TUN creation.
- [ ] Physical Linux desktop acceptance still required. Copy the command in Devices. Test denial and approval in the terminal, then check restart and sol0. Verify unavailable broker guidance. Firefox control tests use stub responses and do not establish that a desktop dialog appeared.
- [x] APV's Arch case had NetworkManager active, resolved installed but disabled and inactive, dnsmasq inactive and a regular resolv.conf. Starting resolved alone left existing sol0 unconfigured. Offer a separate start and apply action, never enable at boot. A no-NIC guest invoked the authenticated check-route and split-dns endpoints (both HTTP 200). Real resolved and NSS verified the Sol DNS address, ~sol, DefaultRoute=no, resolvectl and getent on home.sol and reapplication after interface recreation with unchanged resolv.conf.
- [ ] **Keep http://home.sol/ in the browser bar** or use a secure equivalent. Localhost is an explicitly labeled emergency fallback only. On Arch after split DNS, getent succeeded and curl HEAD returned 302 Location localhost:7777. Brave using the OS default resolver still timed out. Diagnose Brave separately. Require same-device authentication, exact Host and Origin, CSRF and rebinding checks, and negative peer/service tests before serving admin there. Verify portless git.homelab.sol and raytube.homelab.sol in Brave. The Links redirect test does not pass this acceptance.
- [x] Disposable paired Linux exit drill covers denied grants, dual-stack routes and DNS, forced route conflict rollback, bypass denial, revocation, guarded reconnect with fresh permission, client death, restart and explicit Off. See design/ANCHOR_EXIT_REVIEW.md.
- [ ] Broad internet transit remains disabled. Verify beyond the isolated observer, transport changes, host loss and reboot recovery on disposable nodes before considering general use. No Android or production exit acceptance.

## Split release recovery and Ubuntu CI

- [x] Restored Mobile v0.3.10 from the original draft 487133101 of run 50174571205. Both public signed channels verified through Sol’s updater with the identical APK. The one-use script in scripts/release/recover-mobile-0310.py records the exact reviewed pins. It rejects any new head, tag, draft, inventory, signer or prior version. No change to ordinary signing, branch or release checks.
- [x] Reproduced the Ubuntu publishing-phase test failure with a delayed ADD_ONION response. Allow a slow controller in this phase test only. The frozen controller deadline and production behavior are unchanged. Ten race-enabled repetitions and make check passed locally.
- [ ] Keep the two-part publication window under review. The ordinary runner must still stop on any version split. The one-use recovery cannot handle another build.


## Targeted review after ba35cf9

- [x] In a disposable Linux TUN guest without resolved, dnsmasq routed only .sol to Sol. Links opened home.sol and git.anchor.sol with SOCKS off. Removing git blocked the cached name. See [resolver setup](design/SOLNET.md#private-service-links-and-management).
- [ ] Retest Arch and Brave after restart. The exact dnsmasq rule appears on resolved setup failure. Sol does not install a resolver, override secure DNS or change NetworkManager.
- [x] In the isolated exit build, Anchor consent owns a second forwarding boundary. The paired drill verifies a recent handshake, dual-stack DNS and traffic, bypass denial, revocation, crash, restart and Off. Production routing and Android lockdown remain open.
- [x] Apps shows the selected host’s Sol version, followed-channel count and matching channel app process and retained version. An empty host offers publisher onboarding. Following syncs across devices. A channel can only supply its signed releases.
- [ ] The signed Linux fixture restored 0.3.8 from a stopped 0.3.9, rejected the wrong recovery digest, preserved data and reconnected. The harness drove recovery. Do not expose remote Sol replacement until an independent supervisor can recover after daemon loss.
- [x] Local pinned icon regression. Update a local app with unchanged ID, name and PNG byte length but different pixels. The old signature skipped refresh. Fingerprint bytes and retry rejected launcher writes on the next refresh. JVM and Android source compilation checked. Retest on an actual launcher including host pins, which use a separate path.

## Immediate: one Sol install per device, one app manager

APV's direction (Dec 17): install Sol once on Homelab, laptop and phone. In Sol on the phone, pick an app and its host (default suggestion: a paired Anchor or Homelab). The app installs once on that host and appears in the launcher on the owner's paired devices. Open it from the sidebar, not another setup guide. Manage the app's updates from the same UI, without SSH or manually copying files.

**Device update boundary (APV, Dec 18):** updating a laptop must never update its paired server. Do not implement, exercise, or automate remote updates of Sol itself on Homelab in this work. Server operators update Sol locally on that host using the documented signed installer (SSH is fine; keep a separate access path across restart). Explicit app-bundle management is separate and remains in scope. The brief Solnet SSH failure recovered; its cause was not established.

- [ ] **First slice: install once, open everywhere.** Use the public app contract and a signed public release bundle, with no GitHub login for a public release. From Sol on a paired phone, pick a test app and explicitly confirm its host and permissions. Install on the chosen host via a scoped Sol action, report the real result, and propagate a private launcher entry to the phone and laptop without installing the host binary on either client. Verify opening and a real app action on each device. Show host, installed version, and offline/incompatible/pending states; keep an offline host's launcher entry rather than claiming it runs locally. No public share or implied permissions.
- [ ] **Android home-screen shortcuts.** Let the user pin Notes, Calendar, Files, or a host-installed app such as Gitbox from the Sol launcher. The shortcut uses the app name/icon and opens that app and host inside Sol Mobile through a scoped deep link; it installs no second APK. Keep the shortcut through app updates, honor Android's pin confirmation, and show a clear offline/removed message instead of silently changing the host or access.
- [ ] **Update apps from the same UI.** Show the selected host and current and available app versions. Check publisher signature, digest, and compatibility on the target, then stage, restart and check health; keep data/identity and a recovery path. Test a signed test-app upgrade on a disposable Homelab-like node and verify access from the phone. Do not update Sol itself remotely. An offline node, rejected or bad bundle, failed health check, and stale approval must never look successful. Use a fixed scoped action, not a general remote-shell endpoint; retain any platform-required prompts.
- [ ] **Physical acceptance:** install Sol only on Homelab, laptop and Pixel. From the Pixel install a demo app on Homelab, open it on both clients, update the app from the Pixel, and verify its version, data, and reconnection. Verify Sol itself remains unchanged on Homelab. Keep live Homelab changes separate from disposable tests and require APV's approval before a real upgrade during development.

**One place to manage it:** use one Sol Settings → Apps & devices surface for install, update, permissions and removal. An app or device should tell APV where it runs, what version it has, what access it can use, and what to do if it is offline. Keep ordinary setup to one clear confirmation; optional grants stay off until needed and can be turned on or off from the same screen. Keep app-specific settings in that app, but show their link here rather than duplicating controls. VPN configuration belongs in the existing SolNet/Network settings, with status and Off together, not in a second setup wizard.

**Working prototype:** targeted install and signed app update through paired admin sessions; host-specific private browser origins and launcher shortcuts. Default non-admin paired devices can list/open apps, but cannot manage code on another device. A host admin can instead approve one exact signed install or update for a paired phone for five minutes and revoke it before use; the phone gains no device admin role. Before confirmation the host verifies the signed artifact and previews its scopes, feed reads and folder access. Exact installs start with automatic updates off. TestChannels uses temporary daemons, a test publisher and a local mirror. A paired phone installs on the approved host and writes through its private UI. A rollback preserves the write, a phone-approved update uses the mirror, and a second laptop opens the updated app and writes without installing it. Still verify physical Pixel shortcuts, the complete browser confirmation flow and offline launcher persistence across restarts. Remote Sol self-upgrade is out of scope. Keep the local signed installer and its recovery path documented.
- [ ] **Enforce app grants beyond the browser.** App-token retirement closes existing event and app-dial streams as well as denying new API calls. This is API enforcement only; same-user native processes still require OS containment before untrusted installs.

**App rule:** apps can release independently as Sol bundles and still open in the same Sol Mobile APK. Files, Notes, Tasks, Calendar, Gitbox and RayTube use the Sol launcher by default; use scoped native bridges where needed (for example, Notes recording). Keep existing SolCrypt, Raychat and Raygent APKs; a separate Android app is optional and should earn its own install with a distinct OS role or an independently useful experience (autofill, calling, or a real offline/lock-screen player). Let ordinary Raygent chat work from Sol without rebundling the runner. Ares should work through Sol by default; any standalone player is optional. Do not remove existing apps or APKs as part of this task.

## Linux host restart drill

- On disposable Linux amd64 loopback devices, TestReleasedRestart verified Sol's signed 0.3.8 and 0.3.9 records and binaries, rejected a wrong digest, upgraded to 0.3.9 and explicitly restored the retained 0.3.8 executable. Each restart required a new PID, the expected running version, unchanged device and person IDs, a retained app-data marker and the same paired client session reconnecting. To repeat, set `SOL_RESTART_FIXTURE` to an absolute directory containing `0.3.8/` and `0.3.9/`, each with `sol-channel.bin` and `sol-linux-amd64`. Run `go test -race -count=1 -run '^Test(ReleasedRestart|RejectedRestartImage)$' ./internal/daemon`.
- TestRejectedRestartImage checks immediate restoration when Linux rejects the worker executable. Still open are automatic recovery after a worker starts but the new daemon fails its health check, and initiating the Sol upgrade from a paired phone. Keep remote daemon replacement disabled until recovery is proven.

## Current rollout checks against v0.3.6

- **Release compatibility.** Both published channels passed releasecheck
  against the pinned publishers, with eight Sol assets and three Sol Mobile
  assets. TestReleasedAssets exercised the manual selector from 0.3.5 and
  from the current version using those signed records. Both APKs matched.
  The Sol release runner now checks desktop executable targets, both Android
  native headers, and identical APKs before pushing the mirror or staging.
  To repeat offline, put the two asset sets under sol/ and sol-mobile/ in
  one directory. Set SOL_RELEASE_FIXTURE to its absolute path and run
  `go test ./internal/daemon -run '^TestReleasedAssets$' -v`. Run
  `go run ./scripts/release/compat "$SOL_RELEASE_FIXTURE"` after releasecheck.
  Hardware installation and restart checks below remain open.

- **Storage held for mixed versions.** A paired desktop using the released
  Files revision f119c17de668 materialized a 32 MiB synthetic upload during
  catalog sync without an open or pin (33,673,563 encrypted bytes received).
  Updated replicas cached zero payload bytes in the same exercise. Keep both
  storage patches out of releases until every replica can honor online-only
  placement, including reconnect and rollback. Test Notes folder access,
  existing pins and old disk copies. Never use personal files for the drill.
- **Updater evidence.** TestAndroidUpdateTargets covers authenticated app
  version selection. The Android 14 drill below covers in-place upgrade
  with a test signer. Check a signed patch in Settings on hardware, approve
  Android's confirmation, reopen and compare pairing, data and app versions.
- **Private sharing.** TestSolnetSiblingServices and TestSolnetPrivateManagement
  cover the paired paths. On Arch and Pixel confirm open, rename and removal
  using a disposable service, including a client without split DNS.
- **Android networking.** A Dot call worked with VPN off. Compare public voice,
  DNS and HTTPS with VPN off and on while opening a paired .sol service.
  Repeat across Wi-Fi and cellular. Cause unknown.
- **Proposals.** Navigation, app splitting, gallery and identity model changes
  remain outside this rollout.

## Anchor-only internet exit (open)

- [x] [Disposable Linux TUN drill](design/ANCHOR_EXIT_REVIEW.md) with paired Sol daemons, explicit grant, dual-stack defaults, DNS over TCP and UDP, forced bypass, revocation, daemon death and restart, private Home and explicit Off. Requires the sol_exit_lab build tag.

Solnet only remains the default.
No production routes, exit advertisement or toggle are installed.

- [ ] Add an opt-in **Internet via Anchor** mode to Solnet. Only an explicitly configured and authorized Anchor can advertise WireGuard internet exit capability. Ordinary laptops and peers cannot be exits. Keep **Solnet only** as the default and keep private `.sol` traffic reachable in both modes. No public relay.
- [ ] Put setup, health, and an obvious off switch in the same Solnet/Services flow on mobile and desktop. Explain the OS permission in place, show the chosen Anchor and offline state, and never silently fall back to direct public routing. Preserve control-plane connectivity for recovery. Route IPv4, IPv6 and DNS together, or block unsupported paths in exit mode. Verify captive/reconnect behavior, public voice calls, and private services with real-device checks called out separately from emulation.
- [ ] Allow a separately configured Anchor-wide upstream tunnel as a follow-up: paired clients should not configure it individually. An HTTP/SOCKS proxy alone is not a full-device tunnel and does not imply UDP, IPv6, or DNS coverage. Show the effective mode before routing and don't silently bypass the configured upstream.
- [ ] **Open UX question, not a decision:** try a single Services/Solnet entry for My devices, sharing, and Internet via Anchor; assess whether Inbox needs a bottom tab given Home access. Test the current self-share path before claiming it is still worse than peer sharing. Do not split Sol into multiple apps or change navigation without a separate decision.


Open work for Sol. Canonical with AGENTS.md: read both first. Work on `main`, keep this list
current in the same commit as the work, delete a task when it is done. Protocol background:
[design/PQ_IDENTITY.md](design/PQ_IDENTITY.md) and [design/PROTOCOL.md](design/PROTOCOL.md).

Released: **v0.2.0-beta.7** (2026-12-12; CHANGELOG.md). Since beta.6: Windows runs in WSL2 via Sol.exe; Files, Notes, Tasks, Calendar and Raygent are
separate repos pinned in go.mod (design/BUNDLES.md); sibling devices reach each other without
an online manager; early Bluetooth links are kept; last-seen writes never outlive Close; e2e
tests run with a temporary HOME.

## Notes records in the background on Android (Dec 17): phone check pending

**Built, not run on a phone.** Notes' Record now starts `NotesRecorder`, a microphone foreground
service owned by the shell (android/app/src/app/sol/NotesRecorder.java, RecFiles.java; bridge
`SolAndroid.rec*` in SolWeb, answered only on the Notes page). It records MIC with MediaRecorder
to Ogg Opus 48 kHz mono (Android 10+) or AAC ADTS (8–9) at 128 or 256 kbps, straight to
`noBackupFiles/notes-rec/` with an fsync every 5 s, a partial wake lock, a level trace, and a
persistent notification (elapsed time, Stop, opens Notes). One take at a time; START_NOT_STICKY,
so a killed service is never restarted with the mic on. On the next look a cut-off file is
repaired to its last whole Ogg page or ADTS frame and offered to Notes with the reason (reboot
via BOOT_COUNT, force-stop, revoked permission, low memory or crash via ApplicationExitInfo on
11+); Android silencing the mic (calls) is kept as gaps. Finished takes are streamed into Notes'
blob store by the shell (`PUT /_sol/v1/blobs` with the page's cookie and origin) and deleted only
after Notes saves them. Manifest: FOREGROUND_SERVICE_MICROPHONE, WAKE_LOCK, the service (type
microphone, not exported). Notes side: sol-notes `43d9e59`, pinned here.
- Checks: `android/test/run.sh` all suites ok (new RecFilesTest: Ogg/ADTS scan, CRC, repair of
  cut files, synthetic 20/60-min takes at both bitrates, take records, reasons); `make check`
  38 packages ok, internal/transport fails here on WireGuard/STUN sockets as it does on clean main;
  APK compiled with a stand-in toolchain here (the Tor download host is blocked in this sandbox,
  so `android/build.sh` itself was not run to completion).
- [ ] APV: build with `android/build.sh` (or a Signed Latest draft), then run the phone checks in
  sol-notes TASKS.md "Voice Notes: Android background recording". A debug build cannot install
  over the release-signed 0.3.2 without uninstalling it.

## v0.3.2 (in progress, 2026-12-15)

- [ ] **Pixel on shipped Sol Mobile 0.3.2 (APV, Dec 15):** Sol shows `0.3.2` / `up to date`, but Raygent, Raychat, and SolCrypt still show `1` / `unknown build version`, not the previous offline status. Do not close the updater ticket yet. Check installed APK package/version metadata versus Sol registration/manifest fallback, including legacy installs and package visibility. Verify that each matching older signed APK offers an update and upgrades in place with data intact; the Sol self-check alone does not prove that install path.

  - **SolCrypt migration (APV, physical Pixel):** updated to SolCrypt and confirmed the Raypass database carried over. Record this as a migration/data-retention pass. Whether the install was offered and completed through Sol Settings is not yet confirmed, so keep the in-app updater check separate.
  - **First release gate:** on a physical Pixel, start from an older compatible, release-signed install. Use only Settings → Updates → Check for updates → Install and Android's required confirmation. Check Sol Mobile itself and each independently installed app (Raygent, Raychat, SolCrypt). Record actual before/after versions and confirm data, settings, and pairing survive. No manual APK install counts as a pass. Use an isolated test feed/profile for drills; do not replace public Latest just to test.

- [ ] **Release and distribution audit (APV):** inventory every shipped repo, platform, channel and entry point (GitHub Latest, any existing test channel, Sol Settings, website/download links, curl installer, app registration). For each record installed/available version, signing and artifact checks, clean install, in-place update, retained data, and a recovery path. Verify the current signed workflow from the existing default branch; list exact credential blockers without recording secret values. After the Pixel gate, make the routine patch loop automatic: APV reports a bug by voice → Codex works on the existing default branch → CI validates, assigns the next unused patch version (for example `0.3.2` → `0.3.3`), signs with the existing keys, and publishes through GitHub → the phone discovers and can install the update through Sol. Keep Android's required install confirmation. Skip docs-only changes; failed, stale, partial, unsigned, or duplicate builds must not replace Latest. Reserve minor/major bumps such as `0.4.0` for intentional feature releases. Do not introduce new branches. This records tomorrow's work; no workflows or release settings are changed by this note.

- **Android update check said "offline or unreachable": fixed, needs a phone check.** The arm64 node is built
  with CGO_ENABLED=0 GOOS=android, so Go's own resolver reads /etc/resolv.conf, which Android lacks, and asks
  127.0.0.1:53 and [::1]:53. Every clearnet lookup failed before any connection, TLS or GitHub step (update
  check and APK download alike). Reproduced with the libsol.so from the published 0.3.1 APK under qemu with
  resolv.conf hidden ("offline or unreachable"; "up to date" with it present). The emulator never showed it
  because its x86_64 node is a linux build. Fix: the shell writes the default network's resolvers
  (LinkProperties, never a VPN network) to `<data>/dns-servers` before each node start and on every link
  change; internal/sysdns points Go's resolver at that file (read per lookup). The fixed build answered
  "up to date" with no resolv.conf. Phone check: Settings, Updates, Check for updates on Wi-Fi, on cellular,
  and with Solnet routing on.
- Real records, pins, redirects and version order check out: sol-mobile 0.3.1, raygent 0.3.1, raychat and
  solcrypt 0.3.0 verify against the pinned publishers and offer their android-arm64 APKs. A standalone app
  reported as version "1" gets "unknown build version"; the unpushed dev commit 2f58c60 (PackageManager
  versions) should cover that. 2f58c60 and 5a97115 are not on GitHub yet.
- **Update drill without GitHub.** A drill build is a numbered beta built with `SOL_DRILL_BASE=https://<host>/`
  and `SOL_DRILL_PINS=sol-mobile=<test channel fingerprint>` (android/build.sh refuses them on a stable
  version, and the node ignores them unless Version is a beta). It fetches `<base>sol-mobile/sol-channel.bin`
  and verifies it against the test pin; TLS, hashes, sizes and Android's signer and version checks are
  unchanged. Emulated drill (android/arm64 node under qemu, no resolv.conf, DNS from the servers file, TLS
  to a local test host): offer found, APK fetched and hash-checked, status "confirm in Android"; a record
  from another key gave "untrusted release"; a changed APK was refused (now as tampered, not "larger than
  10 MiB"); no DNS servers gave the offline status. Phone drill: install 0.3.2-beta.1 (drill), publish
  0.3.2-beta.2 to the test channel, Settings, Updates, install, confirm in Android, check data kept; the
  stable 0.3.2 (code 30299) then installs over both.
- See Patch automation verification below for the current GitHub setup.
- Sol Notes bumped to sol-notes main b5b76d9 (Voice Notes laid out like a voice memo app; 1fa64ca had the
  recording). How bundling works: sol-files, sol-notes, sol-tasks and sol-calendar are Go modules pinned in
  go.mod; Signed Latest's bundle-changed dispatch refreshes every pin to its app's main when non-doc files
  changed, then releases. Builtins are whatever go.mod pins at release time.

## Beta 9 candidate checks

Sol 0.2.0-beta.9 uses Android code 20009 (previously hardcoded 1).
For future stable builds supply SOL_VERSION_CODE with a larger value.
Scratch Files head c1e0e0a supersedes 2455fef below. Other bundle heads unchanged.


A full inbox containing only open approvals rejects device notices. Disk errors
keep the previous history intact. Retry after capacity/storage is restored.
No durable sender queue. The two-daemon Raygent + Files drill exercised duplicate
delivery, a shared chat and a 3,629 byte HTML save reopened after removing Raygent.
Physical checks remain open for locked-phone tap, upgrades, recovery and voice.

## Beta 8 release and device verification (2026-12-13)

- [Sol beta 8](https://github.com/apv022/sol/releases/tag/v0.2.0-beta.8) shipped from `12b4963`; all four CI jobs passed and the published asset checksums were verified.
- **Real Android upgrade: passed on APV's phone (user report).** APV installed the signed beta 8 APK over beta 7 and reported it worked without issues. This is one real-phone in-place upgrade; broader cross-device, VPN, picker and app-specific checks remain open. No new claim about legacy Raygent chat import.
- **Physical Solnet user-mode SSH passed (APV, 2026-12-13).** APV enabled Solnet on Homelab from an existing management session, then used `ssh -o ProxyCommand='sol nc %h %p'` with its `.sol` name from a laptop never enrolled in Tailnet. OpenSSH recognized the known server key, authenticated with the laptop’s existing key, reached the Ubuntu shell, and listed `SolDrive`. The Arch negative control refused unshared port 22. This proves the reported user-mode path and service gate, not separate networks, plain SSH via system routing, Android VPN, or reconnect.
- Linux beta 7 → beta 8 passed on disposable paired nodes: identity, pairing and local files persisted, and a new file synced to the beta 7 peer without byte changes.
- The earlier Ubuntu restart race was addressed by `40413d1`; the focused restart test passed 35 times under race. The exact release commit passed macOS CI as well.

## Beta 9 dependency freeze
Linux CI exposed a startup gap after the first scan. Files now watches before scanning and consumes theme events. TestPortableAppearance passed 100 paired race runs.

Pinned Files 048fe1708ed9, Notes f636205fe842, Tasks 80ceb5fa11a4 and Calendar 9e93144717d9.
GOWORK=off, go mod verify. Sol Mobile derives only from the android subtree.
Raygent, Raychat and SolCrypt remain separate. Check signed packages against previous APKs.

## v0.3 candidate integration (historical) (2026-12-13)

Candidate app heads, all local and unpushed (pins can't move until APV authorizes the push):
Files `2455fef`, Notes `f636205`, Tasks `80ceb5f`, Calendar `9e93144` (rerun on Sol `8ae724f`).
With an out-of-tree `go.work` using ~/Sol and those four checkouts: `make check` green and
`make browser-test` all pass (Home 37, kit 8, Calendar 54, Files 33 + 19, Notes 57, Tasks 41);
`android/test/run.sh` ok. An x86_64 debug APK built
from the same workspace (emulator only; a debug-signed APK can't update the release-signed Sol
on a phone). Raygent, Raychat and Raypass stay separately distributed and are not pinned.
- Next, after the push is authorized, in this order: push the four app repos, then in Sol
  `go get github.com/apv022/sol-files@2455fef github.com/apv022/sol-notes@f636205
  github.com/apv022/sol-tasks@80ceb5f github.com/apv022/sol-calendar@9e93144 && go mod tidy`,
  rerun `make check` and `make browser-test` without go.work, commit, push Sol, watch CI.
- Raychat's name/picture follow-up needs its Sol dependency bumped to a pushed Sol commit
  that has `profile_name`/`avatar` (raychat TASKS).

## Beta 9: peer presence without device disclosure

**Built (v0.3 sweep, 2026-12-13; commit with this note, on top of `551e908`).** The leak was
protocol-level: the P-signed device list, names included, went to every contact in each bundle.
Now (design/PROTOCOL.md §Device privacy) admin devices also sign a contact form of every list
(no names, no added times) in `contact-devices.list`; contacts get it by default, my own
devices the full list; devices without P receive it over the sibling-only `POST /p/devlist`.
Showing devices is per contact (`show_devices` in the contacts feed, Person page switch,
`sol.people.set --devices shown|hidden`, PATCH people); any change re-signs at a new seq on an
admin device. Receivers keep either form of one seq instead of refusing a conflict, and show a
contact without names as one person (`devices_shown: false`, no per-device online in the admin
API or the app API).
- Checks: `make check` green; new `internal/identity/redact_test.go` and
  `internal/e2e/device_privacy_test.go` (two persons, laptop + phone without P: Bob holds no
  names by default from either device, sees them after Show, loses them after Hide from the
  phone). `checkBundle` in e2e_test.go now expects the contact form between people.
- Not covered: a beta 8 contact receiving both forms of one seq (it refuses that as a conflict
  until the next re-sign: upgrade both sides); names a contact already holds from before beta 9
  stay in their copy until the first re-sign, which happens on the admin device's first start of
  this build. A contact still sees the number of device keys and which ones answer.
- memsol mirrors it (commit with this note): a contact's devices carry no name or per-device
  online unless `Person.ShowDevices`. Tests of Files, Notes, Tasks, Calendar, Raychat and
  Raypass all pass against it through an out-of-tree go.work (Raygent not run: its tree was
  mid-edit by its writer).
- Next (APV, two identities on real devices): upgrade both, open the contact's Person page on
  the other side: "Online" only, no Devices section; flip Show my devices on and off and watch
  their page follow; restart and reconnect.
- Seen once under full `make check` load, not reproduced in 20 targeted runs (also
  GOMAXPROCS=2): `TestNearbyFindsStaleDevices` "stale devices met without beacons". Suspected
  cause: a restarted test daemon reusing an ephemeral port another device still has on record.

## Beta 9: Android shell fixes for Notes recording and local dates (v0.3 sweep)

**Built 2026-12-13 (commit with this note, after `e90d58e`).** (1) The manifest now declares
`MODIFY_AUDIO_SETTINGS`: Chromium's WebView needs it to start getUserMedia audio, and without it
capture fails with NotReadableError even when the microphone is allowed, which Notes reported as
"in use by another app" (sol-notes `6486a03` now names that error honestly). Most likely cause of
APV's report; not proven on the phone. (2) The node gets `TZ` from the phone's default zone and
the binary embeds tzdata: Go kept `time.Local` at UTC on Android, so the host's "today" was
tomorrow in the evening in the Americas (sol-tasks `2859593` also stopped trusting the host's day).
- Checks: `make check` green; `android/test/run.sh` 5 suites ok; debug APK build: see below.
- Next (APV, phone): install a debug candidate, fresh launch, Notes → Record: expect a recording;
  during a phone call expect "Couldn't start the microphone"; after the call, retry works. In
  Tasks after 5 p.m. local, add to Today: one task, under Today, same on the laptop.
  A zone change applies after Sol restarts.

## Beta 9: profile names and pictures in the app API (for Raychat and every app)

**Built 2026-12-13 (commit with this note, after `154048f`).** APV's ap→apv rename and new
picture were invisible to apps: the app API only had the certificate name. Now `GET /v1/people`
and `GET /v1/whoami` carry `profile_name` and `avatar` (hash), `GET /v1/avatars/{hash}` (people
scope) serves the bytes, my own profile change is a `person` event with my id, and the SDK's
`Contact.DisplayName()` prefers the profile name (so Files, Tasks and Calendar show it too once
pinned). design/API.md updated.
- Checks: `make check` green; TestProfileSync (Bob's app API sees "Ada Lovelace" and the hash)
  and TestExternalApp (whoami, avatar 200 with exact bytes, unknown hash 404).
- Next: Raychat wires `Config.Avatar` to `/v1/avatars/` (raychat TASKS); then APV renames on one
  device and checks Raychat on the other without a restart.

## Beta 9: Message from a Person page opens Raychat at that person

**Built 2026-12-13 (commit with this note).** The Person page shows Message when Raychat is
installed: on desktop it links to `<raychat URL>#<person id>` (Raychat `84309e4` opens that
conversation on load and on hashchange); in the Android shell it calls the new bridge
`SolAndroid.openAppFor(appId, personId)`, which starts the connected app's launcher activity
with the string extra `peer` (Raychat's MainActivity already reads it). The package still comes
from the node's app list, and the person id must be lowercase base32. The peer's shared items
stay in Sol's "Shared with me", separate from chat history.
- Checks: `make browser-test` 8 suites pass (Home 37); `android/test/run.sh` 5 suites ok;
  x86_64 debug APK builds. Not run on a device.
- Next (APV): on desktop and phone, Person page → Message with Raychat closed and open; expect
  that person's existing conversation each time.

## SolCrypt app identity migration

- Scoped raypass-v1 bridge, exclusive registration and rollback tested in TestVaultTransition. See design/API.md. Physical recovery, signer and reauthorization still gated.
- [ ] Coordinate SolCrypt as an unbundled app with a new `solcrypt` ID and action namespace.
  The action manifest validates the app prefix and routing uses it. Signed feed ownership
  and appdata paths also use the ID. Design a narrow upgrade bridge or explicit owner-only
  migration; do not rename signed feeds, allow arbitrary cross-app writes, copy existing
  approvals to unrelated principals, or infer access from display name. Preserve the old
  recovery path and require a deliberate, verified cutover before stopping the old writer.
  Test both app versions, one visible launcher entry, exact permission/approval behavior,
  transfer retry, existing encrypted data, rollback and new Android package reauthorization.
  Audit actual runtime consumers and update only affected integration tests and docs.

## App roadmap: separate image viewer and gallery

- [ ] Build the image viewer and gallery as its own Sol app, not a Files feature and not a
  beta 9 release gate. Use existing Sol Drive images and permissions as the source; don't
  require imports or a second library. Provide a gallery with lazy thumbnails, full-size image
  viewing, next/previous and pinch/zoom, and on-demand opening of online-only images. Verify
  desktop and phone workflows and provide a Files-to-gallery handoff if useful.

## Beta 9 appearance

Shared kit navigation now links to Appearance. Theme-only app streams send current settings on connect. Files replicates .sol/appearance.json with the theme name and CSS. Wallpaper remains local. TestPortableAppearance covers paired daemons.

Paired manager → fresh device passed twice for Graphite, dark/custom accent and light/reset. Full workspace check and isolated browser suites green. Real Android interaction remains open.

## Beta 9: mobile interaction pass across Sol apps

- [ ] Check Sol Home and every bundled or standalone Sol app on a real Android phone.
  Inventory where pinch, vertical scroll, swipe, long press, selection and drag/drop
  actually make sense. Use the same expectations across apps, not compulsory gestures
  or a new shared dependency. Keep the main actions direct, with accessible menu and
  keyboard alternatives where needed.
- [ ] Start with Calendar (three-to-seven-day pinch in Week; move/resize without a mode
  button), Files (selection and drag/drop), Tasks (selection and reorder), and Notes
  (list selection and editor ribbon). Check applicable gestures in Raygent, Raychat,
  Raypass and Sol Home without adding drag/drop where there is nothing to reorder.
- [ ] On the actual APKs verify smooth scrolling past interactive items, immediate drag
  feedback, stable targets and pinch anchors, usable edge scroll, Android Back/cancel,
  and no edits, opens or lost selections from a mistaken gesture. Check small widths,
  portrait/landscape, and repeat after rotating. Keep accessibility zoom and alternatives.

- **Kit long press fixed for every app (v0.3 sweep, commit with this note).** `contextMenu`
  kept `fired` after a touch long-press with no click, so the next mouse click was swallowed
  (Files' open note), and on Android the platform's own `contextmenu` and the 500 ms timer could
  both open the menu. Now any pointerdown resets it and a contextmenu during a held touch (within
  1.5 s) only stands in for the timer. Test: ui/kit "long press opens one menu and does not
  swallow the next mouse click". `make browser-test` all pass, also against the v0.3 app
  candidates (kit 8, Files 33 + 19, Notes 57, Tasks 41, Calendar 54). Next (APV): long-press a
  row in Files, Tasks and Notes on the phone: one menu, and the next tap works.

- Targeted own-device notices use /v1/inbox/device with an explicit receipt. TestDeviceInbox covers paired nodes. No offline queue. Verify Android permission, lock and chat tap on hardware.

## Beta 8 follow-up

- [ ] Make the Sol app switcher reachable from every bundled app. Use the existing launcher in the sidebar where it fits and a visible header entry on small screens or in apps without a sidebar. Do not duplicate each app’s own navigation. Verify switching from Files, Notes, Tasks, and Calendar on desktop and Android, including Back and discovery of separately installed apps.

  **Sol switcher, 2026-12-13.** Bundle pin commit `bdaa833`. The kit uses the existing
  switcher controls and launches connected Android apps by app ID through the native bridge.
  The daemon advertises each Android package once. Android Back closes the switcher sheet
  before navigating WebView history.
  Desktop and 500 px Chromium switched through Files, Notes, Tasks and Calendar. All 209
  Chromium browser cases and five Android Java suites passed. Android Files closed the sheet
  with Back and listed and launched the synthetic external APK once. Native Back beyond Files
  remains open after a Notes emulator timeout.
  Notes `776b89a` and Tasks `1e2df5c` are pinned with a switcher in the phone editor
  and open-list headers. Chromium checks at 320 and 360 px verify one switcher in both
  views (Notes 38 cases, Tasks 37). Native Android Back remains open across apps.

- [ ] After beta 8, use two or three more beta rounds for daily use on APV's devices, cross-network Solnet tests, and fixes before calling the release 1.0. Keep existing services available until their replacements pass.

## Open design question: Sol identity, contacts, and app relationships

- [ ] **Clarify the peer model before implementing changes.** Evaluate one Sol identity and one optional People address book, with app-specific relationships referencing the same verified identity. Pairing a device means “this is also me”; saving a person means “this is someone else I know.” Neither a saved contact nor an app relationship should automatically grant access to unrelated services.
  - Can Raychat accept a request from an invite, QR code, or Sol ID without saving a global contact? What should discovery, blocking, and spam controls look like?
  - Can Files offer a Quick Share-style nearby send, with temporary visibility, receiver consent, and no address-book entry? What parts of existing nearby discovery can be reused?
  - Should Ares and SolTube offer public-by-link listening or watching and optional follows, distinct from contact-only sharing? A follow would reference the creator/channel identity rather than whichever node serves the media.
  - A proposal for finding strangers through Nostr relays, and what must stay off them, is at the top of this file ("Nostr: finding people and apps you are not paired with").
  - Check how existing contacts and app access would carry over; keep private peer/tunnel behavior intact. Compare the UX and permission model before deciding. This is tentative, not part of the current release or authorization to implement.

## Next

- **Verify beta.7 on real phones:** the APK was smoke-tested only by running its x86_64 node
  on desktop (the bundled apps start, and separately installed Raygent opens from Sol); install it on the Pixel and check upgrade from
  the previous beta, the bundled apps and Raygent's external launch.
- **Channels UI:** Get apps and Updates on the Apps page; Settings > Apps shows each app's
  channel, version, policy and Rollback (the actions and admin endpoints exist).

## APV's bug list (bugs.md, sent 2026-12-12)

- **Notifications: "Can only see two notis", "clearing dismissing etc".** Send five distinct
  notices plus a pending approval; compare the raw inbox, the home preview, See all, the Android
  notification tray and Raychat. Home currently slices to three: find where two become visible.
  Test single dismiss, clear read, reopen and restart. Clear never answers a pending approval.
  Dismissing a banner is not deleting history or marking a chat read.

  **Beta 8 dev, 2026-12-13.** Switcher commit `8c7bd3b`. With five synthetic notices and
  one pending approval, desktop Home showed three preview rows and See all listed six. Home
  now shows the total on See all when there are more than three items. Dismissing one notice
  removed only that item. Clear left the approval unanswered through restart, and explicit Deny
  answered it.
  The Android notification service listed all six items. Dismiss and Clear removed the matching
  tray entries and left the approval pending. make check, the real-daemon Firefox UI test and
  the desktop interaction smoke passed.
- **"LAST SEEN DONT WORK".** The shutdown write is fixed (beta.7); still compare
  sol.devices.list, contact status and the UI across disconnect, reconnect, overlapping paths,
  background shutdown and reboot. A last-seen time never moves backward or becomes "now" just
  because Sol launched. Verify on real devices.
- **"Did not test public tor service".** Exercise a public onion service end to end in an
  isolated environment (SOL_TEST_TOR=1).
- **Identity handoff ("id transfers, allow manage").** `sol.devices.set --admin on` exists.
  Clarify with APV whether "transfer" means promoting another device, migrating the identity,
  or giving ownership to another person; test loss and recovery on throwaway identities.
- **"Two non-managing nodes cannot see each other"**: fixed in beta.7, needs a real-device check.
- Android folders (FOLDERS ON MOBILE) and Files and Calendar polish: in progress
  (sol-files/TASKS.md, sol-calendar/TASKS.md). Voice recorder in Notes: sol-notes/TASKS.md.

## v0.3.0: manual update check with per-app release channels

- [ ] Add **Check for updates** in Sol Home's app/update settings. Only contact update sources when the user taps it. No timer, startup checks, background polling, or silent installs. No anchor or Ritbox dependency for v0.3.0.
- [ ] Give each independently shipped app (including Sol, Sol Mobile, Raygent, Raychat, and SolCrypt) its own GitHub Releases source. Reuse signed channel records and release assets; find the newest compatible release for that app's channel, platform, and architecture. For the single-user v0.3.0 flow, track GitHub Latest by default; never offer a downgrade, and show installed and available versions. Defer user-selectable stable and beta channels to the v1.0 website. Apps that ship inside Sol update with Sol until independently packaged; do not bundle standalone apps to make updating work.
- [ ] Keep release lookup behind a small source interface that returns the same signed channel record regardless of host. v0.3.0 ships only the GitHub Releases adapter. Version selection, trusted publisher keys, signature and asset verification, and platform installation stay source-independent. At v1.0 a website can serve the same records and assets without changing app IDs, signing keys, or install flow. Do not build website hosting in v0.3.0.
- [ ] Show per-app results, including no update, offline, and incompatible assets. Let the user explicitly install an offered update; verify signatures and asset digests before handing it to the platform installer. Relaunch after install where the platform allows. Keep app data and identity intact, surface failed restarts, and do not require a new GitHub login for public releases.
- [ ] Single-user release loop: each feature/fix push to a shipped repo's established default branch automatically builds a uniquely versioned release and marks it GitHub Latest once ready, with no second prompt or tag required from APV. Skip docs-only pushes and unchanged apps; if bundled app code changes, rebuild the shipping bundle that contains it. A failed, stale, partial, or unsigned build must not replace the current Latest.
- [ ] Keep the fast path short: cache dependencies/toolchains, build the affected targets in parallel, and gate Latest on successful packaging, focused smoke checks, and signature/digest verification. Run the broader regression matrix separately, with failures visible. Time queue, setup, compile, tests, signing, and upload before optimizing.
- [ ] Bootstrap acceptance: manually upgrade from beta 9 to v0.3.0, then use only the in-app check and install flow to take a later signed update. Verify on desktop and real Android that pairing, app data, and settings survive, and Sol comes back after replacing itself. Keep the platform-required Android install confirmation.
- [ ] Verify fresh manual checks with bundled and standalone apps, Latest ordering, offline and invalid assets, and signed upgrade paths on desktop and a physical Android device.

## Solnet (design/SOLNET.md)

- [ ] **Private, portless Solnet names in ordinary browsers.** On a paired Arch laptop, `home.sol` should open the local Sol UI, `homelab.sol` should resolve to the paired device, and `git.homelab.sol` / `raytube.homelab.sol` should open only the corresponding explicitly shared services. No manually typed IPv6, port, `/etc/hosts` entry, per-app proxy, or SSH tunnel. Set up `.sol` lookup separately from normal DNS and internet exit routing; surface resolver errors and preserve normal internet DNS. Keep existing service permissions and localhost fallback. Physical acceptance: in Brave on Arch, try direct URLs after restart and on an unapproved device. APV confirmed direct IPv6 reached private RayTube Studio, but normal `.sol` lookup failed; raw connectivity is not acceptance.

- [ ] Verify private sharing on physical Arch and Pixel with both devices upgraded.
  Sharing → Share a service defaults to My devices. Devices → Homelab → Services
  permits signed admins to add and remove private registrations. Tested with paired
  daemons and Firefox at desktop and phone widths, including website navigation,
  redirects, removal and a separate contact grant. Android emulator verified local
  sharing, VPN consent and paired discovery. Verify service-specific compatibility
  with the new Linux browser origin and explicit ports. Portless routing and Linux
  system-wide privilege installation remain separate design decisions.
  Settings → Advanced → Automation keys preserves the original agent controls.

- [ ] Verify Devices → Homelab → Services on the physical Pixel and Arch laptop after both
  endpoints update. Paired-device discovery, HTTP open over Solnet, removal, contact refusal
  and simulated split DNS passed locally. Firefox at 1280 and 500 px followed Sharing →
  Devices and refreshed on registration/removal without reloading. Pixel already opened
  the corrected Ritbox URL. Arch has working private IPv6 and no split DNS. With a
  system route but no resolver the service name now links directly to the verified
  bracketed IPv6 address. Firefox over the disposable Solnet SOCKS proxy followed
  HTTP redirects for both address forms at both widths with HTTP permitted. Browser
  HTTPS-only policy can block HTTP. A separate simulated TUN test covered the literal
  route and redirect. User mode links to routing setup because existing tunnels select
  by person and service, not device. No new forwarding or DNS settings.
- Signed Latest 49980854683 stopped in TestStacks. A queued packet could reopen a
  link before the test set its refusal gate. Setting the gate before Cut passed 50
  race repetitions each at default concurrency and GOMAXPROCS=2.

Done: the directory, and user mode (2026-12-12): packets over existing sessions (`GET /p/solnet`,
no protocol version change), the user-space stack (internal/solnet), the SOCKS5 proxy, `sol nc`,
inbound forwarding only to `sol service` ports, status and the Devices page section. Tests:
internal/solnet (unit), internal/e2e/solnet_test.go (three devices, manager off, contact
refused, removal and off cut).
System-mode core (2026-12-13): internal/solnet AttachHost/DetachHost takes a host interface
(TUN or VpnService fd) beside the stack; a flow table hands the host only answers to flows it
started (never a bare SYN), so inbound still meets the service gate; a resolver on a reserved
/48 address answers `*.sol` (optional upstream for Android). Tests: host_test.go (host reaches a
service, a host-only listener is unreachable from a device, resolver, detach, flows).
Linux system mode in the daemon (2026-12-13): `system=on|off` on sol.solnet.set, sol0 with the
/48 only, route-conflict check, CAP_NET_ADMIN via setcap once, systemd-resolved ~sol, revert on
off; Android VPN fd handoff over solnet-vpn.sock (node side); macOS not_implemented. Tests:
internal/e2e/solnet_system_test.go (resolve a .sol name and reach a service from a host
program, non-service refused, off and Solnet off revert and detach, no permission stays user),
TestRouteConflict. Not run here: a real sol0, because this VM has no CAP_NET_ADMIN and
unprivileged user namespaces are disabled (apparmor_restrict_unprivileged_userns=1).
Next, in order:
(1) Linux system mode: TUN with only the /48 route (CAP_NET_ADMIN once), the same service gate
in front of the host, tested in network namespaces; (2) opt-in `*.sol` resolver; (3) Android
VpnService consent; (4) real devices on separate networks with the manager off (issue 7): the
release gate for replacing Tailscale. In APV's latest Devices screen, Homelab is marked Anchor; the real-device gate still needs to be run.
Open for APV: the proxy refuses everyone on macOS (no same-user check there yet; `sol nc`
works); decide whether to add a socket-owner lookup for macOS or a proxy password.

**Beta 8 implementation gate (APV): ship working Solnet, not a partial preview.** Do not defer Linux system routing, `.sol` name resolution, Android VPN routing, or access to explicitly published Sol services from ordinary SSH/Git clients. Keep it opt-in and smoke-test the shipped path. APV will do the broader real-device testing during the beta; the full device matrix is not a pre-release gate.
- [ ] Finish opt-in Linux system routing and `.sol` resolution plus the opt-in Android VPN flow described above. Verify normal SSH/Git clients can reach an explicitly published Sol service by name, without per-app proxy configuration in system mode. Keep the existing service access boundary.
  **Status 2026-12-13: all three routing modes and the resolver are implemented** (ca96879 core,
  93b62e1 daemon + Linux sol0 + Android node side, and the commit adding android/ SolnetVpn and
  the Settings > Devices "System routing" switch). Checks: make check green; make browser-test
  171 (headless Chromium via a wrapper for browsertest's Firefox flags); android/test/run.sh 5
  suites; `GOMAXPROCS=2 go test -race -count=10 -run TestSolnet ./internal/e2e/` green.
  **Shipped-path smoke, Android emulator (x86_64 debug APK, Android 14, real VpnService TUN):**
  a desktop node (user mode, direct transport) published a throwaway repo through `git daemon`
  on 127.0.0.1 as `sol service add git`; the phone node joined it, Solnet on, System routing on
  through the real consent dialog. From the phone's shell: `ping6 desk-….sol` resolved through
  the system resolver to the Solnet resolver and answered; the git protocol over `nc` returned
  the fixture's exact head for refs/heads/main; desk's non-service UI port was refused; IPv4
  and normal names still worked (forwarded). tun0 carried only the /48 and the device address.
  Switching it off removed tun0 and every route; the .sol name and the service then failed and
  normal networking stayed. Found and fixed by that run: the emulator node is linux/amd64 (router
  chosen at run time now), and a v6-only VPN blocked IPv4 for every app (allowFamily).
  **Blocked here: Linux sol0 on a real kernel.** This VM has no CAP_NET_ADMIN and unprivileged
  user namespaces are disabled (kernel.apparmor_restrict_unprivileged_userns=1), so neither a TUN
  nor a network-namespace test can run. Covered instead by the e2e test with an injected router
  and TestRouteConflict; without permission the status says exactly
  `sudo setcap cap_net_admin+ep <sol binary>` and user mode stays (checked live).
  **Next action (APV, desktop, 5 min):** `sudo setcap cap_net_admin+ep $(command -v sol)`, restart
  Sol, `sol do sol.solnet.set --system on`, then from a plain shell `ssh <device>.sol` and
  `git ls-remote git://<device>.sol/<repo>` against a published service; then `--system off` and
  check `ip -6 route | grep fd` is empty and `resolvectl status sol0` is gone. Not tested
  anywhere yet: Android onRevoke (another VPN taking over), arm64 phone, macOS (not built).
- [ ] **During the beta (APV):** On the actual desktop build and Android APK, use paired devices on separate networks with the manager off. Verify private naming, SSH and a small Git fetch against a disposable repo, reconnect, and no access after a service is revoked or Solnet is switched off. Verify Android consent and that turning Solnet off restores normal networking. A directory screenshot or one successful ping is not a passing result. Keep Tailscale available until this passes.

## Android: Solnet VPN state and normal internet access (beta 9)

- [ ] Physical-phone report (2026-12-14): turn Solnet and its VPN on, switch Solnet off (VPN stops), then turn Solnet back on. VPN toggle shows on, but the VPN is not running. With the VPN active, normal internet over Wi-Fi did not work; Android also showed Always-on VPN. Root cause not verified.
- **Physical retest, 2026-12-14:** Brave on Android opened the laptop’s shared wave demo by its .sol name on port 3333 with Solnet VPN active, after a Solana Name Service prompt. A fresh public lookup for google.com in Brave reported DNS could not be found while the existing voice call continued. APV also confirmed that after hanging up they could not start a new ChatGPT voice call with routing still on, despite the existing call surviving VPN activation. Test fresh connections, not just existing sessions, across apps. Investigate public DNS and connection setup through the Android VPN; neither the root cause nor a UDP/TCP-specific failure is established. Private service access passed; ordinary browsing failed. Compare a fresh public URL in Brave and Vanadium with routing on and off; distinguish public DNS from reachability and browser-specific handling. The prompt is not evidence that Solana resolved the demo.
- **VPN on/off comparison (same phone):** With routing enabled, the private wave demo on port 3333 loaded but felt slow, Google timed out in Vanadium, and Discord could not refresh chats. Discord refreshed normally once Android routing was turned off. X appeared to work but was open before routing was enabled, so do not count that as a fresh connection check. Keep the private-service latency observation separate from the public connectivity regression; no cause or timing measured.
- Show the actual VPN connection state, not just the saved preference. When Solnet is off, turn off and disable its app-routing control. Re-enabling Solnet must either genuinely reconnect if preference and consent allow it, or show Off with an explicit way to connect. Handle Android revoke, takeover by another VPN, and failed startup.
- Keep Android app routing opt-in and split-routed. Check Android Always-on / Block connections without VPN and the DNS path separately, and do not present Always-on as required. On a physical phone, verify public DNS and HTTPS on Wi-Fi and cellular with routing on and off, and after a network change; verify a published .sol service works only when expected. No changes to service authorization.
- Use distinct labels and short examples: Solnet is private networking between your own devices; Android app routing (VPN) lets ordinary apps reach .sol services without a proxy; Sol Tunnels share a specific service with a contact. Update the Android README's outdated VPN-permission wording and explain that normal internet is not sent through a Sol exit node.

## Beta 9: Solnet device status needs manual refresh

**v0.3 sweep (2026-12-13, commit with this note):** not reproduced on the daemon side. New
`TestSolnetDevicesStatusIsPushed` follows the admin event stream (what the Devices page
listens to) while a sibling turns Solnet on, off and on: each transition arrives as a pushed
`status` event that agrees with `sol.solnet.status` (20/20 with -race, GOMAXPROCS=2). Home
refetches status on every `status` event (EVENT_KEYS), newest load wins. So the refresh APV
needed is not explained by missing pushes between two current nodes.
- Still possible, unverified: a beta 7/8 peer (Homelab) with different stream behaviour, the
  desktop page's event stream silently dead (no reconnect visible), or Homelab really had
  Solnet off. Next (APV): with Devices open on the laptop, toggle Solnet on Homelab via
  `sol do sol.solnet.set --state off|on` and watch the row; if it lags, open the browser
  console and check whether `/admin/v1/events` is still connected.

## Beta 8: final physical smoke results

- APV reports SSH to Homelab over the Solnet user-mode path also worked while the client was
  on a VPN, sufficient for this beta. This does not verify plain SSH with system routing,
  Android VPN routing or automated reconnect/failover. APV also reports Raychat receiving with
  the phone asleep, Raypass vault recovery, and Notes syncing in both directions.
- **Beta 9: mobile Solnet settings text was clipped. Fixed (commit with this note).** The
  "Solnet on this device" description was the one row without `wraps`; device rows now reflow
  their Copy buttons, names wrap, and long `.sol` names and addresses break inside `<code>`.
  home-dev now serves a Solnet status with a long host name; headless Firefox screenshots at
  320 and 360 px show every text wrapped and every switch on screen. Next (APV): check the real
  APK at the largest Android font size.
- Wi-Fi Direct and BLE physical smoke checks are still pending. Treat them as local transport
  checks; if the status doesn't prove which transport carried the transfer, record the path
  as unverified rather than treating an ordinary LAN sync as a pass.

## Android: Share to another app

**Physical Android beta 8: online-only browse and open passed (APV).** The phone showed the Sol
files without downloading them all first, and APV opened one. Whether other files stayed
online-only after opening it was not verified.
**Physical Android share-sheet handoff passed to an email composer (APV).** Sol Files’ Share
to another app attached the selected file in the email app. No send or byte-level comparison
was reported. The first destination attempt did not work; its cause was not established.

Beta 8 bundle pins (2026-12-13): Files `0f73c1a`, Notes `dc5005b`, Tasks `a623f75`,
Calendar `635c4a2`. All are the checked upstream heads. Calendar was already pinned. Notes includes
voice memos and the quieter UI. Tasks includes range selection and the quieter UI. `make check`
passed. Chromium passed all 208 browser cases at 1200×900. Firefox reported focus restoration in
Notes' hidden iframe and a Files marquee-scroll assertion. The Android 14 x86_64 debug APK used
the committed module pins and guest loopback port 18764.
The Files menu opened the native chooser, and a separate fixture app received the exact CSV
bytes as `text/csv`. The current DocumentsUI rerun stalled before opening the selected file.
Repeat the focused-file and untouched-sibling check on a stable guest or a phone.

Bridge: `SolAndroid.shareFile`, `SharePolicy` and `ShareProvider` (android/). The Go half is
Files' `files.share_app`. The original bridge smoke ran on an x86_64 Android 14 emulator (debug APK = this commit's android/ plus a local go.work to sol-files 0f73c1a, never
committed): system picker (DocumentsUI) lists nested online-only and empty folders, opening
QA/Nested/one.txt returned identical bytes and the sibling stayed local=false; Share to another
app handed a CSV (text/csv) to a receiver app with identical bytes, cancelling the chooser left
only the one bounded copy in cache/share, an unreachable source gave a clear error and no
chooser, a second file (same dir, other dir, OpenProvider cache, a `..` path) was SecurityException
for the receiver. make check passes; make browser-test PASS 171 in 8 suites; android/test/run.sh: 5 suites pass (SharePolicyTest new). Not tested: a real
offline peer (emulator cannot fake one: the source was simulated by deleting the blob), a real
phone, arm64. Manual phone checks: share a large online-only file over a slow link and watch the
progress toast; share to Gmail/Drive/Messages and check the attachment name and bytes; dismiss
the chooser and re-share; share with Sol offline.

## Test hygiene

- **Bundled Raygent ignores the data directory's `files`:** a temp daemon started with
  `--files <tmp>` logged `/home/apv/SolDrive/Raygent/config.toml` (it reads `$HOME/SolDrive`).
  Nothing was written there (checked 2026-12-12), but until fixed, run manual daemons with a
  temporary `HOME`. Fix in raygent (use the files path Sol passes) and pin it.

`ubudev` (localhost:7777 on APV's VM) is APV's live node, paired as a contact: never run tests
against it. Use temp data dirs and `SOL_NO_BROWSER=1`.

## CI: intermittent failures

Prove a fix with `go test -race -count=50` (also `GOMAXPROCS=2`); never by relaxing an
assertion or timeout alone.

ML-DSA under `-race` slows every test that signs a lot; prefer waiting for a real condition
over raising the 15 s `eventually`.

## Raygent as an external Sol app

**Release rule:** Do not bundle, vendor, or pin Raygent into Sol releases, starting with beta 8. Raygent ships separately; Sol only discovers and launches it.

- [ ] **Bundled Raygent retired in source (2026-12-13, commit with this note).** `internal/builtins`
  no longer has raygent; the go.mod pin (and BurntSushi/toml, x/term with it) is gone; Makefile and
  CI no longer test raygent/builtin. On upgrade, `retireBuiltins` removes only a registration that
  still says `builtin:raygent`, so Raygent's APK or package can register under its id;
  `appdata/raygent` (chats, settings) is never touched (`TestRetiredBuiltinKeepsData`,
  `TestRaygentIsNotBundled`). Raygent 5fbb380 reads those desktop settings from there. Still to
  prove (emulator, then APV's phone): beta 7 → this build keeps startup, pairing and data; the
  Raygent APK connects (its dial scope, raygent 1420d5f), appears once in the launcher, opens a
  laptop chat and sends a harmless prompt. Android caveat: phone-local chats of the bundled copy
  stay in Sol's app data, unused by the APK (Raygent TASKS, transition).
- [ ] Follow the existing external-app discovery and launch path used by Raypass and Raychat for Raygent's separately installed Sol-connected APK. Voice and native microphone handling belong to Raygent, not Sol Mobile's WebView. Remove the built-in registration, dependency pin, and bundled release checks. Verify external launch, pairing, phone-to-host chat, and upgrade continuity without duplicate entries; preserve old user data and document migration. See [Raygent distribution tasks](https://github.com/apv022/raygent/blob/master/TASKS.md#distribution-separately-installed-sol-native).

## Notes voice memos in the Sol bundle

- [ ] Beta 8 priority: exercise [native Notes recording](https://github.com/apv022/sol-notes/blob/main/TASKS.md#beta-8-native-notes-voice-memos-on-desktop-and-android) on the actual desktop shell and real Android APK. Verify narrowly scoped microphone permission, stop/review/attach/play, and playback after sync in both directions. Use the existing Android microphone wiring on main; fix any desktop shell permission or secure-context gap found. No separate recorder or import counts as a pass.

## Verify on real devices

- Android Notes voice memos: deny microphone access, then allow it, record, review,
  attach, reopen and play back on both devices. Check cancellation on navigation.
- Android Calendar Day and Week: scroll, swipe, long-press and drag to create,
  move and resize. Verify Done restores scrolling and changes sync.
- Sibling devices without the manager (fix/offline-siblings): three devices, manager off,
  transfers both ways over a phone hotspot.
- Bluetooth LE early link and Wi-Fi Direct: two Android 10+ phones.
- The bundled default apps in the Android build and external Raygent discovery/launch.

## Post-quantum follow-ups ([design/PQ_IDENTITY.md](design/PQ_IDENTITY.md))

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
- **Virtual network (Tailscale-like):** Solnet user mode is built; system mode next (§Solnet).
- **Agent:** design draft in design/apps/AGENT.md with four open questions for APV (name/repo, web
  tools in v1, default key scope, voice). Build only after APV answers.
- **Music sharing app:** APV wants it next after the agent. Goal: peer-to-peer Spotify alternative; see the design checklist below.
- **Profile:** the app API has no avatar field yet (note in API.md).

## Peer-to-peer Spotify alternative (after Raygent)

The product is a peer-to-peer music service that can replace Spotify for daily listening, not a SolDrive file player. Reuse Sol's SDK, sharing, and transport underneath; discovery and playback are first-class music experiences.

- [ ] Design opt-in public artist pages and a discoverable distributed catalog for authorized releases. Listeners can discover and play music from artists they do not already know, without pairing individually or browsing a filesystem. Keep private releases private and no auto-resharing from listeners.
- [ ] Build the everyday listening experience: artist/album/track search, release pages, follow, playlists, liked tracks/library, queue, background playback and lock-screen controls. Support opt-in artist/anchor hosting for catalog and track availability without introducing a mandatory central media host.


- [ ] Build a separate Sol SDK app with a Go backend and small HTML/CSS/JS player. Add native audio controls for mobile background playback. Artists publish authorized recordings and metadata in a Sol feed and share it explicitly through existing Sol sharing. Keep the original FLAC or supported audio/video file immutable and content-addressed; no new peer transport or central upload service.
- [ ] Use Sol blob Range reads for playback, seeking and resumable buffering. Preserve the lossless original over Tor. If the connection is too slow, offer “buffer first” or an optional separately published smaller listening copy with a clear quality label; do not silently transcode. Test an interrupted slow transfer and an offline source; consider artist-selected anchors for availability.
- [ ] Separate playback cache from ownership: use a bounded local cache, offer “Keep offline” and “Save original to SolDrive,” and let stream-only mode evict unpinned cache after listening. Only app-owned temporary data may be evicted; never touch user library files or automatically re-share downloads. Explain that revoking sharing stops future fetches but cannot recall copies listeners saved.

## Peer-to-peer marketplace (future app)

- [ ] Design a Facebook Marketplace alternative, not eBay: sellers publish signed listings, peers index them for discovery, and buyers message sellers directly to arrange pickup or shipping, including international shipping when the seller offers it. Advertise rough location or shipping regions and terms publicly; share exact addresses privately. The app does not custody funds, verify shipment, arbitrate disputes, or promise refunds or reimbursement.
- [ ] Use reputation tied to persistent Sol identities. Start with signed reviews from both parties to a mutually acknowledged deal, with clear labels for what is and is not verified. Explore rate-limited proof of work as optional friction against bulk review accounts, not as evidence a deal happened or a reason to weight a wealthy miner's review more. Use signed deal-linked reviews, history and anti-collusion signals to make reputation legible. Keep ratings advisory, and allow blocking/hiding listings. Escrow, shipping enforcement and marketplace growth strategy are out of scope for the first prototype.
- [ ] Make Raynits the first-class payment integration when its wallet and network are ready; offer Bitcoin and Monero as optional direct payment methods. Keep payments between peers through their own wallets, with an explicit amount/address confirmation and no automatic conversion, custody or required escrow. Prototype listings, chat, pickup or shipping terms, and reputation without real funds first. Disclose non-custodial limits without treating that disclosure as a blanket legal waiver.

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
   cc15c0a for beta.7), then `gh release create v0.2.0-beta.N -R apv022/sol-mobile --target main` with the
   same APK and its SHA256SUMS. Both repos use the same version number.
6. Download the published assets back and check them with `sha256sum -c`.

## v0.3.0 bootstrap from 048ef96

Manual Home update offers use GitHub Latest and pinned channel signatures. Files f119c17 and Notes 1fa64ca ship with Sol. Tasks 80ceb5f and Calendar 9e93144 passed browser checks. No persistent peer-sync work.
Passed make check, browser-test, real daemon UI smoke and signed test upgrade 0.3.0 to 0.3.1 through admin check/install. Corruption rejected, detached restart changed PID and kept identity, pairing, config, data and previous executable. Physical SSH disconnect and rollback on a production device remain unverified. Android evidence in android/TASKS.md. Signed candidate sets verified with releasecheck. Follow up on automatic promotion separately.

## Post-publication verification and next-push automation

v0.3.0 db3a095 and generated Mobile f8f5fce are Latest. All four hosted CI jobs passed. Downloaded 8 + 3 assets and rechecked signatures, checksums and byte equality. The released Linux binary used the Home admin endpoints on a synthetic older Raygent manifest to install the real signed GitHub package. A second check reported current.
The owner push workflow skips docs and unchanged trees, checks both drafts before promotion, and uses the existing Android and channel publishers. Local actionlint, bash syntax and packaging checks passed. See the current setup below.

## Patch automation verification

Signed Latest on main accepts stop=check (read-only), draft or publish. Bundle dispatch
resolves canonical app heads, tests the exact module files before the release job and
uses the built-in GitHub token for the pin commit to avoid another push run. Mobile
remains a generated subtree. Both drafts must stage before promotion. GitHub has no
atomic cross-repo promotion, so inspect both releases on interruption and reconcile
a mismatch before another run. Stable tags and drafts reserve patch slots. Stop at .99.
Local make check, Android tests, scripts/release/test and actionlint passed. Downloaded
v0.3.2 passed releasecheck (8 + 3 assets), APKs identical, damaged APK rejected.
GitHub's main-only release environment now contains the verified Android store,
alias, password and both channel keys. APV approved automatic releases without routine
review. stop=check also checks the presence of credentials, never signing or uploading.
Local Firefox passed all 281 tests after pinning the Notes pointer test correction
8a4ce97 (no app payload change). Signed self-update passed on Linux. The CI Solnet
race lost an inbound wake-up during a pending refusal. Reproduced before the fix,
then passed both affected e2e tests 50 times under race with GOMAXPROCS=2, plus
50 deterministic regression runs and make check.

Signed Latest 49964376826 published Sol and Mobile v0.3.3 from 28c99fa after APV
approval. Both APK digests match. Cross-repo tokens are configured through Jan 15,
2027. A qualifying bundle push still needs end-to-end verification.
- [ ] Verify the Pixel flow above with Android confirmation and check the recorder.

Signed Latest now runs the full suite once without credentials. A successful job
passes its run, event, base commit and tested Git tree to packaging. Bundle commits
must have that parent and exactly the tested tree. Mismatch stops publication.
Other callers without a proof retain the old test path. Run scripts/release/test
with bash for the proof and fallback cases, or stop=check for unsigned hosted
validation. Local make check, Android, 281 browser tests and actionlint passed.

## Android Settings updater verification (Dec 16)

APV installed signed 0.3.3 manually on the Pixel. Its current status cannot prove
an upgrade. Reproduced the three "1 / unknown build version" rows on disposable
Android 14 with the signed standalone APKs and versionless registrations. The
host defaults missing registration versions to "1". Home now refreshes installed
package versions on Check and Install. Only the registered package and original
certificate may supply an Android external app version. Desktop stays unchanged.

Android 14 x86_64 drill using a private TLS feed, isolated publisher and debug
APK signer: Settings → Check → Install rejected an equal code. A higher code
opened Android's source permission and Update confirmation, then upgraded
0.3.4-beta.1 to beta.2 in place. After reopening, configuration, identity files,
marker and all three registered app bindings were intact. Settings read Raygent
0.3.4, Raychat 0.3.0 and SolCrypt 0.3.0 and verified their signed records as
current. Passed make check, Android tests and 281 Firefox tests.
- [ ] Pixel: from signed 0.3.3, check for the next patch inside Settings, install,
  confirm in Android, reopen and verify pairing, settings, data and app versions.
  Still test older standalone APK upgrades and a paired second device.

## VPN and Brave on the Pixel (Dec 16, 9:10 screenshot)

APV confirmed VPN on while Brave stalled at http://archlinux-4d53d408432ff9ac.sol:3690/
with a black page. No final error, route table or listener evidence. Isolated
Android-mode simulated TUN tests returned 200 by private IPv6 and .sol for an
explicitly shared HTTP service. Unshared was unreachable and a stopped listener
reset the connection. No connection to the live host.
- [ ] Confirm active Sol VPN, peer reachability, listener on loopback and explicit
  sharing of TCP 3690. Compare private IPv6 literal and .sol in Brave on the Pixel.

## Local Sol home address

- In the existing Linux same-user SOCKS proxy (remote hostname resolution), open
  `http://home.sol` to reach this device’s localhost Sol UI. It redirects to the
  actual listening port and keeps the existing authentication. TestSolnetHomeProxy checks new daemon sessions with a same-user fixture and optional SOL_TEST_HOME_FIREFOX. No added port or
  change to `localhost:7777` bookmarks. This is not a peer/service name.
- Sol Mobile’s own Home link opens `http://home.sol` entirely inside the shell
  without proxy or DNS settings, and navigates to its authenticated localhost
  UI. External Android browsers still need device validation.
- [x] Direct `http://home.sol/` in Linux Firefox and Links. Enable Solnet and
  System routing with the OS permission, and use the Solnet resolver for .sol.
  A private host-only TCP stack at the resolver address redirects to localhost.
  The ordinary local login checks still apply. A disposable Linux guest with a
  real TUN, proxy disabled and its resolver pointed at Sol verified separate
  browser sessions. Automatic systemd-resolved setup and browser DNS overrides
  were outside that drill. Without .sol DNS, use the localhost UI.
- The local Apps directory reads signed offers from channels already followed.
  Explicitly review the device, publisher and version before installation; a
  changed sequence is refused. A curated default public registry remains open. Add a publisher you trust with its signed channel link
  in the Apps directory or with `sol do sol.apps.follow --link …`.

## Sol mark and tab icon

- [x] Use the single ring and dot for Home, setup, documentation and generated
  web icons. Follow the saved Home accent on load, change and reset, with a
  transparent gold SVG fallback. Verify at 16 px in Firefox and Chromium.

## Android paired app safe area

- [x] Fit paired app WebViews inside system bars and cutouts. Keep local kit pages
  edge to edge and count the keyboard once. Exercise portrait, rotated and keyboard
  insets and check the Gitbox owner links with a disposable paired repository.
- [ ] Confirm the drawer, owner controls and return to Home on a current Android
  WebView with gesture and three-button navigation before claiming device coverage.

## Sol Photos

- [x] Register the separate Photos module, add Android intake in the canonical subtree and cover Files intake, temporary disconnection, retry, thumbnails, ranges and exact replication on synthetic nodes.
- [ ] Include Photos in the next signed Sol desktop and Android release after integration and QA pass, including paired Android background backup, restart, permissions, Wi-Fi, Off, packaging and in-place upgrade.
- [x] Local API 34 Google APIs x86_64 rev 14, emulator 37.3.10 with GPU off.
  Debug replace over v0.3.20 retained paired identity and Nextcloud Import marker.
  Apps > Photos, Android full permission and Camera chooser, JPEG preview, locked
  background scan, Wi-Fi queue and automatic retry, Anchor downtime and app
  restart passed. Off followed by Android revocation left the roll unchanged.
  Nine distinct originals (7 JPEG, 2 MP4) matched SHA-256 on a fresh third
  device paired to the Anchor after shutting down the emulator. No extra copies.
  Go 1.27.5 make check, make browser-test, Android JVM suite passed.
- [ ] Private module 6af3d1428f12 pinned from local bundle. Ensure availability
  before publishing Sol. No release or physical device tests here. Verify limited
  grants, standalone revoke during transfer, power management and signed upgrade.

## Android publisher regression

- [x] Verify cached app and channel identity and signature before persisting
  an Android binding. Exercise background binding during the wrong-publisher
  fixture and ensure only the subsequent genuine offer is eligible.

## Android Home and registered shortcuts

- [x] Keep the Home scroller outside system bars and the IME. Use grouped Android Settings and identify each revocable registration. Populate dynamic and pinned Android shortcuts from registered local apps and authenticated paired directories. Recheck each target after login, including its device and landing path.
- [ ] Verify launcher confirmation, accepted and declined pins, offline restart and hardware keyboard/IME in a physical Android upgrade. Browser bridge fixtures and native policy tests cannot prove launcher behavior.

- [x] Distinguish Pin in Sol from Add to Android home screen. Android Home stores ordered app/device IDs per person and phone. The test with two manually installed hosts also passed through the daemon-served Home in touch Chromium with a synthetic Android bridge. Verified keyboard pin, reload, touch hold and exact paired landing. Native launcher approval remains a hardware check.
- [x] Compare the mobile layout with the UI Kit visual study. Keep app actions alongside wrapped native labels at 320px, tint Settings icons by purpose and align menu icons with their text. Built a debug ARM64 APK with signed Tor inputs. A physical launcher test is still open.

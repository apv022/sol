# Changelog

## v0.2.0-beta.9 (beta)

- Choose a paired device on your own identity for notices. Offline delivery fails explicitly. There is no durable retry queue.
- Home shares appearance with bundled apps and seeds paired devices. Contact device names stay private by default.
- Updated Files, Notes, Tasks and Calendar include the mobile interaction fixes. Person pages can open Raychat.
- SolCrypt can request explicit access to the original encrypted vault feeds. Back up and test recovery before switching. Keep the old app and its data.
- Real phone upgrade, lock-screen routing, vault cutover, microphone and voice remain unverified for this beta.

## v0.2.0-beta.8 (beta)

- **Solnet carries traffic between your devices (user mode).** With Solnet on at both ends, your
  devices reach each other's shared services by `.sol` name or private address over the Sol
  sessions they already have (end to end encrypted, whichever path is best), with no OS
  permission: `ssh -o ProxyCommand='sol nc %h %p' laptop-xxxx.sol`, or an opt-in SOCKS5 proxy
  on 127.0.0.1 (`sol do sol.solnet.set --proxy 1055`, Settings > Devices) for curl, browsers and
  git. Turning Solnet on exposes nothing new: other devices reach only the ports you share with
  `sol service` (`sol service add ssh 22`). Contacts never get Solnet. Every packet is checked
  against the device it came from; turning Solnet off or removing a device cuts its connections
  at once.
- **Opt-in system routing.** Linux can route the private prefix and resolve `.sol` names through
  split DNS. Android can route that prefix through a VPN after consent. Normal traffic does not
  use the Solnet routes. Android emulator smoke passed; physical-device and cross-network
  testing is still open. Keep your existing remote-access path while testing.
- **Android Files:** list online-only files in the system picker and use the native share sheet
  from Files. Notes, Tasks and Calendar include updated layouts and touch controls; the Sol
  switcher is available from their phone headers. Home shows the total behind the inbox preview.
- **Raygent is installed separately.** Sol no longer bundles it. Pair the separate Raygent app
  with Sol to use it. Desktop data is retained in place. On Android, old bundled phone-local
  chats remain in Sol's app data but are not yet visible in the separate APK. Do not uninstall
  Sol or clear its data to move those chats.
- New `sol nc <host> <port>`.

## v0.2.0-beta.7 (beta)

- **Windows runs Sol inside WSL2.** `sol-windows-amd64.exe` is now `Sol.exe`, a small launcher:
  it installs WSL if needed, sets up a private Alpine Linux for Sol, runs the same Linux build
  every other desktop runs, starts it at sign-in, opens it in the browser and shows its
  notifications. No more console windows (beta.6 opened one per app, and they came back when
  closed). Your synced folder is `%USERPROFILE%\SolDrive`; edits made by Windows programs reach
  Sol within about 10 s. `Sol.exe stop`, `Sol.exe uninstall`, and `Sol.exe <command>` for any `sol`
  command. Not on Windows: Bluetooth nearby (WSL has none). The native Windows port is removed;
  apps on Windows run their Linux build. A native beta.6 Windows install is not carried over:
  set Sol up again (restore from your backup words). design/WINDOWS.md.
- **Your devices reach each other without the manager.** Two devices that can't manage Sol used
  to need the managing device online to find each other. Now each one passes on the signed
  addresses it knows for your other listed devices, so they connect directly and reconnect
  after a restart even with the manager switched off. A removed device can't be brought back
  by a stale introduction.
- **Raygent comes with Sol.** The personal agent is now one of the default apps, next to Files,
  Notes, Tasks and Calendar. It starts in a demo mode until you give it a model
  (`sol do raygent.setup`).
- **Default apps live in their own repositories** (sol-files, sol-notes, sol-tasks,
  sol-calendar, raygent), and Sol is built with a pinned version of each. Nothing changes for
  you: same app IDs, data and actions. With them: Calendar works on a phone (move by week,
  drag on a timed grid to create an event, right-click menus), Tasks' date tests run in the
  browser suite.
- **Solnet directory (preview, off by default).** Settings > Solnet gives every device on your
  list a stable private IPv6 address and a `.sol` name (`sol.solnet.status`, `set`,
  `resolve`). Traffic isn't routed over it yet. design/SOLNET.md.
- **Fixes.** A Bluetooth LE link that arrives just as Sol starts is kept instead of dropped.
  Last-seen times are saved before Sol stops and never move backward. Nothing writes to the data folder after Sol stops (a sync in flight could, and Tor could report ready after it was stopped). Built with Go 1.27.5 and
  golang.org/x/net 0.64.0 (security fixes in net/http, HTTP/2 and encoding/json).

## v0.2.0-beta.6 (beta)

- **Post-quantum signatures: every key is ML-DSA-87.** Device, person, recovery, agent and app
  channel keys are now ML-DSA-87 (FIPS 204, NIST's highest level); Ed25519 is gone from Sol's own
  keys. Together with the post-quantum encryption below, nothing Sol signs or sends rests on
  elliptic curves any more (Tor's own onion keys are Tor's). This is protocol version 4: older Sol
  versions cannot connect. **Your data comes along:** the first start upgrades the data folder in
  place: same name and device name, your synced folder, settings, theme, notes, tasks and
  calendars stay; the old identity is kept in `pre-pq/`. Redo by hand: pair your devices and
  contacts again, make new agent keys, follow app channels again, write down your new backup
  words. `sol status` and Settings show what is left.
- **Post-quantum encryption, on every connection.** Sol now encrypts each connection end to end
  itself, with keys from a hybrid X25519 + ML-KEM-768 exchange that the devices' signatures
  cover, whatever carries it (direct, WireGuard, Tor, Bluetooth, Wi-Fi Direct). Traffic recorded
  today stays unreadable to a future quantum computer. **This is protocol version 3: older Sol
  versions can no longer connect, so update all your devices (desktop and Android) and tell your
  contacts to update too.** 
- **Make another device an admin.** Devices > a device > Can manage Sol (or `sol do
  sol.devices.set --device phone --admin on`): it gets the person key over the encrypted session and
  can then add and remove devices and change your profile. The device must be online. Turning it
  off again makes it drop the key.
- **`sol ssh [user@]person`.** SSH into a contact's computer through Sol, with no open port or
  public address. They allow it with `sol service add ssh 22 --with you`; their own sshd still
  decides who may log in. The host key is remembered per person.
- **Inbox: Dismiss works, and Clear all.** Dismiss on a notice used to deny it instead of
  removing it, so it stayed. Answered approvals can be dismissed too, and Clear all (`sol inbox
  clear`) removes every notice and answered approval (open approvals stay).
- **"Last seen" for people.** A contact who is offline now shows when they were last connected,
  and that survives a restart (it was never filled in for people and was lost on restart).

## v0.2.0-beta.5 (beta)

- Linux: ignore netlink address notifications that only refresh IPv6 preferred/valid lifetimes,
  avoiding unnecessary Tor restarts when the usable addresses have not changed.

## v0.2.0-beta.4 (beta)

- **Your name and picture.** Settings has a profile card: change your name or picture, and your
  devices and contacts see it. Anonymous contacts get your name but never your picture. A phone
  passes the change to the device that set Sol up, so that one must be online.
- **Nearby: devices on the same network find each other.** Your devices and your buddies'
  devices on one Wi-Fi or LAN now connect directly even when their addresses changed while they
  were apart, or the internet is down: each sends a small private beacon that only they can
  recognise (nothing in it identifies you to anyone else; anonymous contacts never see it).
  `sol do sol.nearby --state off` (or `sol transports disable nearby`) turns it off; `sol
  transports list` shows it.
- **Steadier connections.** When Sol moved a connection to a better path (from Tor to a direct
  link, say, or when two devices dialled each other at once), everything open on the old one was
  cut: a shared service's tunnel, a file download, a sync. Those now finish on the old path while
  new ones use the new path.
- **Wi-Fi Direct (Android, off by default):** two phones link with no Wi-Fi network or mobile data
  at all, privately (only your devices and contacts recognise each other). Settings > Advanced >
  Transports > Wi-Fi Direct. Needs Android 10 or later.
- **Bluetooth (Android, off by default):** phones find your nearby devices over Bluetooth LE even
  with Wi-Fi off (and start Wi-Fi Direct when both have it), and when nothing else connects, notes,
  tasks and profiles still sync over a Bluetooth link, slowly; files wait for a faster link.
  Settings > Advanced > Transports > Bluetooth. Needs Android 10 or later.
- **Public onion services in the Sharing page:** host a local port on Tor, copy its address,
  remove it.
- The "It is a website" switch in "Share a service" was squashed under its label.
- Switching themes quickly could leave the previous theme showing, or put back an earlier
  setting.

## v0.2.0-beta.3 (beta)

- `sol start` printed `UI: http://localhost:0/` when the UI hadn't opened yet; it now waits for it.
- A setup that found port 7777 taken (often by the old proof of concept) used a new random UI port
  on every start, breaking bookmarks and installed web apps. Sol now takes 7777 when it's free,
  and otherwise keeps the port it got.
- `sol autostart on` replaces the old proof of concept's start-at-login entry (it stops it first)
  instead of refusing with "set up for another data directory".
- Port sharing: a person could miss a service you shared right after pairing. Two offers in
  flight could arrive out of order and the older (without the service) won; offers are now
  numbered and an older one never replaces a newer one, and a failed push is retried on the
  current connection.
- **Files: Trash and version history.** A delete anywhere (the Files app, `sol do files.delete`,
  `rm` in a terminal, on any of your devices) now goes to a Trash that every device shows the
  same: restore it (folders too), or delete it forever. Earlier contents of a file (edits, syncs
  from another device, merges) are kept as versions you can download or restore. Kept 30 days and
  10 versions per file by default (`sol do files.trash_settings`). "Delete forever", emptying the
  Trash and expiry free the disk space on every device, the always-on one included.
- **Connected Android apps in the Apps grid.** Raypass and other apps that connected to Sol on
  your phone show next to Files and Notes with their own icon, and open when you tap them.
- **Public onion services.** `sol do sol.onions.host --name blog --port 8080` publishes a local
  port at a fixed `.onion` address anyone can reach (Tor must be on); `sol.onions.remove` takes it
  down and deletes the address for good. Sol's own ports can't be published.
- **Notes:** a tap below the text of a short note starts editing (on phones it did nothing). A
  note started with "New note" is no longer saved as `Untitled.md`: leaving it names the file
  after its first heading. `sol do notes.tidy_names` renames the `Untitled*.md` notes you already
  have. The Notes app no longer checks for changes every 3 seconds; changes are pushed to it.
- **App icons** have readable contrast (the white glyph on the lime and cyan icons was barely
  visible), a bolder glyph and one distinct colour per app.
- **Security: approvals no longer keep secrets on disk** (#4). When an agent's call needed your
  approval, its arguments and the action's output stayed in `inbox.json`. Now only a digest and
  the outcome are kept; the output is handed to the waiting app or agent once, from memory. Apps
  can mark arguments `"secret"`, shown as `••••` when you approve.
- Agents: Sol's own actions (turning a transport off, hosting an onion) now ask for your approval
  in the Inbox when an agent calls them, like every app's actions; before, agents skipped it.
- Sol starts when port 7777 is taken by another program (on a free port for that run) instead of
  stopping.
- Sharing: a device of a contact's that was behind could take back a share their other device
  had just made; share announcements are now versioned.

## v0.2.0-beta.2 (beta)

- **Android: folders are online only by default, as designed.** Files never learned it was
  running on a phone, so phones downloaded every folder. Now a phone keeps only `Notes/` (Notes
  reads it from disk) plus folders you choose with "Keep on this device"; everything else is
  fetched when you open it. Files already downloaded stay until you set that folder to "Online
  only".
- Test reliability on macOS and Windows CI runners; sol-mobile README images and a note that
  Android pull requests go to apv022/sol.

## v0.2.0-beta.1 (beta)

The first public release of the rebuilt Sol. It replaces the earlier alpha (v0.1.0-alpha.6, a
Tor-only proof of concept for connecting your own machines) and is **not compatible** with it:
the wire protocol is new (v2), and identities, pairing and data are different. Install fresh.

Tested by its author on Linux, an Android emulator and an Android phone. No iOS. macOS and
Windows builds exist and pass the test suite but are lightly used. No independent security review.

### Core

- One identity per person with any number of devices: a person key, device keys and certificates,
  revocations, and a 24-word backup that restores who you are on a fresh device.
- Several transports at once with path ranking: WireGuard direct (NAT hole punching), TLS direct
  and Tor (bundled). A mutual handshake with identity bundles, then a stream mux where either side
  can open streams; liveness and self-healing of peer links.
- Pairing by link or QR code, for people and for your own devices ("Add to my Sol").
- Anonymous contacts: Tor only in both directions, never learning your address.
- Feeds (signed, replicated append-only logs with CRDTs) and blobs (chunked, range requests,
  multi-source) shared with your devices and the people you choose.
- Port sharing: share a local service with a person, open theirs on a local port.
- Setup, restore and removal in the browser. No accounts and no servers of Sol's own.

### Apps

- **Files**: a synced folder (`~/SolDrive`) with a watcher, keep-on-device or online-only folders,
  conflict copies and three-way merge for text files, sharing folders with people (read or
  write), send files to a person (one approval in their Inbox, saved under `Received/<name>/`),
  and a swipeable viewer for images, video, audio and PDF.
- **Notes**: Markdown files with live preview, `[[wiki links]]`, backlinks, tags, full-text
  search, checklists and images.
- **Tasks**: lists, due dates, repeats, flags, subtasks, quick add, reminders, shared lists,
  Markdown checklist import and export.
- **Calendar**: day, week, month and list views, time zones, repeating events, alerts, shared
  calendars, invites, `.ics` import and export.
- One design system across apps (light, dark, accent, density, wallpaper, themes), a Sol home
  with People, Devices, Inbox, Sharing and Settings, and every app installable as a web app.

### Android

- The full node in the APK (`arm64-v8a`; an `x86_64` build for the emulator), Tor included.
- Setup, add to my Sol by QR code, restore from backup words; the synced folder appears as "Sol"
  in the system Files app and every file picker; share text and files to Sol.
- Apps as their own tasks with launcher shortcuts and "Add to home screen".
- Local notifications (no push service, no Google Play services) with Approve and Deny.
- Optional: your Sol calendars in the phone's calendar apps (Etar, Fossify Calendar, any app that
  reads Android's calendar storage), both ways, through a local account and sync adapter; no
  Google account. Off until you turn it on in Calendar's menu.
- Edge-to-edge UI, PDFs in the system viewer, reconnection on network changes.
- Other Android apps can become Sol apps: they ask to connect (`app.sol.action.CONNECT`), you
  approve their permissions on a native screen tied to their signing certificate, and they get
  their own revocable key for the app API (Settings, Connected apps).

### Desktop

- `sol` starts in the background and returns; `sol stop`, `restart`, `logs`, `autostart`,
  `version`; the first run sets itself up and opens Sol signed in.
- `sol open <app>`, app-menu entries per app on Linux, installable web apps.
- Local desktop notifications for Inbox items (`notify-send`, `osascript`, Windows toast) and a
  read-only `.ics` subscription file per calendar for desktop calendar apps.
- `install.sh` for Linux and macOS (checksum verified, restarts a running Sol after an upgrade).

### Agents

- Every action of every app is scriptable: `sol do <app>.<action>` with `--json`, `--dry-run` and
  generated `--help`.
- Scoped agent keys (`sol agent new|list|revoke|renew`, also in Settings) and Inbox approvals for
  destructive actions and for sending files.
- `sol events` streams Inbox and app events; no polling anywhere.

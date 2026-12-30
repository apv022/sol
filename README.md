<p align="center"><img src="docs/media/logo.svg" width="96" alt="Sol logo"></p>

<h1 align="center">Sol</h1>

<p align="center"><b>Your own private network of devices and people, with slim apps on top.</b><br>
Files, Photos, Notes, Tasks and Calendar, synced directly between your devices and the people you add.<br>
No central accounts or hosted storage, with actions scriptable by you or an agent.</p>

<p align="center">
<a href="https://github.com/apv022/sol/actions/workflows/ci.yml"><img src="https://github.com/apv022/sol/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://github.com/apv022/sol/releases/latest"><img src="https://img.shields.io/github/v/release/apv022/sol?include_prereleases&sort=semver" alt="release"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" alt="License: Apache-2.0"></a>
<a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/apv022/sol" alt="Go version"></a>
<img src="https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows%20%7C%20Android-lightgrey" alt="Platforms: Linux, macOS, Windows, Android">
<img src="https://img.shields.io/badge/status-beta-orange" alt="Status: beta">
</p>

<p align="center">
<a href="https://solarae.io/sol/">Website</a> ·
<a href="https://solarae.io/sol/docs/">Docs</a> ·
<a href="https://github.com/apv022/sol/releases/latest">Download</a> ·
<a href="https://github.com/apv022/sol-mobile">Android app</a> ·
<a href="CHANGELOG.md">Changelog</a>
</p>

Sol connects your own devices and the contacts you explicitly add (WireGuard, TLS or Tor),
without a central account or a Sol-operated storage server. Built-in Files, Photos, Notes, Tasks and
Calendar use the owner's synced data; optional apps run on your computers and can be opened from eligible paired
devices. Every app action is also available to a script or AI agent through scoped permissions.
An always-on computer can keep your files available when other devices are asleep, but it is
optional. A paired computer that hosts an app is still your computer, not a public app server.

Open **Apps → Your apps → Sol Nostr** for the personal Nostr reader and publisher. It starts offline. Choose your relays and a compatible external signer before publication. Your Sol identity and contacts stay separate. Pin the app in Apps for a Home shortcut. [How Sol Nostr is bundled](design/BUNDLES.md#sol-nostr).

**A trip across three devices.** Pin apps from **Apps → Your apps**, open the Lisbon checklist in Notes and compare the itinerary with Calendar. The Inbox keeps pending requests in view.

<p align="center">
<a href="docs/tour/sol-home-dark.webp"><img src="docs/tour/sol-home-dark.webp" alt="Home with six pinned apps and two approval requests" width="75%"></a>
<a href="docs/tour/sol-phone-home-dark.webp"><img src="docs/tour/sol-phone-home-dark.webp" alt="Sol Home shortcuts at phone width" width="21%"></a>
</p>

<p align="center">
<a href="docs/tour/sol-notes-light.webp"><img src="docs/tour/sol-notes-light.webp" alt="Trip checklist with Markdown preview" width="48%"></a>
<a href="docs/tour/sol-calendar-light.webp"><img src="docs/tour/sol-calendar-light.webp" alt="A week of plans" width="48%"></a>
</p>

*Sol 0.3.42 in Chromium with fictional contacts and files. The local build uses loopback TCP for app connections. [See the full tour](https://solarae.io/sol/).*

> **This is a beta.** It is tested by its author on Linux, an Android emulator and
> an Android phone. There is no iOS app. macOS builds exist but are lightly tested; Windows runs
> the Linux build inside WSL2 and is tested in CI.
> See [Status](#status-and-limitations).

## Install

### Linux and macOS

For Linux or macOS on x86-64 or arm64, use `curl` and `sha256sum` (or `shasum`).
Download the installer into an empty directory and review it before running it:

```sh
curl -fsSL https://raw.githubusercontent.com/apv022/sol/main/install.sh -o sol-install.sh
less sol-install.sh
sh sol-install.sh
```

This trusts the installer and release checksum list from the project's GitHub repository. The
script downloads the `sol` binary for your machine (Tor is built in), checks it against the
release's `SHA256SUMS`, puts it in `~/.local/bin`, adds that folder to your `PATH` where needed,
and starts Sol. It doesn't need a GitHub CLI or sudo for the ordinary personal install. Open a new terminal
afterwards and plain `sol` works.

The first `sol` sets everything up: it names you after your OS account, creates your synced
folder `~/SolDrive`, starts in the background and opens Sol in your browser, already signed in
(on a fresh machine you get the setup page first: Start new, Add to my Sol, or Restore).
Sol also appears in your app menu.

For Linux **Internet via Anchor**, see [system service setup](design/LINUX_NETWORK.md).
The signed Linux build with `sol network-install` includes the service.
A single administrator setup selects the desktop or Anchor role. Managed
installs also update through that command.

Options: `SOL_VERSION=<tag>`, `SOL_BIN_DIR=<dir>`, `SOL_NO_PATH=1`, `SOL_NO_START=1`,
`SOL_REPO=owner/name` (see the top of [install.sh](install.sh)). Release assets are named
`sol-<os>-<arch>` and listed in `SHA256SUMS`.

### Windows

Sol runs on Windows 11 (and Windows 10 2004 or later) inside WSL2, Windows' built-in Linux.
Download `sol-windows-amd64.exe` from the [releases page](https://github.com/apv022/sol/releases)
and run it. It installs WSL if needed (Windows asks for permission, then a restart), sets up a
small private Linux for Sol, starts Sol at sign-in and opens it in your browser. Your synced
folder is `%USERPROFILE%\SolDrive`. `Sol.exe stop` stops it, `Sol.exe uninstall` removes it, and
`Sol.exe <command>` runs any `sol` command (`Sol.exe do files.list --json`). No Bluetooth nearby
on Windows (WSL has no Bluetooth). Details: [design/WINDOWS.md](design/WINDOWS.md).

### Android

Download the APK from [apv022/sol-mobile releases](https://github.com/apv022/sol-mobile/releases)
and open it (allow installs from your browser or file manager when Android asks). See the
[sol-mobile README](https://github.com/apv022/sol-mobile#readme) for the first run.

## Explicit updates from a local shell

Run these on the machine whose installation you want to change, including over SSH.
A CLI needs a build containing the update command first. An older installation
cannot gain the command by invoking it. Use the existing verified distribution
path for that first upgrade. No new background task, peer update or sudo is involved.

On any eligible desktop host, run `sol update --apps --check` to check signed release metadata
without downloading app bundles. Run `sol update --apps` to apply eligible
updates. Both the CLI and running daemon need this feature. After upgrading Sol
itself, restart it when safe before using these commands.

Each run takes one inventory of this daemon's installed apps. It uses the latest
verified offer from each app's pinned, followed channel or owner-approved
release repository. It never
follows a channel, installs a missing app, changes automatic update policy or
updates Sol itself. Updates can restart the affected app. Review permission
changes separately. A rollback holds the rejected sequence. Built-ins are
informational. Skips and failures leave a nonzero exit after the other apps
have been processed. An available update alone is a successful check.

Use the [SDK publisher guide](design/APP_PUBLISH.md) for a one-command signed
first install, publisher setup and Android registration. Use [reviewed adoption](design/API.md#moving-a-direct-installation-onto-a-followed-publisher)
for a direct installation once its compatible signed offer is available.
Gitbox uses app ID `git` and needs that publisher offer. The RayTube 0.1.1 GitHub
bundle attestation does not provide the signed Sol channel record, so use its
verified installer. Ares updates here from its first signed release, 0.1.41. Managed RayTube Studio
is skipped to protect its custom data directory and paired-device allowlist.

| Installed component | Local update path |
|---|---|
| Sol on Linux or macOS | `sol update --check`, then `sol update`. Run `sol restart` when safe. SSH over Sol can disconnect. Reauthorize Linux System routing in Devices if needed. |
| Files, Photos, Notes, Calendar, Tasks, Sol Nostr | Ship with Sol. Use `sol update` and restart. |
| Standalone Raygent | `raygent update --check`, then `raygent update`. This checks the raw binary against the signed checksum list. |
| Standalone Ares or RayTube | `ares update` or `raytube update` with optional `--check`. These require a current GitHub CLI with access to the official attestation and matching release commit. RayTube is Linux-only. |
| Installed Sol bundles for Raygent, Raychat, SolCrypt, Ares | `sol update --app raygent --check`, then `sol update --app raygent`. Substitute `raychat`, `solcrypt` or `ares`. Uses the running local daemon and the same signed offer as Settings. Does not update separately unpacked launchers, browser extensions or native messaging hosts. |
| Other followed packages, including Gitbox (app ID git) when channel-installed | `sol do sol.apps.updates` then `sol do sol.apps.update --id git` only for a listed offer. For local bundles without a channel use their original verified bundle installer. Ares and RayTube standalone updates leave the Sol bundles alone. |
| Sol Mobile and other APKs | Use the existing signed Android update and OS confirmation. No desktop replacement. |
| Thoth (source install) | On the host, enter that checkout, run `git pull --ff-only` then `python3 thoth.py update`. Its private library is reused. |
| RayCut | Source installer/updater only: `raycut update --check`, then `raycut update` for its personal installation. See its README for trust and prerequisites. |
| NoiseMachine and Coin source builds | Rebuild through their own Go projects. No pinned signed stable CLI feed identified. |
| Solbox and UI kit | Godot project and shared library respectively. Update the source or consuming build. |

The four standalone CLI commands apply to personal installations under
`~/.local/bin`. Keep `SOL_BIN_DIR` or `RAYGENT_BIN_DIR` set for a custom
installer location. Use the original package manager for other installations.
Check-only downloads and verifies a newer binary without swapping it. An
up-to-date installation succeeds without replacement. A failed check stops
the update. The CLI keeps the preceding binary as `<name>.previous`.
Restart running programs deliberately. Before manual recovery, stop the program
and check data compatibility with the previous version.

## First steps

1. **Set up.** Run `sol`. Your browser opens Sol. (`sol open` opens it again later.) For a new identity choose Start new; don't do this on a device you want to pair to an existing identity.
2. **Add a device.** Devices, Add my device shows a QR code and a link. On the other device
   choose "Add to my Sol" (the setup page on a computer, the first screen on Android) and scan
   or paste it. Both devices are now you: files, notes, tasks and calendars sync between them.
3. **Add a person.** People, Add a person shows a QR code and a link for them to scan or open.
   Or from a terminal: `sol invite` prints a link and `sol pair <link>` accepts it. For a contact
   who should never learn your address, use `sol invite --anonymous` (Tor only, both ways).
4. **Share a folder.** In Files, share a folder with a person as read or write. It appears for
   them under Shared. Tasks lists and Calendars are shared from their own apps; invite people to
   events from the event sheet.
5. **Send a file.** In Files, open a file and choose Send to a person, like AirDrop: they get one
   approval in their Inbox, and the file is saved under `Received/<your name>/`.

**Quick local check:** run `sol version`, `sol status`, and `sol apps`. On a computer with a browser,
`sol open files` opens Files. Create a disposable note or test file and confirm it appears on your
other paired device before relying on sync. This checks your actual installation; a matching
version alone doesn't prove data arrived.

## Optional public HTTPS

[Public Gateway](design/PUBLIC_GATEWAY.md) serves one explicitly approved HTTP service through your own Linux VM. Home needs no inbound internet port. Configure the service login, DNS and certificate before enabling a route.

## Apps

| App | What it does | Keeps data as | Import and export |
|---|---|---|---|
| **Files** | the synced folder `~/SolDrive`, shared folders, send to a person, a swipeable viewer for images, video, audio and PDF, conflict copies, three-way merge for text | plain files in a folder | it is the folder |
| **Photos** | capture-date timeline and viewer for media already in Files; identical blob hashes appear once | original Files data and private capture metadata | original image or video files |
| **Notes** | Markdown notes with live preview, `[[wiki links]]`, backlinks, tags, fast search, checklists | `.md` files in `SolDrive/Notes` | the files are the notes |
| **Tasks** | lists, due dates, repeats, flags, subtasks, quick add ("call mom tomorrow 9am"), shared lists | synced feed (CRDT) | Markdown checklists |
| **Calendar** | day, week, month and list views, time zones, repeats, alerts, shared calendars, invites | synced feed (CRDT) | `.ics` in and out, plus a read-only `.ics` subscription file for desktop calendar apps |

<p align="center">
<a href="docs/tour/sol-phone-files-light.webp"><img src="docs/tour/sol-phone-files-light.webp" alt="Files" width="23%"></a>
<a href="docs/tour/sol-phone-photos-light.webp"><img src="docs/tour/sol-phone-photos-light.webp" alt="Photos" width="23%"></a>
<a href="docs/tour/sol-phone-calendar-light.webp"><img src="docs/tour/sol-phone-calendar-light.webp" alt="Calendar" width="23%"></a>
<a href="docs/tour/sol-phone-notes-light.webp"><img src="docs/tour/sol-phone-notes-light.webp" alt="Notes" width="23%"></a>
</p>

Each app does one thing and stands alone: removable and replaceable without touching the others.
Each can be installed as a web app (in Chrome, Edge or Brave: Install), has its own entry in the
app menu (`sol open files`), and on Android its own home-screen icon. Notifications are local
only (no push service): Inbox items show as desktop notifications (`sol notifications on|off`)
and as Android notifications with Approve and Deny.

Also built in: **port sharing.** `sol service add <name> <port> --with <person>` shares a local
port (a web app, SSH, a game server) with a person, who opens it on their own machine with
`sol tunnel open <person> <name>`.

### Optional applications

Install these separately using their own documented install steps; they are not all installed by
Sol's core installer.

| App | Use | Where to start |
|---|---|---|
| Ares | Music on this device or an Anchor | [Listening guide](https://solarae.io/ares/) |
| Freeman Market | In-person checkout with Practice mode | [Install on Sol](https://solarae.io/freeman-market/#install) |
| Gitbox | Git hosting and review | [Setup](https://github.com/apv022/gitbox) |
| RayTube | Video channels and mirrors | [Linux release](https://github.com/apv022/Raytube/releases/latest) |
| Raygent | Personal AI assistant and coding runner | [Setup and model configuration](https://github.com/apv022/raygent#get-started) |
| SolCrypt | Encrypted password vault, autofill and Nostr signing | [Install and browser setup](https://github.com/apv022/solcrypt#download) |
| Raychat | Messaging over Sol | [Setup and local demo](https://github.com/apv022/raychat) |
| Thoth | Offline EPUB/PDF reading room | [Source install and private library](https://github.com/apv022/thoth) |
| RayCut | Local video editing and rendering | [Linux install](https://github.com/apv022/raycut#install-from-source-on-linux) |

For an app whose manifest supports paired UI, open **Apps** on a second device of the same Sol
identity and select that app's host location. The host needs to be running and reachable. The
same person's paired app access is distinct from explicitly sharing a service with a contact;
it doesn't open a router port or publish a public endpoint. Device-local app data is not automatically
replicated to every host. See [hosted native UIs](design/API.md#hosted-native-uis-and-updates).

Appearance is yours: light, dark or auto, accent colour, density, wallpaper.

<p align="center">
  <img src="docs/media/appearance.gif" alt="Switching between light and dark and changing the accent colour" width="640">
</p>

## Agents and scripts

Every user-visible operation is an action in the app's manifest, so the command line is the
agent interface (there is no separate API to learn):

```sh
sol do --help                                   # apps and how many actions each has
sol do --help tasks                             # one app's actions
sol do tasks.add --quick "Pay rent tomorrow 9am" --list Home
sol do calendar.agenda --json                   # machine-readable output
sol do files.delete --paths Old --dry-run       # say what it would do, change nothing
```

Give an agent its own key with only the powers you choose (Settings, Agents, or the terminal):

```sh
sol agent new reader --scope 'notes.read' --scope 'notes.list' --scope 'notes.search' --days 30 --out reader.key
SOL_AGENT_KEY=./reader.key sol do notes.search --query lisbon --json   # or: sol do --as-agent reader ...
sol agent list
sol agent revoke reader
```

Destructive actions (delete) and sending files to people need your approval when an agent asks:
the call waits (exit code 3) until you approve it in the Inbox (`sol inbox`, or the web UI, or
the Android notification). Agents can't approve themselves.

## Your data and recovery

- **Files** live in `~/SolDrive` on every device: a normal folder you can use with any program.
  They sync between your devices, and the folders you share sync to the people you chose.
- **Back up your 24 words** (Settings, Backup words). They are your identity. On a fresh machine
  `sol restore --words "..."` (install with `SOL_NO_START=1` first), the setup page's "Restore
  from backup words", or the same choice on Android brings back who you are, and your contacts
  keep trusting you.
- The words restore your identity, **not your files**: files come back by syncing from any device
  of yours that is still around. If every device that held a file is gone, so is the file. Keep
  one device that is always on (a home server, a NAS, an old laptop) so there is always a copy.
- `sol reset --confirm <name>` removes Sol from this machine (identity archived, folder kept).

## Privacy model

- **No central Sol service or account.** Devices find each other with keys, introductions
  through your own devices and contacts, and Tor. An optional Anchor or hosted application
  runs on your own machine. External model providers and other optional services have their
  own data handling and availability.
- **No relays of strangers' traffic.** Sol does not route anyone else's packets and nobody
  routes yours. Two devices that can't reach each other directly fall back to Tor.
- **Strangers get nothing.** A connection from someone who isn't you or a contact is closed
  without a byte of reply.
- **Anonymous contacts** talk to you over Tor only, in both directions, and never learn an
  address of yours (`sol people set <name> --anonymous`).
- Direct paths (WireGuard, TLS) show a contact your IP address; Tor hides it and is slower. Sol
  picks the best path that your privacy settings allow.
- Secrets (keys, tokens, pairing secrets) are never logged; secret files are `0600`.

Details: [design/IDENTITY.md](design/IDENTITY.md), [design/PROTOCOL.md](design/PROTOCOL.md),
[design/SECURITY_REVIEW.md](design/SECURITY_REVIEW.md). There has been no independent security
review yet.

## Everyday commands

```sh
sol                 # start Sol in the background (sets it up on first run) and return
sol open [app]      # open Sol, or one app (sol open files), in the browser
sol status          # this device, your people, connections
sol stop            # stop it;  sol restart;  sol logs -f
sol version         # this binary's version (and the running Sol's, if different)
sol autostart on    # start Sol when you log in
sol people          # your contacts
sol do --help       # every app action
sol --help          # everything else
```

## Status and limitations

The v0.2.0 betas are a rebuild of Sol: the earlier alpha (a Tor-only proof of concept) is replaced
and is not compatible. Known limits:

- Tested by the author on Linux and on an Android emulator and phone. No iOS. macOS builds exist
  and pass the test suite but are lightly used. Windows runs the Linux build in WSL2 through
  `Sol.exe`, tested end to end in CI on real WSL2 but lightly used.
- No independent security review yet.
- Android: arm64 APK from GitHub only, not on Google Play or F-Droid; notifications are local, so
  they arrive while the Sol node is running.
- First contact over Tor can take a while.
- Some applications are separate projects rather than built-in Sol apps. Their own release,
  platform support and testing status apply (see the [optional applications](#optional-applications)
  above and [design/PLAN.md](design/PLAN.md) for the core roadmap).

Changes are listed in [CHANGELOG.md](CHANGELOG.md).

## For developers

Read [AGENTS.md](AGENTS.md), then [design/VISION.md](design/VISION.md) (why),
[design/ARCHITECTURE.md](design/ARCHITECTURE.md) (how), [design/API.md](design/API.md) (the app
contract) and [design/PLAN.md](design/PLAN.md) (what is done). See [bundled apps](design/BUNDLES.md) for the pinned Go modules and offline checks. UIs are plain JS modules with no build step.

```sh
make build          # bin/sol
make check          # gofmt + go vet + tests with -race
make browser-test   # browser suites in headless Firefox
android/build.sh    # the Android app (see android/README.md)
```

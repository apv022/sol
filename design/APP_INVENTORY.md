# Named app and host decisions in Sol

Audit against a492fb0 plus the hosted-app changes in this commit. Paths and
line numbers refer to the resulting source tree. A decision site is one
source line that selects behavior by app, host, origin, package or publisher,
including switch arms and fixed selection lists. Several sites can enforce
one rule. A line mentioning several IDs counts once.

## Scope and counts

Read-only scan of 496 files in the Sol checkout. Included Go, Java, JS,
HTML, XML, Python, shell, Makefile and release scripts. Searched for quoted
IDs, action names, package names, local app origins and named products
including Sol, Sol Mobile, Files, Notes, Tasks, Calendar, Gitbox, Ritbox,
Ares, RayTube, Raypass, Raychat, Raygent, RayCut, SolCrypt and SolDrive.
Also checked Homelab, Pixel, laptop, phone, desktop, anchor, SolAppID,
InternalApp, FILES_HOST and legacyPairedUI. Reviewed matching lines in
context, including selection lists and aliases.

| Classification | Lines | Examples |
| --- | ---: | --- |
| Replaceable UX decisions | 3 | Message, notification routing, shortcut priority below |
| Legacy manifest compatibility | 1 | internal/apphost/compat.go:21 checks eight exact old manifest digests |
| App security and data boundaries | 15 | internal/appapi/feeds.go:18,50,52,86 and events.go:217, internal/apphost/external.go:150 and host.go:592, sdk/go/sol/manifest.go:98, internal/daemon/hosted.go:49,53 and installed_updates.go:44,45,123, Android NotesAudio.java:7 and SharePolicy.java:57 |
| Local executable, APK and publisher selection | 19 | cmd/sol/update.go:44, internal/daemon/latest.go:135,192,213,240,275, Android SolWeb.java:864 and UpdateInstaller.java:23, sdk/go/cliupdate/attest.go:98 and update.go:63,65,67,69,125,146,152,203,238,294 |
| Reserved Sol core, internal feeds and local restart | 22 | internal/appapi/events.go:153,175 and feeds.go:47, internal/apphost/host.go:258,292,699, internal/daemon/agents.go:524, channels.go:318, hosted_update.go:84, installed_updates.go:30, paired_apps.go:184,306, solapp.go:158,382, upgrade.go:138, internal/feeds/blobs.go:78,205 and views.go:320,378,442, internal/replicate/replicate.go:288, ui/home/app.js:630 |
| Fixed host name or device model authorizing access | 0 | Host labels are presentation. Device IDs come from authenticated membership. |
| Generic platform capability | 2 | internal/apphost/host.go:381 and sdk/go/sol/manifest.go:109 handle runs_on |
| Built-in registration and retirement | 6 | internal/builtins/builtins.go:24–27 and internal/daemon/daemon.go:223,553 |
| Display, labels, error/help copy and icons | 39 | ui/home/util.js:79, ui/home/app.js:218,510,572, Android ConnectActivity.java:170 |
| Other references without an app-selection decision | 168 | SDK calls, constants, package metadata, transport names, paths, preferences and ordinary words such as files and notes |

Of 275 matching lines in 285 production files, 60 were named decision
sites in the first five categories. Separately counted 699 hits in 189 files
covering tests, fixtures, sample UIs, test helpers and vendor code, 43 hits
in 22 build and tooling files, and 93 comment lines across the scan.
Android source names above are under android/app/src/app/sol. This is a
manual classification of lexical hits. Dynamically composed names, aliases
outside the search list, embedded binaries, downloaded modules and external
app source are outside the count. Review each site in context before treating it as a bug.

## Follow-ups by priority

1. Keep local release trust explicit. The repeated APK lists and the
   standalone CLI verifier choices above could share reviewed publisher
   metadata. Preserve certificate, workflow, archive and platform checks.
   Never derive a trusted publisher from an app manifest.
2. The People page picks Raychat for Message (ui/home/app.js:485).
   A future messaging capability needs a user-selected handler and a
   defined conversation link. Android NoticePolicy.java:9 selects Raygent
   chat notifications with a dedicated intent (Notifier.java:213–214).
   Require authenticated origin and explicit intent scope before extending it.
3. Android Shortcuts.java:52 prefers a fixed app order. Consider explicit
   user ordering. This does not decide remote access.

The vault/feed alias and autofill package checks protect keys. Keep Raygent's
dedicated path and Raychat's existing client. Legacy Studio needs its own
editor policy on ordinary HTTP requests and a migration preserving managed
data and device selection. The local updater checks for managed installation
files only. Sol does not parse the editor allowlist or choose a Studio path.
Notes recording, Files sharing and Calendar sync use platform-specific
permissions and SDK methods. A hosted web UI gains none of those privileges.

## Hosted surface after this change

Discovery, review, open and revocation use the same capability and current
device identity. Eligible apps can run on any permitted host. Hosted release
requests carry app ID, device, current and target versions, publisher and
sequence. Jobs, readiness probes and previous releases use that same app ID.
The local fallback uses the existing trusted catalog. Shared Services remain
a separate directory and preserve upstream authentication. See TestChannels,
TestHostedGitbox, TestHostedAppDirectory, TestSolnetSiblingServices and
ui/home/test/grid.test.js.

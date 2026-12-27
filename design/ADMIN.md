# Admin API and the Sol app

Status: spec for tickets C8 (daemon) and A5 (UI). The Sol app manages Sol itself (rule 1:
"managing Sol itself" is core), so it is not a separate app process: the daemon serves it at the
UI root, `http://localhost:<port>/`, from `ui/home/` (embedded), and its page calls the admin API
on the same origin. The CLI uses the same API over the API socket with `admin.token`.

## Who may use it

Anyone who can load `http://localhost:<port>/` in a browser could otherwise manage your Sol, and
other users on the same computer can reach loopback. So the browser needs a session:

- `sol open` (and the Android shell, and the desktop autostart) asks the daemon for a one-time
  login code (`POST /admin/v1/login-code`, admin token required), then opens
  `http://localhost:<port>/login?code=<code>`. The code is 32 random bytes, valid once for 60
  seconds; redeeming it sets `sol_session` (HttpOnly, SameSite=Strict, Path=/, 30 days, renewed
  on use) and redirects to `/`.
- Every admin request from the browser needs that cookie **and** an `Origin` equal to the UI
  root origin **and** `Host` equal to `localhost:<port>` or `127.0.0.1:<port>`. App origins
  (`<app>.localhost`) never get the cookie (it is host-only) and are refused.
- **Same OS user, no code.** A browser request (page load or admin call) with no live session is
  signed in transparently when the TCP connection it arrived on belongs to the daemon's own OS
  user. The daemon maps the client end of the loopback connection to its owner: Linux and
  Android read `/proc/net/tcp` and `/proc/net/tcp6` (the row whose local address is the
  request's remote address:port, whose remote is the daemon's listener, and take its uid);
  macOS is not supported yet and uses the login screen. On Windows the daemon runs in WSL2 and
  a Windows browser's connection arrives through WSL's relay, never as the daemon's uid, so it
  gets the login screen and `Sol.exe` signs it in with a login code (design/WINDOWS.md). Why this is safe: the kernel, not the peer, says who owns a socket; both ends must be
  loopback; the lookup runs on every request and nothing is cached, so a recycled port or a
  different user never inherits an earlier answer; any error or missing row means "not the same
  user". The Host/Origin rules above apply first (a cross-site navigation or an app origin never
  triggers it), and the session is the ordinary cookie (revocable in Settings; logging out
  signs a same-user browser back in on its next page load). Other users on the machine and
  other Android apps (other uids) get the login screen. Anything running as the same user can
  already read the admin token, so this grants it nothing new; the one thing to know is that a
  same-user tunnel (`ssh -L`, a reverse proxy) forwards its remote peers as that user.
- **App and peer origins** (`<app>.localhost`, `<app>.<petname>.localhost`) are signed in too,
  since apps trust `Sol-Self: 1` and other users and other Android apps can reach loopback. The
  daemon's own OS user is let in by the connection's owner (looked up per request). Any other
  browser needs the origin's `sol_app` cookie (HttpOnly, SameSite=Strict, host-only): a page load
  without it goes to `GET /_sol/open?to=<app>[.<petname>]&next=<path>` on the root, which, with a
  live session and only for a top-level navigation, mints a one-time code (60 s) for exactly that
  origin and sends the browser to `/_sol/login?code=` there. The cookie is an HMAC of the origin
  keyed by the session, so it works on that origin only and ends with the session. On every app
  origin a request that changes something needs the origin's own `Origin`, and a cross-site GET
  must be a navigation (CSRF; `apphost.FetchAllowed`).
- **Same-user sessions are bound to that user.** A session started by same-user auto-login is
  honoured only on connections of the daemon's OS user: cookies ignore ports, so a page served on
  any other localhost port receives the cookie, and a copy must be worthless to anyone else.
  Sessions from login codes (another uid's browser, Android) are bearer sessions.
- A port Sol itself serves (the UI, the API on TCP) cannot be shared as a service: the daemon
  dials shared ports itself, so the contact would arrive as this OS user.
- Without a session the page shows "This browser isn't signed in to Sol. Open Sol from your
  app menu, or run `sol open`." and nothing else.
- Plain `sol` on a fresh machine sets Sol up (person = the OS account's full name, device =
  host name), starts it in the background and opens the app signed in with a login code (it
  only prints the URL over SSH or without a display). `sol autostart on` and that first run
  add a "Sol" app-menu entry on Linux (`~/.local/share/applications/sol.desktop` running
  `sol open`); `sol autostart off` or `sol launcher off` removes it.
- `POST /admin/v1/logout` clears it and sets `sol_signed_out=1` (HttpOnly, SameSite=Strict, ten
  years), which turns same-OS-user auto-login off for that browser: signing out must not undo
  itself. The locked screen then offers **Sign in**: `POST /_sol/signin` (same Host and `Origin`
  checks, and the connection must still belong to the daemon's OS user) starts a session and
  clears the marker. Other browsers need a login code as before. The Android app has no Sign out.
  Sessions are listed and revocable in Settings; a session's `client` is a friendly name made
  from its User-Agent (`Firefox on Linux`, `Sol app on Android` for the `SolAndroid/` token).

## Endpoints (`/admin/v1/…`, JSON)

| Endpoint | Does |
|---|---|
| `GET status` | me (person, device), endpoints, transports and their state, `sessions` (browser), `peer_sessions` (live device sessions), `storage` (`{used, free, total, measured}`: `used` is what the synced folder (SolDrive) holds, measured in the background at start and refreshed at most once a minute when status is asked, `measured` false until the first measurement ends; `free` is what the device has left for this user (`Bavail`), `total` the disk) |
| `GET people` | contacts: id, name (their certificate's), `display_name` and `name_source` (`petname` when I renamed them, else `profile`, else `certificate`), `profile_name`, `avatar` (URL of their picture on the UI root, once this device holds it), petname, `anonymous`, devices (online, anchor), what they share with me, what I share with them |
| `GET me` · `PATCH me` `{name}` · `PUT me/avatar` (raw JPEG, PNG or WebP, at most 64 KiB) · `DELETE me/avatar` | my profile (below): `{id, name, name_source, cert_name, avatar, avatar_hash, can_sign}`; `status.me.profile` is the same object and `status.me.person.name` the shown name |
| `GET /avatars/{hex}` (UI root, not under `/admin/v1/`) | a picture this device holds, mine or a contact's (session cookie; its real type, `nosniff`, cached as immutable) |
| `PATCH people/{id}` `{petname?, anonymous?}` | rename locally; `anonymous` true makes them Tor-only both ways (PROTOCOL.md §Anonymous contacts), false a buddy |
| `DELETE people/{id}` | unpair (both sides drop the contact; their copies of shared data stay with them) |
| `GET devices` | my devices: id, name, online, admin, anchor, last seen, this one |
| `PATCH devices/{id}` `{name, anchor, admin}` | change (admin devices only; admin needs P) |
| `DELETE devices/{id}` | remove from my device list (admin devices only); `conflict` while it keeps blobs offloaded from this device that this device has no copy of (PROTOCOL.md §Offloading blobs), unless `?force=1` |
| `POST invite` `{join, anonymous}` | a one-time link `{link, expires}` (pair a person, or join a device of mine); `anonymous` makes a pair link with only the onion, whose redeemer becomes an anonymous contact (an error while there is no onion yet; never with `join`) |
| `POST pair` `{link}` | redeem a link |
| `GET apps` | installed apps: id, name, version, running, url, icon, description, scopes; `icon` is a glyph name or `/app-icons/<id>?v=…`; an external app (API.md "Apps Sol does not run") also `external`, `package` and its public signing certificate SHA-256 `cert` |
| `POST apps/install` `{dir}` · `POST apps/{id}/remove` · `POST apps/{id}/restart` | manage apps |
| `GET services` | shared local services (port sharing): name, port, http, people |
| `POST services` `{name, port, http, people}` · `PATCH services/{name}` · `DELETE services/{name}` | share a local port with people |
| `GET tunnels` · `POST tunnels` `{person, service, port?}` · `DELETE tunnels/{id}` | open a contact's service on a local port (`127.0.0.1:<port>`) |
| `GET inbox` · `POST inbox/{id}/approve` · `POST inbox/{id}/deny` · `POST inbox/{id}/dismiss` | the Inbox for all apps (dismiss is for notices) |
| `GET notifications` · `POST notifications` `{desktop}` | desktop notifications of Inbox items (below) |
| `GET theme` · `POST theme` `{name}` · `POST theme/settings` `{…}` · `GET themes` | appearance |
| `GET backup` (pending words, if any) · `POST backup/confirm` | the 24 words |
| `GET agents` · `POST agents/{name}/revoke` | agent keys issued on this device |
| `POST agents/new` `{name, scopes, days, person?}` | makes an agent key for the Sol app (browser or CLI): the daemon makes the key pair, signs the certificate, saves the key file as `<dir>/agents/<name>.key` (0600, where `sol agent new` keeps it) and answers `{agent, key_file, path}`; `key_file` is the key file's text, returned this once only (never logged, never kept by the UI). `GET actions` lists the scopes to offer |
| `GET /app-icons/{id}` (UI root, not under `/admin/v1/`) | an app's own icon (session cookie; `nosniff`, a policy that only draws; API.md "An app's own icon"). With `device=<id>`, that of an app on another of my devices: asked over the path that opens the app, then kept in `<dir>/app-icons/` so it still shows while that device is away |
| `GET wallpapers` · `POST wallpapers` (raw image body, `Content-Type` png, jpeg or webp, at most 15 MB) · `DELETE wallpapers/{id}` | the person's own wallpapers (below) |
| `POST network-changed` | re-dial now |
| `POST nearby/wifi-direct/ad` `{group?}` · `POST nearby/wifi-direct/match` `{state, seen}` · `POST nearby/wifi-direct/report` `{state, detail}` · `POST nearby/interfaces` `{addrs}` | the Android shell's Wi-Fi Direct plumbing (`sol nearby ...`, PROTOCOL.md §Nearby "Wi-Fi Direct"); CLI token only, never a browser session; the ad and match answer `not_implemented` outside the Android app |
| `POST nearby/ble/ad` `{psm}` · `POST nearby/ble/match` `{seen}` · `POST nearby/ble/report` `{state, detail}` | the Android shell's Bluetooth LE plumbing (`sol nearby ble-...`, PROTOCOL.md §Nearby "Bluetooth LE"); CLI token only, never a browser session; `not_implemented` outside the Android app; match replies carry link handles, never logged |
| `GET transports` · `POST transports/{name}` `{enabled}` | the transports (`wg`, `direct`, `tor`, and any other configured): `{name, enabled, state: up\|starting\|stopped\|failed, detail, listen}`; turning one on or off applies now and is kept in `config.json` (the last one stays on). Also `sol transports` and the `sol.transports.*` actions. The last row is `nearby` (LAN discovery, PROTOCOL.md §Nearby; state may also be `idle`, with why in `detail`), switched the same way (or with `sol do sol.nearby`), and never counted as the last transport |
| `GET sessions` · `DELETE sessions/{id}` | browser sessions (list, revoke) |
| `GET events` | SSE: `status`, `person`, `device`, `session`, `app`, `inbox`, `service`, `tunnel`, `theme` with `Last-Event-ID` resume. The page never polls |

Errors use the API.md error shape. Every change is written to the activity log as `sol.*`.

Settled in C8: `POST login-code` (admin token only) answers `{code, url, expires}`; `POST
apps/install` and `POST agents` (issuing a key for a public key the CLI made) are CLI-only, since they name files on this
computer; the browser makes keys with `POST agents/new`, where the daemon makes the pair itself. A browser GET without `Origin` (EventSource and same-origin fetch omit it) is accepted
unless `Sec-Fetch-Site` names another site; anything else needs `Origin` equal to the UI root.
`PATCH devices/{id}` with `admin: true` re-signs the list and hands P to that device over the
session (PROTOCOL.md `POST /p/person-key`); the device must be online, else `unavailable` and the
list is put back. `admin: false` re-signs the list without the flag and the device drops P when it
adopts it; a device cannot demote itself (`bad_request`), and a lost or stolen admin device is cut
off only by rotating P with the recovery words. Also `sol.devices.list` and `sol.devices.set`, and Solnet (design/SOLNET.md): `sol.solnet.status` (routing `off` or `user`, this device's address, the SOCKS5 proxy, the shared services reachable over Solnet, and each listed device's address, `.sol` name and whether it is reachable), `sol.solnet.set` (`state` on|off and/or `proxy`, the 127.0.0.1 port of the SOCKS5 proxy, 0 for off; dry run supported) and `sol.solnet.resolve`. `POST /admin/v1/solnet/connect` `{host, port}` with `Upgrade: sol-stream` (admin token only) is `sol nc`'s TCP stream through Solnet. `POST inbox/clear` removes every notice and answered approval except approved ones whose result
its requester has not collected yet (dismiss refuses those with `conflict`); `sol.inbox.clear`,
`sol.inbox.dismiss`. Event data is the same object the matching GET returns (`{"id"|"name": …, "removed":
true}` once gone; `session` adds `up`). Times are RFC 3339 strings everywhere (never unix numbers). Shapes the table leaves open, settled
in A5b (the daemon and `home-dev` both follow them, and `make ui-e2e` checks the app against a real
daemon): `GET themes` is `{active, settings, themes:[{name, title, author, supports, builtin}]}`
(`name` is the lowercase id); agents are `{name, id, scopes, issued, expires}`; browser sessions
are `{id, client, created, last_used, expires, current}`; `peer_sessions` are `{id, person, device,
peer, relation, since, path, paths}`, where `path` is `{transport, inbound, reason}` (how the
session was reached and why; `transport` is empty and `inbound` true when the peer dialed) and
`paths` lists the paths to that device in trouble, `{transport, state: backoff|probation,
failures, last_error, failed_at, next_probe}` (C3b, for the Advanced view); `people[].last_seen` is optional (absent means unknown); `POST invite`
answers `{link, expires}`.

## Profile

My name and picture as my devices and contacts show them (IDENTITY.md §Profile): signed by P,
synced over sessions (`/p/profile`, `/p/avatar`), not part of the bundle. Changing them never
needs the 24 words. The person certificate's name stays as the name of last resort (and is what
`sol reset --confirm` also accepts).

- **Name.** `PATCH /admin/v1/me {name}` (trimmed, at most 64 characters; "" shows the
  certificate's name again). On a device without P the change is forwarded to an admin device of
  mine, which must be reachable: otherwise `unavailable`, naming the admin devices.
- **Picture.** The Sol app crops the chosen image to a centred square and re-encodes it to
  256 × 256 px with a canvas (WebP, else JPEG, lowering the quality until it fits in 64 KiB), then
  `PUT /admin/v1/me/avatar` with the bytes. The daemon decodes nothing: it checks the size and
  the magic bytes (JPEG, PNG, WebP), stores it as `avatars/<hex>` (0600) and names its hash in my
  profile. Anonymous contacts never receive it. `DELETE /admin/v1/me/avatar` removes it.
- **Shown names** everywhere in the app: my petname for a contact if I renamed them, else their
  profile's name, else their certificate's; `<sol-avatar src>` shows their picture (the letter
  while it loads or when there is none).
- **Actions** (`sol do`, agents through approval): `sol.profile.show`, `sol.profile.set --name
  NAME`, `sol.profile.avatar --data BASE64 | --path /abs/file.jpg` (validated the same way; the
  CLI does no resizing, so the file must already be small), `sol.profile.clear_avatar`. The three
  that change something need the person's approval when an agent asks.
- **Events.** A change to my profile is a `status` event; a contact's is a `person` event.

## Wallpapers

Built-in wallpapers (`dusk`, `aurora`, `ember`, `slate`) are drawn in CSS. The person's own images
are `<files>/.sol/wallpapers/<id>.<ext>` (png, jpeg or webp, at most 15 MB, written atomically,
`0600`; the daemon checks the magic bytes, not just the header). `POST wallpapers` takes the raw
image and answers `{id, type, size, added, url, setting}`; the setting `wallpaper` is
`custom:<id>`; deleting the chosen one resets the setting. The UI root serves an image at
`/wallpapers/<id>` to a session only, with its real type and `X-Content-Type-Options: nosniff`;
the page sets it through the CSSOM (`--wp-image`), as inline styles are forbidden. `accent` is
any `#rrggbb`: Settings offers swatches and a colour picker. The UI root links the active
theme's stylesheet (`/_sol/theme.css`) and swaps it live on the `theme` event.

## Setup and removing Sol from a device

A data directory with no identity runs in **setup mode** (internal/daemon/setup.go): `sol run`
serves `ui/home/setup.html` on the UI address instead of the daemon, with three choices:
**Start new** (name, device name), **Add to my Sol** (a `sol://join` link from another device's
Devices, Add my device) and **Restore from backup words** (24 words, name, device name, and
optionally a link from a device the person still has, so the restored identity is recognised
again). Plain `sol` on a fresh desktop with a display prepares the config, starts setup mode
and opens the page; over SSH or with `SOL_AUTO_INIT=1` it still sets up a new Sol with defaults.

The setup API (`GET /setup/v1/state`, `POST /setup/v1/new|join|restore|stop`) answers only
requests carrying the setup token (header `Sol-Setup`), a random secret in the URL `sol` opens
and in `<dir>/setup.url` (0600, for `sol open`); POSTs from a browser must carry the UI origin's
own `Origin`. After a successful choice the server stops and the same process starts the
daemon on the same address; the page waits for `/admin/v1/status` to answer and opens the app.
On a computer, join requires `filesMode` set to `keep` or `open` when state advertises
`chooseFiles`. It is saved before pairing. Both modes list all names. The Files builtin
receives `SOL_FILES_ON_OPEN=1` in open mode and keeps Notes and explicit pins. Android
retains its own default. Neither mode changes collection history.

`POST /admin/v1/reset {"confirm": "<my name>"}` (Settings, This device, **Remove Sol from this
device**; `sol reset --confirm NAME`) stops the daemon; the process moves everything in the data
directory except `config.json`, the logs and earlier archives into `<dir>/removed-<UTC time>/`
(moving it back undoes it; the synced folder is never touched) and enters setup mode with the
token the reply carried (`{"setup": "/?setup=<token>"}`). On Android the Settings button calls
`SolAndroid.reset()`; the shell confirms natively, erases the node's data and SolDrive, and
shows its own welcome screen (Start new, Add to my Sol, Restore from backup words).

## Port sharing (services and tunnels)

The PoC's proven feature, on the new wire: a service is a local TCP port (`127.0.0.1:<port>`)
shared with chosen people. A contact opens it with a tunnel: their daemon listens on a local
port and forwards each connection as a session stream to `GET /p/service/{name}` (PROTOCOL.md),
which the sharer's daemon connects to the local port after checking the share. Port the
PoC's tunnel lifecycle (`~/solbak/internal/node/tunnels.go`): lasting tunnels, reconnect, per-
tunnel status. HTTP services can also be opened in the browser as `http://<service>.<petname>.localhost:<port>/`
(the same router as peer app UIs, C6b).

The services list is also the only list of what my other devices reach over Solnet: an inbound
Solnet connection to port P is forwarded to `127.0.0.1:P` only while P is one of these services
(never Sol's own ports), and removing or changing a service cuts those connections like its
tunnel streams. Contacts never get Solnet; they keep using tunnels.

## Public onion services

A local port published as an **open** Tor onion service: anyone who has its `.onion` address can
connect, contact or not, with no Sol login. It is for things meant to be public (a blog, a git
server, a game server); for chosen people, share the port instead (above). Tor must be on.

- `GET /admin/v1/onions` lists them: `name`, `port` (local, on 127.0.0.1), `onion_port` (on the
  `.onion`, 80 when omitted, so a browser needs no port) and `address` once Tor published it.
- `POST /admin/v1/onions` `{name, port, onion_port?}` publishes one. Each has its own onion key
  (kept by the Tor transport as `onions/pub-<name>.key`), so its address is stable across
  restarts and unlinkable to this device's own onion. It is never client-auth restricted.
- `DELETE /admin/v1/onions/{name}` unpublishes it and **deletes its key**: the address is gone for
  good, and the same name later gets a new one.
- Refused: Sol's own loopback ports (the UI, the app API, the external app API, the node
  listeners) and any app's port. They trust callers on loopback, and Tor delivers strangers
  from loopback.
- Kept in `publicservices.json` (0600) and re-published whenever Tor (re)starts.
- Names starting `channel-` are kept for hosted app channels (`pub-channel-<name>`, §App channels).
- Actions: `sol.onions.list`, `sol.onions.host --name blog --port 8080 [--onion-port 80]`,
  `sol.onions.remove --name blog`. Hosting and removing need the person's approval when an agent
  asks: like every built-in `sol.*` action, an agent's call goes through the app API's approval
  policy and Inbox (`appapi.Builtin`), and runs once the person approves.

## App channels

Installing and updating apps from channels (design/CHANNELS.md). Following and installing are
also the built-in actions `sol.apps.follow --link`, `sol.apps.unfollow --channel`,
`sol.apps.channels`, `sol.apps.available`, `sol.apps.install --id [--channel]`,
`sol.apps.updates`, `sol.apps.update --id`, `sol.apps.auto --id --policy auto|ask|off` and
`sol.apps.rollback --id`; follow, install, update, auto and rollback need the person's approval
when an agent asks. An update that asks for more access than the installed version waits for the
person too, unless its call says `accept_access` (design/CHANNELS.md). The endpoints below run the
same code.

- `GET /admin/v1/channels` lists the followed channels: `channel`, `onion`, `link`, `apps`, and
  `stream` ("live", "connecting", "retrying: …", "via my other devices", "tor is off").
- `POST /admin/v1/channels` `{link}` follows a `sol://channel?k=…&o=…` link on all my devices;
  `DELETE /admin/v1/channels/{channel}` stops (installed apps stay).
- `GET /admin/v1/channels/apps`: the latest release of each app of the followed channels (`id`,
  `version`, `seq`, `channel`, `time`, `notes`, `platforms`, `installable` here, `installed`
  version). `GET /admin/v1/channels/updates`: installed apps with a newer release (`id`,
  `installed`, `version`, `kind`, `policy`, `notes`).
- `POST /admin/v1/channels/apps/{id}/install` `{channel?}`, `POST /admin/v1/apps/{id}/update`,
  `POST /admin/v1/apps/{id}/rollback`, `POST /admin/v1/apps/{id}/policy` `{policy}`.
- `POST /admin/v1/channels/records` `{record}` (base64 wire form) offers a record for a followed
  channel, as if it came over the stream (an offline copy, a USB stick).
- `GET /admin/v1/apps` gives an app installed from a channel its `channel`, `policy` and
  `rollback` (the version a rollback puts back).

Hosting a channel (the developer's node; `sol channel …`). The channel key stays with the CLI:
- `POST /admin/v1/channels/blobs` (admin token only), the raw artifact as the body (at most
  512 MiB) → `{sha256, size}`, stored content-addressed in `<dir>/channels/blobs/` (0600).
- `POST /admin/v1/channels/hosted` (admin token only) `{name, record}`: a signed record, newer
  than the one held for its app. A channel new here is served on a public onion
  `pub-channel-<name>` (Tor must be on) and listed in `<dir>/channels/hosted.json` (0600); every
  open follower stream gets the record at once.
- `GET /admin/v1/channels/hosted`: `name`, `channel`, `address`, `link` (once Tor published the
  onion), `apps` (`app`, `version`, `seq`, `blobs`: every artifact stored here).
- `DELETE /admin/v1/channels/hosted/{name}` stops hosting and deletes the onion key.

## The Sol app (UI)

Per design/UI.md: a plain sidebar app, not a desktop OS.

- **Layout:** a sidebar (the logo, the installed apps, then People, Devices, Inbox, Console,
  Settings) on desktop; a tab bar (Home, Apps, People, Inbox, Console, Settings) on phones. Every app's
  shell gets a way back (Home and the other apps) from `GET /_sol/nav` (API.md §10).
- **Home:** the wallpaper, a greeting and the date, widgets (people online, my devices, the
  Sol folder's size and the device's free space), the apps, and the Inbox preview. Tapping an
  app opens its origin. Android apps connected to Sol (external apps) are in the grid and the
  sidebar too, with the launcher icon they connected with (the kit glyph when none): in the
  Android app a tap launches them natively (`SolAndroid.openApp`, android/README.md); in a
  browser they show as "Android app" and are not links. The action `sol.apps.open {id}` (also
  `sol open <app>`) opens a web app's origin in this computer's browser; for an external app,
  or on Android, it answers `not_implemented` and says where the app opens.
- **People:** contacts with presence; a person's page shows their devices, what they share with
  me (open it), what I share with them and an **Anonymous** switch (turning it on warns that an
  IP address they already saw can't be taken back); **Add a person** shows a QR code
  (`<sol-qr>`) and the link with Copy and Share (an **Anonymous** switch makes it an onion-only
  link), or pastes a link.
- **Devices:** my devices; **Add my device** shows a join QR code ("Scan with your phone's
  camera"), rename, mark as anchor, remove.
- **Inbox:** notices and approvals with Approve / Deny.
- **[Console](CONSOLE.md)** manages shared services, tunnels, app nodes and
  independent, explicitly authorized hosting routes. The local owner action
  `sol.console.overview` reads snapshots without opening any connections.
  Service edits submit `expected` to `PATCH services/{name}` with the reviewed
  name, port, HTTP flag and person IDs. A mismatch returns a conflict. Older
  clients may omit this field.
- **Settings:** a profile card at the top (my picture or letter, my name, **Change name**,
  **Change picture**, **Remove picture**; ADMIN.md §Profile), appearance (theme, accent, density, corners, glass, font, wallpaper), **Notifications** (Desktop notifications on/off; hidden where unsupported), backup words
  (show once, confirm), agents (list, revoke, **New agent key**: name, scopes picked from the installed apps' actions, expiry; the key is shown once with Copy and the exact `sol do` commands), browser sessions, advanced (endpoints,
  transports with on/off switches, sessions, network re-check).
- Phone: tab bar Home · People · Inbox · Settings. Desktop: sidebar.
- Everything updates live from `GET events`; everything a button does is also a `sol` CLI command.

## Desktop notifications

A new Inbox item on this device (an app's notice or approval, including ones from my other
devices once they reach the inbox) makes the daemon post a local notification through the OS's
own notifier: `notify-send` on Linux (with an Open button when it supports `--action`, which opens
the app's origin signed in, as `sol open <app>` does), `osascript` on macOS, a PowerShell toast on
Windows; no tool, no notification (one debug log). No push service is ever used. Each desktop notifies for
itself; an item is notified once per device (bounded id set), never when already answered or older
than a day, and only its capped title and body are shown. The switch is per device
(`<dir>/notify.json`, default on): Settings > Notifications, `sol notifications on|off|status`,
`GET/POST /admin/v1/notifications`, action `sol.notifications`. `SOL_NOTIFY=off|on` overrides the
setting; the Android shell sets `off` (it posts its own), and Android is also detected from
`GOOS=android` or `ANDROID_ROOT`.

## Retained private collection history

The local CLI admin token on a currently listed managing device may call
`GET /admin/v1/history/{id}` to preview and `POST /admin/v1/history/{id}/{review}`
to append the reviewed operations. Neither call takes a body. Browser, agent
and peer sessions have no access. The preview returns counts, skipped feeds
and a review digest bound to this source, its device list, app and local state.
A stale review fails. If an append was interrupted, preview again.

Only builtins that validate their own private collection fields may opt in.
This uses the local verified feed store as the source of truth. No imported
files, wire entries, author clocks or client-provided content establish
authority. New envelopes are ordinary local app writes. Retained field stamps,
including the original writer, preserve merge order and never grant access.
Existing readers need no update. Shared collections, grants, invitations and
unsupported schemas are excluded. Keep a working copy until results are checked.

Run the updated CLI and daemon on the managing device that still shows the
complete collections. First allow pending edits to sync. Check the expected
counts in the app, then run `sol recover-history tasks` or
`sol recover-history calendar`. Review the counts independently for each app.
For a matching preview, use `sol recover-history tasks --apply REVIEW` or
`sol recover-history calendar --apply REVIEW`, substituting that app's digest.
An empty preview does no work. Investigate skipped collections separately.
The limit is 64 MiB of scanned entries including per-record overhead per app.
Keep the manager online and check IDs, counts and exceptions on the existing
joined device. No reset, rejoin, device reinstatement or data import is needed.
A checkpoint restores current fields, including tombstones. It does not
recreate the old transport chain or suppress rejected author warnings.

### Files recovery

On the current manager with the most complete retained personal tree, first
finish syncing current writers and verify an independent copy of important
content. Run `sol recover-history files`. Review the count of eligible paths
(fields) in the personal tree, then use that same manager's
`sol recover-history files --apply REVIEW` with its exact preview digest.
A stale or interrupted attempt needs a new preview. A second successful preview
should have no further eligible paths. Do not reconnect a removed author.

Files emits only missing live directory and single-head file metadata. The
checkpoint is ignored where an existing head, historical deletion, move or
share boundary protects the path. Current records, conflicts, shared feeds,
Trash, versions, moves and settings are never replayed. A conservative skip
can leave paths needing separate investigation. The app must be updated on
the receiver to understand the new operation. The 64 MiB review limit applies.

Check a fresh replica's listing and open a known file to verify bytes from an
online source. A listing, or an original on disk on another device, is not
proof of available blob content. Recovery preserves on-demand choices and
does not recreate missing bytes.

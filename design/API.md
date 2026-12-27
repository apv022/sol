# Sol app API, v1

Status: spec, being built. This is the contract between the Sol daemon and every app. Apps are
written against this file, not against the daemon's code. If the daemon and this file disagree,
the daemon is wrong.

## How an app talks to Sol

An app is any program the daemon starts (or that a developer starts by hand) with two
environment variables:

| Variable | Meaning |
|---|---|
| `SOL_API` | where the daemon listens: `unix:///path/to/api.sock` (Linux, macOS, Android) or `http://127.0.0.1:PORT` (tests) |
| `SOL_APP_TOKEN` | this app's secret. Sent as `Authorization: Bearer <token>` on every call. Identifies the app and its scopes |

The daemon also gives the app its own socket to serve on:

| Variable | Meaning |
|---|---|
| `SOL_APP_LISTEN` | where the app must serve HTTP: `unix:///...` or `127.0.0.1:PORT`. The daemon sends the app its UI requests, action calls and incoming streams here |
| `SOL_APP_DATA` | a private directory for the app's own files and local database (`0700`) |

Everything is HTTP/1.1 with JSON bodies, except blob bodies (raw bytes) and event streams
(`text/event-stream`). Errors are `{"error": {"code": "...", "message": "..."}}` with a matching
HTTP status. Codes: `bad_request`, `unauthorized`, `forbidden`, `not_found`, `conflict`,
`unavailable` (peer offline, try later), `not_implemented`.

Go apps use `sdk/go/sol` and JS UIs use `sdk/js/sol.js`; nobody needs to write raw HTTP. The SDK
also ships `memsol`, an in-memory fake of this whole API, so apps and their tests run without a
daemon.

### Apps Sol does not run (external apps)

A program Sol does not start, such as a separate Android APK, can be a Sol app too
(design/APPS_EVERYWHERE.md M5). It is **registered**, not installed: on Android through the
`app.sol.action.CONNECT` handshake (android/README.md "For Android developers"), which ends in
`sol app connect` on the device; that is `POST /admin/v1/apps/external`
`{"manifest": {...}, "package": "org.example.music", "cert": "<sha256 hex>", "icon_png": "<base64>"}` →
`{"id", "token", "api"}`, admin token only (never a browser session).

- The manifest is validated like any (§9); `exec` is set by the daemon to `external` or
  `external:android:<package>`; `ui` is refused (Sol serves no UI for it). `folders` gives it no
  path on disk (use blobs): it names the folders whose files the app may manage through other
  apps' actions (§6 "Actions inside a folder the app was given"), each by name, never `*`, and the
  person sees them when they connect the app. The id of a Sol app (even one removed) or of
  an installed app is refused.
- The **token** is long-lived and shown only in that answer. Sol keeps only its SHA-256, so it
  survives restarts. Registering again with the same binding (re-approval) issues a new token
  and revokes the old; `sol app remove <id>` (or Settings > Connected apps) revokes it at once.
- The binding: an id registered for one package and signing certificate is refused to any
  other, and a package already registered under one certificate is refused under another.
- **`api`** is `http://127.0.0.1:<port>`: while any external app is registered the daemon also
  serves this API on loopback TCP (only `/v1/`, never `/admin/` or `/agent/`). The port is
  chosen once and kept in `<dir>/external-api.addr`; if it is taken at start Sol says so in the
  log instead of moving. Any program on the device can reach loopback: the token is the gate.
- The app calls `/v1/...` with `Authorization: Bearer <token>` like any app, events stream
  included. It does not listen, so Sol cannot call into it: actions its manifest declares
  answer `not_implemented` when called. `sol apps` lists it as `external (<package>)`.
- **Icon:** `icon_png` (optional) is the app's launcher icon, which the Android shell reads from
  PackageManager (never from the app's own claims) and draws as a 192 px PNG. The daemon accepts
  a PNG (magic bytes, header decoded) of at most 256 KB and 512×512 px, else refuses the
  registration (`bad_request`), and keeps it as `icon.png` beside the binding; each registration
  replaces it (none removes it) and removing the app removes it. `GET /admin/v1/apps` gives an
  external app's `icon` as `/app-icons/<id>?v=<version>` on the UI root (session cookie, like the
  wallpapers; `image/png`, `nosniff`). The manifest's own `icon` of an external app is listed only
  when it is a kit glyph name, never a path or URL.
- **Opening it:** the Sol app's Apps grid and sidebar list an external Android app with its icon
  (design/ADMIN.md). On Android, tapping it asks the shell (`SolAndroid.openApp(id)`, which takes
  the package from the node's app list, not from the page) to start its launcher activity; in a
  browser it shows as "Android app" and opens nothing. The action `sol.apps.open {id}` opens a
  web app in this computer's browser and answers `not_implemented` for an external app (the
  daemon has no channel to start a native app; it opens from the phone's grid).

## Names

| Thing | Format | Example |
|---|---|---|
| Person ID | base32 of the person public key (52 chars, lowercase) | `vg3bq57r…` |
| Device ID | base32 of the device public key | |
| App ID | `[a-z][a-z0-9-]{1,31}` | `files` |
| Feed name | `[a-z0-9][a-z0-9._-]{0,63}`, scoped to (owner person, app) | `tree`, `doc.4f2a` |
| Feed address | `<person>/<app>/<feed>` | `vg3b…/docs/doc.4f2a` |
| Blob hash | `sha256:` + 64 hex | `sha256:9f86…` |
| Action | `<app>.<verb>` | `files.upload` |

A **feed** belongs to one person and one app. Every device of that person may append to it. An app
can only write its own app's feeds, and read its own plus those of apps listed in its manifest's
`reads` (§9), within what is shared with me.

## 1. Identity: who am I, who is calling

### `GET /v1/whoami`
```json
{"person": {"id": "vg3b…", "name": "APV"},
 "device": {"id": "k3v5…", "name": "laptop", "anchor": false},
 "app": {"id": "files", "scopes": ["feeds", "blobs", "people", "dial", "actions"]}}
```

### Incoming requests carry the caller
Every request the daemon forwards to an app (UI, action call, stream) has:

| Header | Meaning |
|---|---|
| `Sol-Person` | verified person ID of the caller (`self` traffic carries your own ID) |
| `Sol-Device` | verified device ID |
| `Sol-Agent` | present when the caller is an agent key: its ID. Absent for humans |
| `Sol-Self` | `1` when the caller is one of your own devices or your own agent |
| `Sol-App` | on an action call from another app on this device: that app's ID |
| `Sol-Requested` | on an action call that runs because the person approved it: when it was asked for (RFC 3339). An action whose meaning ages can refuse an old one |

Apps decide by these headers, never by anything in the request body.

## 2. People: contacts and devices

### `GET /v1/people`
```json
[{"id": "…", "name": "John", "petname": "john", "online": true, "devices_shown": false,
  "devices": [{"id": "…", "name": "", "online": false, "anchor": true}],
  "shares_with_me": ["music/library"], "i_share": ["files/shared"]}]
```
`GET /v1/devices` lists my own devices in the same device shape.

A contact's devices carry a name and their own `online` only when that contact chose to show me
their devices (`devices_shown`, PROTOCOL.md §Device privacy). Otherwise show the person's
`online` alone; the device ids are there for per-device keys, not for display.

Pairing, removing people and naming them are done by the person in the Sol app (admin API), not
by apps. Apps see the result.

`name` is the name in the person's certificate. `profile_name` and `avatar` come from the
person's profile (IDENTITY.md §Profile), in `GET /v1/people` and in `GET /v1/whoami`'s
`person`: the name they chose and their picture's hash (`sha256:…`, absent until this device
holds the picture). `GET /v1/avatars/{hash}` (people scope) serves a picture this device holds,
mine or a contact's, with its real type. The Go SDK's `DisplayName()` shows a petname I gave,
else `profile_name`, else `name`. A change of my own profile, or one of my own devices coming
online, arrives as a `person` event whose id is mine.

## 3. Feeds: synced, signed logs

A feed is an append-only list of entries. The daemon signs each entry with the device key (stamped with the app ID),
stores it, pushes it to my other devices and to everyone the feed is shared with, and catches
offline devices up later. Apps build their state by reading feeds (and CRDTs on top of them, in the
SDK). **The daemon never interprets an entry's body.**

Entry:
```json
{"feed": "vg3b…/docs/doc.4f2a", "seq": 42, "device": "k3v5…",
 "time": "2026-11-19T21:03:11Z", "body": {…any JSON, max 64 KiB…},
 "hash": "sha256:…", "prev": "sha256:…"}
```
Under the hood each device of the owner keeps its own chain in the feed, so two devices
appending while offline never conflict (PROTOCOL.md §Feeds). `seq` counts from 1 per
(feed, device); `prev` chains to that device's previous entry, so a gap or a rewrite is
detectable; `hash` covers the signed entry. Apps don't usually care about `seq`: they read with
`pos`, a cursor that increases by one for every entry this device stores for that feed, in
arrival order. An entry returned by the API carries both `seq` and `pos`. Bodies over 64 KiB go in
a blob and the entry points at it.

### `POST /v1/feeds/{feed}/append`
Body: `{"body": {…}}`. `{feed}` is the feed name (own feeds only). Returns the stored entry.

### `GET /v1/feeds/{address}?from=POS&limit=N`
Reads entries with `pos >= from` (default 1, limit default 500, max 5000), in `pos` order. Works for my feeds and
for feeds shared with me (served from the local replica; never blocks on the network).

### `GET /v1/feeds?owner=PERSON`
Lists the feed addresses for this app that I can read, with their latest `pos`.

### `GET /v1/events?feeds=ADDR,ADDR&people=1&inbox=1`
Server-sent events. Event types:

| Event | Data |
|---|---|
| `entry` | a new entry in a subscribed feed (also catch-up entries after reconnect) |
| `feed` | a feed became readable or stopped being readable to me |
| `person` | a contact changed (online, devices, shares) |
| `inbox` | an Inbox item for this app changed |

Photos with the actions and feeds scopes may opt into `files=1`. A `files` event
with data `{}` invalidates its listing when the owner's Files tree changes. No
path, feed contents or permissions are passed. Reload through Files actions.
Unauthorized Files subscriptions return `forbidden` before the stream opens.

Every event has an `id`; reconnecting with `Last-Event-ID` resumes without gaps. **There is no
polling anywhere in Sol.**

## 4. Blobs: files by hash

Blobs are immutable bytes addressed by SHA-256. The daemon stores them in chunks and fetches
missing ones from whichever of the owner's (or any sharer's) devices is online.

### `PUT /v1/blobs`
Body: raw bytes. Header `Sol-Name` (optional) is a hint shown in storage views. Returns
`{"hash": "sha256:…", "size": 123}`. Uploading the same bytes twice is free.

### `GET /v1/blobs/{hash}?from=PERSON`
Streams the blob. Supports `Range` (so music and video can seek). If the blob isn't local, the
daemon fetches it from `from` (or any person who shared a feed referencing it) and caches it.
`HEAD` returns size and whether it is local.

### `POST /v1/blobs/pin` / `POST /v1/blobs/unpin`
Body `{"hashes": [...]}`. A pinned blob is kept and copied to my anchors. Unpinned blobs that no
feed of mine references may be garbage collected; released ones (below) are.

**Who can fetch a blob:** a person can fetch a blob from me only if it is referenced (by hash,
anywhere in the body) by an entry of a feed I share with them. That is the whole blob permission
rule; there is no separate blob ACL.

**Releasing a blob.** Feeds are append-only, so an old entry would reference its blobs forever.
An app that no longer needs blobs appends an entry with the one top-level field the daemon reads,
`"release": ["sha256:…", …]` (any other fields alongside): the earlier entries of that feed no
longer reference those blobs. A feed references a blob while its newest reference comes after its
newest release, in the order that merges a feed's device chains (`time` in ms, device, seq;
PROTOCOL.md §Feeds on the wire). A reference elsewhere in the releasing entry wins over the
release, and a later entry that names the blob again (the same bytes uploaded again) references
it again. A released blob stops being fetchable through that feed at once, and when no feed of
mine references it and it is not pinned (a pin wins), every device of mine, anchors included,
deletes its bytes once the release reaches it, after a short grace (one minute; bytes uploaded
again within it are kept). A release only says what the app no longer needs: content is
addressed by hash, so the app must check that nothing else it keeps in that feed holds the same
bytes. The SDK has `sol.Release`, `sol.BlobRefs` and `sol.BlobIndex` for this.

### Offloading: free this device's copy once another device has one

Scope `blobs`, and only for an app whose manifest has the whole synced folder with mode `write`
(`{"path": "*", "mode": "write"}`: Files); others get `forbidden`. Freeing space must never lose anything, so a copy goes only after another
device of mine has the bytes on its own disk, has read them back and compared their hash, and has
promised to keep them. Files uses this for "Offload"; apps that work with files in the synced
folder call Files instead (below) and need only the scope `actions`.

| Call | Does |
|---|---|
| `GET /v1/offload/targets` | my other devices, anchors first: `[{"id","name","anchor","online","ok","free","reason","message"}]`. Each connected one is asked now. `ok` false comes with a reason |
| `POST /v1/blobs/offload` `{"device","hashes"}` | has `device` get each blob, read it back and promise to keep it, then frees the copy here |
| `POST /v1/blobs/restore` `{"hashes"}` | brings blobs back, then tells the device that kept them that it need not any more |
| `POST /v1/blobs/check` `{"device"?, "hashes"}` | has the device (the one that keeps each blob when left out) read them back from its disk now; changes nothing |

The three POSTs answer with one JSON object per line (`application/x-ndjson`): progress
(`"state": "waiting" | "copying" | "checking"` with `have` of `size`), and exactly one result per
blob: `offloaded` (with `freed`), `restored`, `confirmed`, or `kept` with a `reason` and a
`message` for a person. Closing the request cancels what is not finished; what was reported
stands. Reasons:

| Reason | Meaning |
|---|---|
| `offline` | the device is not connected, or went away meanwhile |
| `full` | it has not enough free space |
| `old_version` | its Sol is too old to confirm |
| `refused` | it keeps nothing for others (a phone) |
| `stalled` | it made no progress for a while |
| `damaged` | what it read back was not the same bytes |
| `missing` | no connected device has the blob |
| `relied_on` | another device of mine relies on this device's copy |
| `crossing` | the other device is offloading the same blob to this one right now |
| `cancelled`, `failed` | |

What holds afterwards:

- An offloaded blob is still one of mine: `GET /v1/blobs/{hash}` streams it, with ranges, from any
  device that has it. What is read is cached here and trimmed again (the same way: only when
  the other device confirms again).
- The device that promised does not lose the blob to garbage collection, unpinning, its own
  offloading (`relied_on`) or its cache. Only two things end the promise: this device releases it
  (`restore`, or an offload to another device that was confirmed), or the content is deleted for
  good (a released blob, above). A device removed from my devices no longer counts.
- An offload to a second device moves the promise: the first is released only after the second
  confirmed.
- Two devices offloading the same blob to each other at the same time never both free it: one of
  them gets `crossing` or `relied_on`.

**For apps with files in the synced folder.** The Files app does this for paths, in the
background and across restarts: actions `files.offload_devices`, `files.offload`,
`files.bring_back`, `files.offload_status`, `files.offload_cancel` and `files.offload_check`
(design/apps/FILES.md "Offload"). The Go SDK has them as functions:

```go
devices, err := sol.OffloadDevices(ctx, api)                                  // choose one; anchors first
job, err := sol.OffloadFiles(ctx, api, devices[0].ID, "Music/Artist/Album")   // returns at once
for err == nil && !job.Finished() {
	show(job)                                                             // job.Done of job.Files, job.Message while paused
	job, err = sol.OffloadStatus(ctx, api, job.ID, job.Rev)               // returns when something changed
}
// job.Kept files stayed on this device; job.Items says which and why.
job, err = sol.BringBackFiles(ctx, api, "Music/Artist/Album")                 // "Download"
```

An app that has the folder in its manifest with mode `write` needs no approval for this (§6).
Without it, the call fails with `*sol.ApprovalNeeded` and the person decides in the Inbox. An
app that finds no such action (`not_found`) talks to a Sol that is too old and must leave the
files where they are.

## 5. Sharing

### `POST /v1/shares`
```json
{"feed": "tree", "people": ["<person id>"], "mode": "read"}
```
`mode` is `read` or `write`. Write means: the person's own feed with the same name is pulled in
and offered to this app as a co-author (collaborative apps merge the two). Sol never merges.
Their feed is theirs to give: a write share never makes the recipient's same-named feed readable
by itself (otherwise anyone could read any feed of a contact by write-sharing one with the same
name). The recipient's app consents by sharing its co-author feed back (`read` is enough), which it
does when it first writes into a feed shared with it for writing; until then the owner sees nothing
of it.

### `DELETE /v1/shares` (same body) and `GET /v1/shares?feed=NAME`

Sharing an app as a whole, or making a feed public, is the person's decision in the Sol app; apps
can request it through an Inbox approval.

## 6. Actions: everything a person can do, an agent can do

Each app declares its actions in its manifest (section 9). The daemon keeps a registry of every
installed app's actions and routes calls.

### Calling: `POST /v1/actions/call`
```json
{"action": "files.upload", "args": {"path": "/notes.txt", "blob": "sha256:…"},
 "person": "<optional: run on this person's app>", "dry_run": false}
```
Returns the action's output, or `{"approval": "<inbox item id>"}` when the action needs approval.

### Listing: `GET /v1/actions?app=files`
Returns the manifests' action entries with JSON Schemas, for UIs, the CLI and agents.

### Sol's own actions: the built-in `sol` app
Sol itself has actions too. The daemon lists and runs them under the pseudo-app `sol` (no process,
no manifest file) through the same `/v1/actions`, `/admin/v1/actions` and `/agent/v1/actions`
endpoints, so schemas, `--help`, `--dry-run`, `--json`, agent scopes (`sol.*`, `sol.theme.list`)
all work unchanged: `sol do sol.theme.list`, `sol do sol.theme.set --name graphite`,
`sol do sol.theme.settings --density compact` (no arguments shows the settings). They run on this
device only (`person` must be empty or me). An installed app may not use the id `sol`.

The local admin token endpoint `POST /admin/v1/updates/installed/{id}` takes
`Version` and `Channel` from the installed inventory and `Mode` set to `check`
or `apply`. It returns `Status` and `Detail` for one app. The daemon chooses
the trusted offer and checks the installation again before replacement.
Checks verify metadata only. No peer, URL or new channel is accepted as a
target. The CLI iterates locally so an individual failure leaves other apps
eligible.

Channel apps on paired hosts use a deliberately narrow separate admin endpoint:
`GET /admin/v1/devices/{device}/channel-apps` fetches the target's followed release offers;
`POST` acknowledges one exact offer with `app`, `channel` and its nonzero `seq`. Both
ends confirm same-owner membership (admin or one-time grant for remote writes); no app or third party can supply a
URL, shell command or raw package. The target resolves the release from its own followed
channels and rejects a changed sequence before installing. Exact installs leave
automatic updates off until separately enabled. A completed install is on that
host only; these endpoints do not share the app or change its permissions. The
optional `update` flag accepts only the host's installed channel and an exact current
release through the existing app rollback path. Hosted UIs use per-app/per-host local
origins inside the browser gate; an Android shortcut uses that same host identity.
There is no general remote shell or implicit public web listener.


### Output hint: `columns`
An action entry may carry `"columns": ["name","type","size","mtime"]`: the fields of each result
row `sol do` shows as table columns, in that order. Without it the CLI shows the first five scalar
fields. Times (`mtime`, `*_at`) and sizes (`size`, `*_bytes`) are formatted for reading; `--json`
output is unchanged.

### Being called
The daemon sends `POST /_sol/actions/{name}` to the app's own socket with the args as the body and
the caller headers from section 1. With `Sol-Dry-Run: 1` the app must describe what it would do
and change nothing.

### Calling another app's actions
An app may call any app's `read` actions, except one that declares `output_secret`. That one, and
an action of another app that changes something (`write`, `destructive`), is filed as an approval
for the person, whatever its own policy: the calling app is not the person, and without this any
app with the `actions` scope could act as me.

### Dry runs and approvals
A dry run of an action that needs approval runs without one only when it can't give anything away:
the action changes something (`write`, `destructive`), and neither takes nor returns a secret. The
dry run of a `read` action is the read itself, so it is filed like the real call. For an action
that changes something and has a `secret` input or `output_secret`, a dry run that would need
approval is refused with `forbidden`: make the real call.

#### Actions inside a folder the app was given
There is one exception. An action entry may say `"within": "<input property>"`: that property
holds a path of the synced folder, or a list of paths. Another app may call the action without an
approval when every path is in a folder the calling app's manifest has with mode `write`, which the
person agreed to when they installed or connected it. Paths are compared as they are: one
with an empty, `.` or `..` element, and a call that gives the property twice or in other letter
case, is not covered and becomes an approval. Only a `write` action may have `within`
(`destructive` is refused in the manifest), and only one that does no more than an app that may
write the folder can do anyway: Files has it on `files.offload`, `files.bring_back` and
`files.offload_cancel`. An agent still follows the action's own policy.

### The same actions everywhere
- **CLI:** `sol do files.upload --path /notes.txt --blob sha256:… [--json] [--dry-run]` and
  `sol do --help files` (generated from the schemas).
- **Agents:** use the same CLI with their agent key (`SOL_AGENT_KEY` or `--as-agent`); the daemon
  enforces the agent certificate's scopes, expiry and approvals. There is no separate agent protocol.
  Under the CLI, an agent calls `GET /agent/v1/actions?app=`, `POST /agent/v1/actions/call`,
  `GET /agent/v1/inbox` (its own approvals) and `GET /agent/v1/whoami` on the app API socket,
  authenticated by its certificate and a per-request signature instead of a token
  (`internal/daemon/agents.go` has the exact headers). Calls run with `Sol-Agent`; a call to a
  peer carries it too, and the peer applies its own approval policy. `sol do` exits 0 done,
  1 failed, 2 bad arguments, 3 waiting for approval (the inbox item id is printed).
- **UI:** the app's own UI calls its actions through `sol.js` like any other client.

The daemon writes every action that changes something to a signed activity log (who, which key,
optional args digest, result), readable through `GET /v1/activity`. Digests and failure
details are omitted for actions declaring secret input or output; direct admin
calls and historical records without a classified audit policy also omit details.
Historical signed feed entries are retained unchanged for replication. The optional
`audit_version` on activity and approval records identifies the audit policy.

## 7. Dial: live streams to a peer's app

My own devices and my contacts may dial any app (sharing is not required: a call or a terminal
has no feed); the app decides by the caller headers. `path` is a plain path and never under the
reserved `/_sol/`. On my own devices an app may dial only itself (`forbidden` otherwise): the
stream arrives as me, so another app's would be a way around its actions and their approvals.

For things that aren't data sync: streaming playback negotiation, calls, terminals.

### `POST /v1/dial`
```json
{"person": "…", "app": "music", "device": "<optional>", "path": "/stream"}
```
The daemon upgrades the HTTP connection (`101 Switching Protocols`, `Upgrade: sol-stream`) and
it becomes a raw byte stream to the target app. The target app receives it as an upgrade request
on its socket at `path`, with caller headers.

## 8. Inbox: notices and approvals

### `POST /v1/inbox`

With inbox scope, set device to one other paired device ID and to to "self" or your
person ID for a notice without an action. The SDK posts to /v1/inbox/device so older
daemons fail closed. Optional thread is an opaque chat ID. Supply a fresh event ID
per occurrence and reuse it on retry. Deduplication lasts while the receiver keeps
the item and is scoped by app and sending device. Unknown device returns not_found,
offline returns unavailable. No queue. A matching device and item ID acknowledge
remote storage only. A lost response is uncertain. Contacts cannot specify routes.
Without device the original semantics apply.
```json
{"kind": "notice", "title": "Album added", "body": "…", "to": "self"}
{"kind": "approval", "title": "Delete 3 files?", "action": {"action": "files.delete", "args": {…}}}
```
An approval for another app's action (or Sol's own) also needs the `actions` scope. At most 100
approvals of one app or agent wait at a time; one more answers `unavailable`.

`GET /v1/inbox` lists this app's items newest first: `id, app, kind, title, body, from, time,
answer, action, args_digest, secret_args, agent, outcome, error` and, once, `result`.

Notices appear in the Sol app (and as an OS notification when `to` is `self` and the person allows
it). An approval is answered by the person on the device it was filed on (the inbox is per device
and never synced); on approval the daemon runs the stored action as the requesting principal (the
app, and the agent when an agent's call needed it), records the outcome on the item, and then an
`inbox` event reports the answer.

### What the inbox keeps, and for how long
Action args and outputs are request and response bodies, so the inbox (`<SOL_DIR>/inbox.json`,
`0600`, written atomically, never synced, never logged) keeps as little of them as it can:

- **Open approval:** the call (`action` with its `args`) and `args_digest` (`sha256:<hex>` of the
  args, the same digest as the activity log; omitted for sensitive or unclassified
  actions). Args the action's input marks `"secret": true`
  (section 9) are stored and shown as `"••••"` and `secret_args` is `true`; their real values are
  held in memory only, so the person still sees what they approve and the app gets the real
  values when it runs. If the daemon restarts before the answer, such an approval is answered
  `expired` with error `unavailable` ("make the call again"); an approval without secret args
  stays open across restarts.
- **Answered approval** (`approved`, `denied` or `expired`): only the action's name (and person),
  `args_digest`, the `answer`, and once the action ran, `outcome` (`ok` or `error`) with the
  `error` code and message (generic for sensitive or unclassified actions). No args
  and no output. Legacy approval fingerprints and unclassified failure details are
  removed from the local Inbox on startup.
- **Output** of an approved action: never written to disk. It is held in memory for the waiting
  requester and handed over once, in `result`: to the requesting app by `GET /v1/inbox` (its own
  requests), or to the agent by `GET /agent/v1/inbox` (its calls; `sol do` prints the item id to
  poll). It is dropped once handed over, after 10 minutes, or when the daemon restarts; after that
  the item shows `outcome` without `result`. The person approving also gets it in the reply of
  `POST /admin/v1/inbox/{id}/approve` (`sol inbox approve`), unless the action declares
  `output_secret`; the Inbox listing never shows outputs.
- Dismissing an answered approval or a notice removes it; past 1000 items the oldest answered
  ones go first.

An older `inbox.json` with args or results on answered approvals is scrubbed (and rewritten)
when the daemon starts.

## 9. The manifest: `app.json`

Every app ships one. Installing an app is: put the executable and `app.json` in place and run
`sol app install <dir>` (or drop it in the apps directory). Removing it is the reverse. That is
the whole "plug and play" contract.

```json
{
  "id": "files",
  "name": "Files",
  "version": "0.1.0",
  "description": "Your files on all your devices, shared with people you choose.",
  "exec": "sol-files",
  "ui": "/",
  "icon": "icon.svg",
  "scopes": ["feeds", "blobs", "people", "actions"],
  "runs_on": ["any"],
  "actions": [
    {"name": "files.list", "description": "List a folder.",
     "input": {"type": "object", "properties": {"path": {"type": "string"}}},
     "effect": "read"},
    {"name": "files.delete", "description": "Delete files or folders.",
     "input": {"type": "object", "required": ["paths"],
               "properties": {"paths": {"type": "array", "items": {"type": "string"}}}},
     "effect": "destructive", "approval": "agents"}
  ]
}
```

| Field | Meaning |
|---|---|
| `exec` | program to start, relative to the app directory. First-party apps are built into the `sol` binary and use `"exec": "builtin:files"`; apps Sol does not run get `external[:android:<package>]` from the daemon ("Apps Sol does not run") |
| `ui` | path the app serves its UI on; omit for headless apps |
| `scopes` | API areas the app may use; the person sees them when installing |
| `runs_on` | `any`, or `anchor` for apps that only run on always-on devices (e.g. a music indexer) |
| `folders` | lens apps: subfolders of the synced folder the app may use on disk, with mode, e.g. `[{"path": "Music", "mode": "read"}]` or `[{"path": "*", "mode": "write"}]`. The daemon passes the folder root as `SOL_FILES`. Mode `write` also covers other apps' actions on paths inside it (§6) |
| `reads` | other apps whose feeds this app may read, e.g. `["files"]` (Music reads the Files tree to stream peers' music by blob hash); never the password vault's (`raypass`, `solcrypt`) |
| `effect` | `read`, `write` or `destructive` |
| `approval` | `never` (default for read), `agents` (agents need approval), `always` |
| `within` | on an action: the input property that holds paths of the synced folder (§6 "Actions inside a folder the app was given") |
| `secret` | on a property of an action's `input` (at any depth, in `properties` or `items`, never on the input itself): its value is a secret (a password, a seed, a key). A call waiting for approval holds it in memory only and every view shows `"••••"` (section 8). Apps get the real value |
| `output_secret` | on an action: its output is a secret. When an approval runs it, the output goes only to the waiting requester, once, from memory; never to disk, the activity log or the approver's reply (section 8) |

## 10. Opening an app's UI

The daemon serves each app's UI at its own origin, `http://<app>.localhost:<port>/`, so apps
can't read each other's cookies or storage. Requests to that origin are passed to the app's
socket with caller headers (always `Sol-Self: 1`; the UI is mine). The path `/_sol/` on that
origin is reserved: it is the bridge `sol.js` uses to call this API with the app's own token,
after the daemon checks the `Host` and `Origin` headers.

`/_sol/theme.css` on every app origin is the active theme (design/UI.md "Themes"); a
`theme` event on every app's events stream (no subscription flag needed), with data
`{"name": "graphite", "settings": {"scheme": "auto", "accent": "", "density": "comfortable", ...}}`,
tells open UIs to swap it live. `sol.js` and `kit.css` handle
this, so apps do nothing.

`GET /_sol/nav` on every app origin is the way back to Sol, so no app builds navigation of its own:
`{"home": "http://localhost:<port>/", "apps": [{"id", "name", "icon", "url", "current"}]}`.
`current` marks the app asked. `icon` is a kit glyph name, or where this origin serves the app's own icon
(`/_sol/app-icons/<id>?v=<version>`, below). Connected Android apps have `android: true` in place of a `url`.
The Android shell opens them by Sol app ID through the same bridge as Home. It is read-only, behind the same
origin and sign-in checks as the rest of `/_sol/`, and never reaches the API. `ui/kit`'s
`<sol-app-shell>` fetches it once per load (cached in localStorage for the first paint) and adds a
"Sol" group (Home plus the apps) to the sidebar, or on a phone a home button in the bar that opens
a sheet; `<sol-nav>` is the same button for apps that lay out their own page.

Every app origin and the UI root also serve what makes it an installable web app (design/APPS_EVERYWHERE.md M1),
all `GET`, with no sign-in (a browser fetches a manifest without cookies; nothing else is exempt, and these hold
only the app's public name and icon): `/_sol/manifest.webmanifest` (`name`, `short_name`, `description` from
app.json, `id`/`start_url`/`scope` `/`, `display: standalone`, icons), `/_sol/icon.svg`, `/_sol/icon-192.png`
and `/_sol/icon-512.png` (a built-in app's icon rendered from the kit by `make icons`; a third-party app's own
PNG/SVG `icon` file, else a generated coloured square; the UI root serves the Sol logo), and `/_sol/sw.js`
(`Service-Worker-Allowed: /`): the service worker that caches the app shell and shows "Sol isn't running" when
the daemon is down, and never caches API data. `sol.js` adds the `<link rel="manifest">` and icon and registers
the worker, so apps do nothing. `sol open <app>` opens an app's origin; `sol launcher on` adds an app-menu
entry per app.

**An app's own icon** in the sidebars, the grid and the phone's sheet is the image file `icon` names in app.json (SVG, PNG,
JPEG or WebP inside the app's directory, at most 512 KB). An app that names none is asked for its page once per version, and
the icon that page declares (`<link rel="icon">`, an SVG first) is used, so a web app normally has nothing to do. Without
either, or while the app isn't running, its tile shows the first letter of its name. Bundled apps use a kit glyph. The type
comes from the bytes, and an icon is served with a policy that lets an SVG draw and nothing else.

A peer's app is opened locally the same way: `http://<app>.<petname>.localhost:<port>/` is
proxied to that person's app over Sol.

Every app and peer origin is signed in like the UI root (ADMIN.md "Who may use it"): apps trust
`Sol-Self: 1`, and loopback is reachable by other OS users and other Android apps. A browser of
the daemon's own OS user is let in by the connection's owner; any other browser holds the
origin's own `sol_app` cookie, got by a one-time code from the root's session (an unsigned page
load is sent through `http://localhost:<port>/_sol/open`, which sends it back signed in). And
whoever is signed in, a request that changes something must carry the origin's own `Origin`, and
a GET from another site must be a top-level navigation, so no other page in the browser (a
website, a contact's app, another app) can drive an app.

## 11. What this API deliberately does not have

- No raw network access, no sockets to arbitrary hosts: apps reach people, not addresses.
- No access to keys, ever. Apps ask the daemon to sign (entries, actions).
- No merging, no schema for entry bodies: that is the app's job, helped by the SDK.
- No polling endpoints.

### SolCrypt v1 compatibility

Only the solcrypt manifest may request raypass-v1 with feeds. Installing this package
or approving Android Connect grants access to the owner's existing raypass/keys and
raypass/vault encrypted feeds. It confers no contact, action, sharing or appdata rights.
The new app never signs a second feed namespace. Remove the legacy registration only
after checking an encrypted backup, recovery password and drained outboxes on every
device. Keep the old installer, signer and local data. Roll back by stopping and
removing the new registration and reauthorizing the old one. No grants transfer.


### One-time paired host app approval

On an admin host, `POST /admin/v1/devices/{device}/channel-app-grant`
authorizes a listed same-person device to perform one install or update on
this host. Body: `{"app":"demo","channel":"…","seq":1,"update":false}`.
A review request posts the same choice with `preview: true` to `channel-apps`.
The selected host checks the signed artifact and returns its manifest scopes,
feed reads and folder access without running it or consuming a grant.
The tuple must match a currently available signed offer for this host.
The grant does not elevate device roles or authorize any other endpoint;
it expires after five minutes, is not persisted, and is consumed atomically
before the operation starts. A failed attempt after consumption requires a
new approval. `DELETE` on the same endpoint revokes an unconsumed grant,
without undoing an already started operation. This controls who can request
installation; host binaries still require a trusted publisher.

### Linux desktop consent

Only an authenticated same-user loopback browser on the pinned settings origin
can POST to `/admin/v1/solnet/authorize`, `/admin/v1/solnet/split-dns` or
`/admin/v1/solnet/check-route`. All three require a live cookie, matching
Origin and same-origin Fetch Metadata. No agent action accepts credentials
or helper arguments. Status may offer `authorization` (polkit or terminal)
or `dns_action` (start, apply or terminal). Starting inactive resolved
requires the separate `X-Sol-Start-Resolved: yes` confirmation. Authorization
returns the old pid and restarting flag. Confirm the new process and verify
the kernel route to the private resolver before reporting success.

### Internet via Anchor (`sol.solnet.exit`)

In the normal build, admin API only (agents and apps are refused). `operation` is one of
`status`, `on`, `off` on a client and `offer`, `unoffer`, `authorize`, `revoke` on an Anchor.
`device` is an exact 52-character device ID (the Anchor for `on`, the client for `authorize` and
`revoke`). A single client choice includes explicitly shared private subnets.
Use the Anchor CLI to administer the offer. See [Linux system networking](LINUX_NETWORK.md)
for the opt-in system package. The main daemon runs without network capabilities.
`serve.network_service` indicates a responding dedicated Anchor network service.
`sol anchor setup` previews the missing forwarding flags. `--review` shows the
installed units. `--apply` requires confirmation and ordinary system authorization
for temporary forwarding. Stopping the forwarding unit restores changed flags.
Forwarding changes apply host-wide. Check existing firewall and IPv6 router policy.
Use `sol anchor status`, `sol anchor offer` (internet only) or
`sol anchor offer --subnets 10.77.0.0/24` (internet and the named subnets for every
authorized exit device), then `sol anchor authorize --device ID`. Use
`sol anchor revoke --device ID` or `sol anchor unoffer` to withdraw access.
The CLI sends `share_subnets=all` for explicit subnet offers. Legacy lists remain
paused until explicitly offered again. Only a device the signed list marks Anchor can offer or authorize; only a
listed sibling can be authorized. `--dry-run` reports what would change. Platforms without a
verified OS layer answer `not_implemented` with the reason. No URL, command, route or secret is
accepted.

Every exit operation and `sol.solnet.status` return an `exit` object: `available` and
`unavailable` (this device as a client), `mode` (`off|anchor`, the user's choice), `anchor`,
`state` (`off|connecting|active|blocked|failed`) and `reason`, `guard` (the OS block is
installed), `handshake` (`recent|stale|pending|unknown`), `tunnel` (assigned addresses and the
in-tunnel DNS servers), `home_lan` (`requested`, granted `routes`) and `serve` (`available`,
`unavailable`, `anchor`, `offer`, offered `home_lan`, and `clients` with `device`, `name`,
`home_lan`, `connected`, `since`). `active` means a WireGuard handshake with the Anchor completed
and capture points at it; it does not prove the Anchor's own internet works. Mode and state are
separate: a lost Anchor leaves mode `anchor`, state `blocked` and the guard up until it returns
or the user chooses Off. Design and verification: design/ANCHOR_EXIT_REVIEW.md.

### Selected app host

`sol.apps.host --device ID` and `GET /admin/v1/devices/{device}/channel-apps/status`
read the selected device ID, running Sol version and followed-channel count.
Only the same person's listed devices may query the peer endpoint. Older hosts
can still return offers without status. Matching installed channel offers may
include process state and a previous version kept locally. Neither field
authorizes rollback or establishes application-level health. Channel sync
does not authorize remote replacement of Sol itself.

### Hosted native UIs and updates

Apps groups native installations by manifest ID. A location (This device or
“Gitbox · Homelab”) selects one independent data set. Remember that exact
device, require a choice on ambiguity and never fail over. Local platform
integrations are optional. An Anchor is optional too. Shared Services keep
their own login and never supply Apps entries. Storing a project in SolDrive
does not register its editor.

An installed external process declares `paired_ui: true` and an absolute
local UI path. Sol applies the same rule on every eligible device, subject to
the manifest's runs_on constraints. A compatibility reader recognizes only
known, byte-identical pre-declaration Gitbox manifests. That reader grants
no publisher trust. New or edited packages must declare the capability.
`sol.apps.hosted` discovers only eligible installations over a current
same-person device session. Recheck on every UI request. Preserve the
authenticated caller, isolate origins and reject internal routes. Content
sharing is independent. Never forward to a user-selected URL or port.

Hosted native app updates require an existing trusted followed Sol channel,
a specific newer signed platform release, existing admin or exact grant,
unchanged permissions and signed confirmation of no data migration from
the installed version. The first line of signed release notes must be
`Sol-No-Data-Change-From: <version>`. Publishers must test rollback first.
Schema changes require a separate verified backup/restore procedure.
The host owns the job and reports progress and health after reconnection.
No automatic updates or device administration are implied.

Acceptance checklist: browse a private synthetic Gitbox commit from the
launcher without a client install, verify location persistence, offline,
revocation, forbidden requests, landing paths and Shared Services separation.
Exercise signed update, duplicate, disconnect, health failure and rollback.
Repeat on Android hardware before claiming device support.

Use `sol.apps.update-hosted` with id (manifest ID), device, channel, seq (decimal string),
from and to from the hosted offer. The signed no-data-change line is
specific to this app and predecessor. It asserts that replacement of the
bundle alone is reversible and that the app serves a nonempty HTTP 200
at its declared UI path when ready. A manifest alone cannot enable one-tap
updates. Changes to executable, landing route, platform constraints or
permissions require separate review. Jobs and rollback copies are per app. Dry run checks that exact offer without
consuming the grant. The host accepts only a current admin device or an
unexpired single-use approval for that device and release. Closing the
browser or losing the session does not cancel accepted work. Reopen Apps or
refresh to read status. Job status is in memory for the daemon lifetime.
Installed version and the previous release are on disk. Host power loss
during replacement is outside this guarantee.

Host Sol version and channel count are read-only. They cannot establish
that a core update is available. There is no remote Sol update action.

### Disposable Gitbox check

On Linux amd64, set `SOL_GITBOX_TAR` to the absolute path of Gitbox
v0.3.0's gitbox-linux-amd64.sol-app.tar (release SHA-256
`29c93dbfb9278c846f0a282014c474007b9550e705572af2ce7d49bc6f3fba2b`).
Run `go test -race -count=1 -v ./internal/e2e -run TestHostedGitbox`.
The test builds a private synthetic history and uses disposable channel
keys. Set `SOL_GITBOX_UPGRADE` to an independently built 0.3.1 bundle to test the real replacement. Otherwise synthetic candidates reuse the executable and explicitly declare paired_ui, change the
manifest version or deliberately fail to launch. They are test artifacts only.

Optional `SOL_GITBOX_BROWSER` names a test driver executable called with
the client launcher URL, step and commit hash. For browse, open #/apps,
follow Gitbox · Homelab in the sidebar, then orchard and its commit. For
update, click Update on Homelab, wait for Downloading and close the browser.
For reopen, start a fresh profile, verify Healthy and repeat the commit
check. The Go harness holds the mirror until the update step returns.

### Android client capabilities

An optional manifest array `android` requests individual client features.
Old manifests get no new access. These declarations confer no background
authority and do not change hosting, channel trust or Android permissions.

* `notice-thread` is for an Android APK registered through CONNECT. A tap
  re-reads the open inbox record, same-owner sender membership and local
  app binding. Sol verifies the installed signer and targets only the bound
  package's launcher. Extras `sol.app`, `sol.device` and `sol.thread` are
  separate identifiers. Thread is an opaque ASCII token of 1–128 letters,
  digits, dots, underscores or dashes, excluding dot and dot-dot. Verify
  access in the receiving app. Android intent extras are never credentials.
  The current Raygent client still needs its legacy chat extra.
* `media-backup` is reserved for the local Photos builtin. Android media
  permission and explicit native album selection enable background import
  of originals to Files. Revoke or Off stops future imports and leaves
  camera originals and previous Files copies untouched.
* `microphone` requests foreground WebView audio capture at an installed
  local app origin. Android RECORD_AUDIO and one-use native consent are
  both required. Notes owns its private native recorder and upload format.
* `share-file` requests a user-confirmed Android chooser for one file.
  The app serves GET /raw?path=… on its own local origin. No redirects,
  remote URLs or other origins. Call `shareFile(url,mime,name)` from `sdk/js/sol.js` in a user gesture
  on the top page. A true return means queued for review only.

Sol Home can revoke ongoing capture and pending consent. File handoff
cannot recall bytes already delivered to a chosen recipient. Hosted pages
and Shared Services cannot request these local bridges. Legacy defaults
apply only to the bundled Notes, Photos and Files implementations.

### Installed update source

An optional manifest object `updates` describes the existing Sol channel
protocol. Example for a signed computer bundle:

    {"updates":{"method":"sol-channel","format":"sol-app","publisher":"install"}}

The app ID comes from the enclosing manifest. The platform comes from the
signed artifact. `install` binds to the exact followed signing key selected
at channel installation. It grants nothing to a manually copied directory.
An exact public channel ID may be used instead. APKs registered through
CONNECT must use format `apk` and an exact channel ID. Display that publisher
during connection. The installed package and signer come from Android.
Neither a web page nor a manifest may supply an executable update command,
package destination, arbitrary release URL or replacement key. A change of publisher or repository requires a separate reviewed install.
Computer hosting excludes Android, including the emulator shell. Running
local phone apps is separate.

### Installed update trust

Install a signed bundle from a followed channel with `sol do sol.apps.install`
using its ID, channel and sequence. Sol saves the signing key, followed onion,
manifest declaration, artifact kind, version and sequence on the host. A
signed channel may name HTTPS mirrors for individual verified blobs. Redirects
stay on that origin, with GitHub release delivery restricted to its repository
and dedicated asset CDN. The host rejects a different onion even for the same
key. An undeclared bundle may add a declaration for its existing channel
during a signed update. Subsequent releases must retain it.

A separately installed desktop bundle can describe a GitHub Latest channel.
Replace the placeholder below with the actual public signing fingerprint.

    {"updates":{"method":"github-channel","repository":"owner/repo","publisher":"<fingerprint>","format":"sol-app"}}

For a new desktop installation, verify the publisher fingerprint independently,
then run `sol app bootstrap ID owner/repo FINGERPRINT [ARTIFACT_SHA256]`.
This local administrator operation fetches the signed Latest record and only
installs a matching bundle for this computer. The optional digest must identify
that exact platform bundle. Existing installations are never overwritten.
Subsequent manual updates use `sol update --apps`. Automatic updates stay off.
Only the local admin token may call `POST /admin/v1/updates/bootstrap/{id}`.

For desktop UIs, a signed first release-note line of
`Sol-No-Data-Change-From: INSTALLED_VERSION` opts into verified restart and
rollback on bulk and individual updates. Sol checks the old landing page
before replacement, keeps its bundle, then checks the new page after restart.
Failure restores and rechecks the old bundle. This does not snapshot mutable
data. Never set this marker for a migration. Back up data and use the
publisher's reviewed migration procedure for schema changes.

After independently checking the fingerprint and repository, the local owner
can bind that exact installed version with
`sol app trust-updates ID VERSION owner/repo FINGERPRINT`. The manifest alone
never authorizes a check. Settings, `sol update --app ID` and `sol update --apps`
read the same binding. The repository must publish a signed `sol-channel.bin`
with a single HTTPS mirror for the selected platform in that repository's
`releases/download/vVERSION/` directory. A checksum file alone is insufficient.
A local check on the host also makes a verified repository offer available
to a paired manager for an opted-in app. Directory reads alone never contact
GitHub. After a host restart, repeat the check. The host re-fetches and matches
the reviewed release digest before installation. Hosted updates require the
signed no-data-change statement and a successful health check. The client never
downloads the desktop binary. The original followed-channel flow remains
available for channel-bound apps.

Use `sol app revoke-updates ID VERSION` to block future desktop updates.
Reapprove the same repository with the original command, or use
`sol app trust-updates ID VERSION sol-channel FINGERPRINT` for a previously
installed channel still followed at the same address. Revocation preserves
rollback and the release sequence. Reapproval leaves automatic updates off.
Only the local admin token may call `POST /admin/v1/updates/source/{id}`.

**Migrating older installs.** A signed desktop receipt with a positive sequence
keeps its existing key and follow history, including unfollows. Without follow
history, only the original Settings receipts matching the frozen Raygent,
Raychat, Ares or SolCrypt publisher and repository qualify. Unbound manual copies
require explicit approval of the original tuple or a reviewed channel install.
Legacy Android registrations still require their original package, signer
and publisher. Retire each compatibility pin after its undeclared receipts
and APK registrations have migrated. Add new publishers through the SDK.
Sol and Sol Mobile use separate bootstrap pins and cannot be app targets.

For a separately connected Android client the GitHub method also requires
`format: "apk"`, `package` and `cert` (64 lowercase hex characters, SHA-256).
These are constraints checked against Android's installed package and signing
certificate, never instructions to install another package. For a followed
Sol channel, these two constraints may be omitted together. Confirm the
publisher and source at Connect. A signed download still requires Android's
package upgrade checks and the user's confirmation. Disconnect the app to
remove its declared source.

### Moving a direct installation onto a followed publisher

Use a local administrator shell. This is a separate owner decision, not a
normal update. Verify the publisher fingerprint and contact address out of
band. Obtain a tested backup, pause writes, and disconnect public ingress.
Follow that exact channel in Apps. Do not remove or rename the app.

```sh
sol app adopt git 0.3.0 "$FINGERPRINT"
# Review the channel, sequence, version, scopes, folders, reads and paired UI.
# Use the exact offer digest from that preview only if you approve.
sol app adopt git 0.3.0 "$FINGERPRINT" "$OFFER" paired-ui
sol do git.list --json
sol update --app git --check
sol update --apps --check
```

Use `local` instead of `paired-ui` for a candidate without paired access.
Only the local admin token can post to `/admin/v1/updates/adopt/{id}`.
The first command downloads and checks without running the candidate.
The second rechecks the specific app and version, current signed offer,
publisher and source, masked by neither an existing binding nor an active
revocation. The proposed desktop bundle must declare sol-channel, preserve
the executable, landing route, device support, scopes, reads, folders and
Android capabilities. Only UI apps with a healthy before/after probe qualify.
The first signed notes line must be `Sol-No-Data-Change-From: 0.3.0`
(substitute the actual previous version). A developer must test compatibility
before making that statement. Sol does not restore databases.

Check repository tips, visibility, access revocations and paired access before
reenabling writes or publication. A failed health check attempts to restore
the old executable with no new publisher grant. After success, use
`sol do sol.apps.rollback --id git` to restore the previous package. The
approved source and sequence hold survive rollback. Use `sol app revoke-updates
git 0.3.0` to disable that source. If recovery itself fails, keep access
paused and restore the known-good private backup. For a publisher change,
stop updates and review a separate migration with tested backup and restore.
Never accept an offer as authority to change its own key.

Gitbox 0.4.0 requires an authorized signed release for ID **git**. Its source
and a provenance attestation do not supply that authority. The isolated
regression uses a disposable signer, the original 0.3.0 archive and a 0.4.0
source build, without contacting an official channel.

```sh
make build
SOL_ADOPT_CLI="$PWD/bin/sol" SOL_GITBOX_TAR=/absolute/old.tar \
  SOL_GITBOX_ADOPT=/absolute/new.tar go test -race -count=1 -run '^TestDirectAdoption$' ./internal/e2e
```

## Optional service operators

A native app may declare `"operator":{"service":"albums","description":"Public gallery"}`
as an untrusted display suggestion. The [optional node contract](CONSOLE_NODES.md)
adds owner-only lifecycle hooks. Generic HTTP services require neither.
Existing app IDs, signed sources, personal grants and data stay independent.
See [Private Share, Host and Publish](CONSOLE.md) for separate consent boundaries.

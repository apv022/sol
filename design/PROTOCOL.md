# Wire protocol, version 4

Status: spec for tickets C3–C5. Builds on the PoC handshake (`~/solbak/docs/PROTOCOL.md`, version
1), keeping its good properties: silent to scanners, no clocks, fresh challenges, transport
agnostic, version negotiated in the first 8 bytes. New in v2: **both** sides prove their identity,
identities are people (via [IDENTITY.md](IDENTITY.md)), and a connection becomes a long-lived,
multiplexed **session** instead of one stream per request.

Version 3 (2026-12) added **post-quantum end-to-end encryption** of every connection (§Post-quantum
encryption), independent of the transport; version 4 made every signature ML-DSA-87
([PQ_IDENTITY.md](PQ_IDENTITY.md)): `D_a`, `D_b`, `R_pub` in the handshake are ML-DSA-87 public
keys (2592 bytes), signatures are 4627 bytes, and a Request frame may be up to 65535 bytes.
Clean break again: this build speaks only version 4. An older node gets the standard "update Sol"
answer from the hello prefix, nothing more, so all of
a person's devices (desktop and the Android app, which run the same node) and their contacts must
update together. There is no downgrade to a version without the post-quantum exchange.

## Transports underneath

The handshake runs on any byte stream. Since version 3 confidentiality no longer depends on the
transport: every session is end-to-end encrypted by Sol itself (§Post-quantum encryption), and the
transport's own encryption below is a second layer. That matters because all of these rest on
elliptic curves (X25519), which a quantum computer breaks: traffic recorded today could be read
later. TLS direct also negotiates Go's hybrid X25519MLKEM768 by default.

| Transport | Encryption | Used for |
|---|---|---|
| LAN / direct TLS | TLS 1.3, self-signed cert whose key is the device key `D` (pinned, no CAs) | same network, or direct reachability |
| WireGuard direct | WireGuard (keys exchanged in endpoint records) | across NATs with hole punching |
| relay via own device | the relayed bytes are TLS end to end between the two devices | symmetric NATs |
| Tor | onion service with client authorization | fallback, always available |
| clearnet | none (tests only, refuses non-loopback unless forced) | the e2e tests |

### Default transports and where tor comes from (built in C10)

A new setup (`sol init`, or plain `sol` on a fresh machine) turns on **WireGuard direct, TLS
direct and Tor** together: `wg` on a free UDP port, `direct` on the TCP port of the same number,
and `tor`. Path ranking (§Liveness and healing) picks the best per peer, so nothing else needs
choosing. `sol init --transport` is repeatable (or comma-separated) to pick a different set;
existing setups change theirs with `sol transports list|enable|disable <name>`, `POST
/admin/v1/transports/{name}` `{enabled}`, the `sol.transports.*` actions or the switches in the Sol
app's Settings → Advanced (kept in `config.json`; the last transport stays on). Turning one off
stops it and re-signs the endpoint record without its address.

Tor never holds up startup: the daemon is usable on WireGuard and TLS while tor launches and
bootstraps; the endpoint record keeps the last known onion meanwhile and gains it again when tor
has registered it, and is pushed to every peer then. A machine without any tor runs without it
(the transport shows `failed` with the reason).

The tor program comes from the first of (`internal/runtime`):

1. **the platform's**: `SOL_TOR_BIN`, else `tor_bin` in `config.json` (`sol init --tor-bin
   <path>`). It runs without a checksum check, because the platform already verified it: Android
   sets `SOL_TOR_BIN` to the signed APK's `lib/<abi>/libtor.so`. Its `--version` is logged. A
   named file that is missing is an error, not a silent fallback.
2. **bundled** (desktop release builds, `make build-bundled`): tor 0.4.9.16 from the Tor
   Browser 16.0.1 expert bundles, fetched by `scripts/fetch-tor.sh`, which checks every signature
   against the Tor Browser key `EF6E286DDA85EA2A4BA7DE684E2C6E8793298290` (fetched by WKD into a
   throwaway `GNUPGHOME`) and every tarball against the signed `sha256sums-unsigned-build.txt`.
   tor and its shared libraries (Linux: libcrypto, libssl, libevent; macOS: libevent) are
   embedded, extracted to `<data dir>/bin/<os>-<arch>/`, each checked against the SHA-256 pinned
   in `internal/runtime/bin/checksums.json` (an unpinned or changed file refuses the whole
   bundle), and run with that folder on `LD_LIBRARY_PATH` (`DYLD_LIBRARY_PATH` on macOS). If it
   can't run, the next provider does, and why is logged.
3. **native**: a tor on `PATH` (development: `apt install tor`).

### Tor client authorization (built in C6b)

A device's onion lists one ClientAuthV3 key per device allowed to reach it, and Tor serves its
descriptor to nobody else, so a stranger who learns the address can't even tell it is up. The keys
are derived, never sent: for owner device `O` and client device `C`,

```
shared = X25519(pair_O, pair_C)   pair = the device's X25519 pair key, in its device-list entry
key    = X25519 private key SHA-256("sol tor access v2" | Ref(O) | Ref(C) | shared)
```

`O` lists the public half, `C` installs the private half (`ONION_CLIENT_AUTH_ADD`) before dialing.
The endpoint record's `access` for the onion is `x25519-dh1`, which says only that: a record is
seen by everyone it is relayed to, so it must never carry a per-peer secret. The set on `O`'s onion
is: every device in my device list (including `O` itself, so an onion with nobody else on it is
still closed), every device in the newest list of every contact, and one key per pending pair or
join secret, `SHA-256("sol tor pair v1" | secret)` as an X25519 private key, which whoever holds
the link derives too (and `sol restore --from <link>` uses). It is recomputed whenever my device
list, a contact's device list, the contacts list or the pending secrets change, and the onion is
re-added (`DEL_ONION` + `ADD_ONION` with the same service key, so the same address) only when
the set really changed. Tor is never sent `SIGNAL NEWNYM` (it drops installed client-auth keys).
Removing a contact or a device takes its keys off at once; their tor still holds a key that no
longer matches anything.

## Handshake

All integers big-endian. A frame is `u16 len | bytes` (1..16384); a bundle frame, which carries an
identity bundle, is `u32 len | bytes` (1..1 MiB). The handshake must finish within 45 seconds.

```
caller                                         callee
 | ClientHello "SOLH" | u16 min | u16 max        |   min=max=4 in this build
 |---------------------------------------------->|   anything else: close, send nothing
 | Hello "SOLH" | min | max | D_b | nonce_b      |   no common version: 8-byte prefix, close
 |       | X25519_b (32) | ML-KEM-768 ek_b (1184)|
 |<----------------------------------------------|
 | Request frame (JSON) + identity bundle frame  |
 |---------------------------------------------->|   verify chain + sig, then decide
 | Accept: 0x01 | frame: identity bundle | sig_b |   or close with nothing sent
 |<----------------------------------------------|
 |== AES-256-GCM records: session (mux) or result =|
```

`D_b` is the callee's 32-byte device public key; nonces are 32 random bytes.

### Request

| Field | Meaning |
|---|---|
| `v` | negotiated version (4) |
| `op` | `session`, `pair` (add a person), `join` (add my device), `recover`, `probe` (check a path) |
| `device` | caller's device public key `D_a` (base64) |
| `nonce` | caller's 32-byte nonce `nonce_a` (base64) |
| `secret` | one-time secret, `pair` and `join` only |
| `name` | `join` only: the joining device's display name (optional) |
| `person`, `rsig` | `recover` only: `R_pub`, and R's signature of `T` |
| `kx` | caller's key exchange: X25519_a (32) \| ML-KEM-768 ciphertext to `ek_b` (1088), base64 |
| `sig` | caller's signature (below) |

The identity bundle frame follows (IDENTITY.md §The identity bundle), binary encoded.

### Signatures

Transcript, with `lp` as in IDENTITY.md:
```
T = lp("sol handshake v4") | versions(10 bytes, as in v1) | lp(D_a) | lp(D_b)
    | lp(nonce_a) | lp(nonce_b) | lp(op) | lp(secret) | lp(sha256(bundle_a))
    | lp(X25519_b | ek_b) | lp(kx)
    [ | lp(name) for join, lp(R_pub) for recover ]
```
The caller signs `T` with `D_a`. The callee, if it accepts, signs `T | lp(sha256(bundle_b))` with
`D_b`. Both nonces and both device keys are covered, so each signature is valid for exactly one
connection between exactly these two devices, and neither side can be impersonated even on a
transport that doesn't authenticate the callee (unlike v1).

### Post-quantum encryption (version 3)

Both key-exchange messages are in `T`, so both signatures cover them: a man in the middle can't
swap them. Each side ends with two shared secrets: `ss_x` from X25519 and `ss_k` from ML-KEM-768
(FIPS 203). The keys need **both**, so the session is as strong as the stronger of the two (a
hybrid, like TLS's X25519MLKEM768):

```
k_c2s = HKDF-SHA256(ikm = ss_x | ss_k, salt = sha256(T), info = "sol v3 caller to callee", 32)
k_s2c = HKDF-SHA256(ikm = ss_x | ss_k, salt = sha256(T), info = "sol v3 callee to caller", 32)
```

After the callee's Accept, every byte each way is a record `u16 len | AES-256-GCM(k, nonce =
0^4 | u64 counter, aad = len)`, at most 16384 bytes of plaintext. A record that fails
authentication closes the connection. Both key pairs are fresh per connection (forward secrecy).
Only Go's standard library is used (`crypto/mlkem`, `crypto/hkdf`, `crypto/aes`).

**Signatures are post-quantum too (version 4).** Every device, person, recovery, agent and
channel key is ML-DSA-87 ([PQ_IDENTITY.md](PQ_IDENTITY.md)). What stays classical is outside Sol's
hands: Tor's own onion keys, and the TLS and WireGuard layers underneath, whose confidentiality no
longer matters because Sol's own encryption above them is post-quantum.

### Callee decision

| op | Accepted when | Then |
|---|---|---|
| `session` | the caller's verified person is a contact or me, and its device is in that person's current device list | the stream becomes a session |
| `pair` | `secret` is a valid, unused, unexpired `pair` token (burned on use) | both store each other as contacts, then a session |
| `join` | `secret` is a valid `join` token issued from an admin device | the admin device adds `D_a` to the device list, signs it, sends it, then a session |
| `probe` | as `session` | Accept, then close: the path works, and the live session is left alone |

Every other case: close without sending anything (rule: never send bytes to a rejected
connection). The reason goes to the local log.

The caller checks that `D_b` is the device it meant to reach (from the pairing link or the cached
bundle) and that `sig_b` verifies; otherwise it closes.

### Settled in C3 (and gaps for C3b)

- **Layouts.** `T` uses the raw 10 version bytes. Accept is `0x01 | bundle frame | 64-byte sig_b`.
  The Request JSON must be canonical (sorted keys, no extra whitespace).
- **Bundle frames** use a 4-byte length (max 1 MiB), not the 16 KiB frame limit, so a large device
  list fits. *(Built in C3b.)*
- **Join.** A joining device has no bundle yet: it sends its signed endpoint record in the bundle
  frame, and the Request carries `name` (the device's display name) for `join`, covered by `T`.
  *(Built in C7.)*
- **Recover.** A device restoring from the words has no bundle, so it can't fetch the newest one
  through a normal handshake. Op `recover`: the caller (a throwaway device key) presents its
  endpoint record like `join`, and the Request carries `person` = `R_pub` and `rsig`, R's
  signature of `T`. A callee that is that person's device or holds them as a contact accepts as
  usual, then writes `u32 len | person cert | u32 len | device list` (the newest it holds) and
  closes; anyone else closes silently. `sol restore --from <link>` uses it to start its seqs
  above that state. *(Built in C7.)*
- **Pushing changes.** Whenever a device list or endpoint record changes, the device pushes it to
  every open session (`POST /p/bundle`), so contacts learn of a removed device immediately, not at
  their next handshake. *(Built in C3b.)* Body: one or more `u32 len | bundle` records; each
  verifies on its own against its endpoint record's device. A peer may push its own person's
  bundles; only my own devices may push my person's, or relay a contact's.
- **Sibling discovery.** A signed list proves membership but does not contain addresses.
  When two of my devices connect, each sends the other the signed endpoint records it
  knows for remaining listed siblings, packaged with the current signed device list.
  It also introduces the connecting device to existing siblings. Direct endpoint changes
  are forwarded once. Only current members are dialed. A stale introduction cannot undo
  removal. The devices keep and persist these paths themselves, so a reachable sibling
  can reconnect after the manager goes offline. This does not guarantee a route if every
  known address changes while the devices are disconnected.
- Contacts are replicated between my own devices through the internal feed `sol/contacts` (C4).
  Their **bundles are relayed** (C3b): whatever a device learns that is new about a contact (in a
  handshake or a push from them) it pushes to my other devices, and a device of mine that comes up
  gets every contact bundle the other holds. So my phone can reach a friend first met on my
  laptop. A relay may arrive before the contacts feed does; it is cached (the cache grants
  nothing) and the friend is dialed once they are a contact there too. Relays are not relayed
  again, and only news is, so nothing loops.
- **Persistence.** Every verified bundle that was news is kept in `peers.json` (0600, atomic) and
  folded back into the identity cache, oldest first, when the daemon starts. *(Built in C3b.)*

## Pairing links

```
sol://pair?v=4&k=<base64url(payload)>
sol://join?v=4&k=<base64url(payload)>

payload = Ref(R) (32) | Ref(D) (32) | secret (32) | [flags] | up to two addresses
flags   = 0x06 | u8 (bit 0: anonymous; written only when non-zero)
address = 0x01 | onion v3 public key (32)
        | 0x02 | IPv4 (4) | port (2)      a candidate of the direct (TLS) transport
        | 0x03 | IPv6 (16) | port (2)
        | 0x04 / 0x05                     the same for clearnet (tests)
        | 0x07 | direct TLS key (32)      once, before the first direct candidate
```
`pair` adds a person (both become contacts). `join` adds a device to *my* identity. Secrets are 32
random bytes, valid once, for 10 minutes. Shown as a QR code and as text.

A link carries only what first contact needs, so it is at most 256 characters (a QR code a phone
scans at a glance): the onion if there is one (it works from anywhere) and the best IPv4 address
that still fits (same room, same Wi-Fi), or without an onion the two best IP addresses. The
addresses are unsigned hints; the handshake checks that whoever answers has the key of `Ref(D)` and speaks
for `Ref(R)`, and brings the full signed bundle, endpoint record included. The onion's checksum is
recomputed from the key. A pending secret opens the onion (§Tor client authorization).

An **anonymous** pair link (§Anonymous contacts) sets the anonymous flag and carries only the
onion: the redeemer treats the inviter as an anonymous contact too (Tor only both ways, its
handshake bundle and every later one onion-only, the inviter's non-Tor dials refused). A field or
flag this build does not know is refused as made by a newer Sol, so new fields need no new
version.

Version 2 links (full endpoint records and the inviter's name, about 600 characters) are refused
with "made by an older Sol"; a link with a higher version says to update Sol.

## Sessions

After `0x01` the stream carries a **mux**: many independent bidirectional streams over one
connection, opened by either side.

Frame: `u32 stream_id | u8 type | u16 len | payload`. Types: `open`, `data`, `window` (grant
`u32` more bytes of receive window), `close` (half-close), `reset`, `ping`, `pong`. Odd stream IDs
are opened by the caller, even by the callee. Initial window 256 KiB per stream. A `ping` every
20 s; three missed `pong`s close the session and the reconnect logic takes over.

Each mux stream carries one HTTP/1.1 request and response (or an upgraded raw stream). So peer
calls are plain HTTP handlers, testable with the stdlib, in both directions.

**Replacing a session drains the old one.** When a newer session to the same device takes over
(the dialer moved it to a better path, or the tie-break below picked the other of two
simultaneous dials), the old one, if still alive, is not closed: it **drains**. Both sides apply
the same tie-break, so both agree which session is current. A draining session:

- starts no new streams: every new stream, from either side, goes over the current session
  (`internal/session`'s `Session.Open` and `HTTPClient` redirect there even through a handle to
  the old session), but it still serves a stream the peer opens on it before it learned of the
  new one;
- carries every stream already open on it (a port-sharing tunnel, a blob download, an app's
  dial) until it ends;
- is *retired* at once, so owners of long-lived streams (`/p/sync` replication) end them and
  start again on the current session, rather than keeping the old one up;
- closes once it has had no stream for `DrainIdle` (2 s: about the time the peer takes to learn
  of the new session, and to flush the last close frames), or after `DrainGrace` (5 min) with
  streams still open, whichever comes first.

A session that is dead (missed pongs, its local address gone, no answer after a network change)
still closes at once, and so does every session to a device that is cut off (removed from its
person's list, forgotten, or a contact turned anonymous: their direct sessions, draining ones
included).

### Session endpoints (served by every daemon to authenticated peers)

The caller's verified person, device and relation (`self` or `contact`) are known to every handler.

| Request | Who may call | Does |
|---|---|---|
| `GET /p/bundle` | any | latest identity bundle (to pick up rotations) |
| `POST /p/bundle` | any (see §Settled in C3) | push bundles: my changed bundle, or a contact's relayed between my devices; 204 |
| `GET /p/profile` | self, contacts | my latest profile (IDENTITY.md §Profile) as `u32 len \| profile` records: a buddy gets the full form, an anonymous contact the form without the avatar, my own devices both; 404 when I never set one |
| `POST /p/profile` | self, contacts | push profiles (same body): my changed profile, or (between my devices) a contact's, relayed like bundles; 204. Pushed to every open session when it changes here (set here, or learned from a sibling), and fetched by the other side when a session comes up; a sibling that comes up also gets every contact profile, after their bundles |
| `POST /p/person-key` | self, admin devices only | an admin device makes this one an admin: JSON `{bundle, seed}`, its bundle with the device list marking me admin, and P's seed. I adopt the list, then take P only if it is the P of the current person certificate and the list names me admin; 204, else 403/409. Only ever over the end-to-end encrypted session |
| `POST /p/profile/edit` | self | a device of mine without P asks an admin device to sign a change, JSON `{name?, avatar? (base64 bytes), clear_avatar?}`; answers the new records (as `GET /p/profile` to self), 409 on a device without P |
| `GET /p/avatar/{hash}` | self, buddies (never anonymous contacts) | a picture: to a buddy only my current or previous avatar; to my own devices any picture this device holds (mine and contacts', so a relayed contact profile shows its picture); 403 is decided before looking it up |
| `POST /p/sync` | self, contacts | feed replication: body is the list of feeds + `have` seqs; the response streams missing entries, then new ones live |
| `GET /p/blobs/{hash}` | per API.md §4 rule; self always | blob bytes, `Range` supported |
| `POST /p/actions/{name}` | per sharing + scopes | run an action on this device's app, caller headers attached |
| `POST /p/dial` `{app, path}` | self, contacts (the app decides by the caller headers; `path` never under `/_sol/`) | upgrade to a raw stream into that app |
| `GET /p/service/{name}` | per sharing | upgrade to a raw stream into a shared local port (port sharing) |
| `POST /p/services` | self, contacts | the services this device offers the caller, `{"services":[{name,http}]}`; pushed when the session comes up and whenever the list changes (port sharing) |
| `POST /p/solnet/services` | current signed admin sibling only, receiver opted into Solnet | add or remove an exact private registration on this device, 204 on success |
| `GET /p/solnet/services` | self only, caller on the current signed device list | explicit Solnet registrations, 204 if Solnet is off, older nodes return 404 |
| `GET /p/solnet` | self only, both ends with Solnet on, the caller on my current signed list | upgrade to a one-way Solnet packet stream (below); anything else is closed without a byte |
| `GET /p/ui/{app}/{path}` | per sharing (any feed of the app shared with the caller; self always) | the app's UI, caller headers attached, for `http://<app>.<petname>.localhost` (API.md §10); `/_sol/` is never passed |
| `POST /p/unpair` | contacts | the caller unpaired me: I drop them as a contact too |
| `POST /p/inbox` | self, contacts | deliver an Inbox item |
| `GET /p/presence` | self, contacts | stream: online status, which apps are shared with the caller |

### Solnet packet stream (design/SOLNET.md)

`POST /p/solnet/services` takes only `device` (the receiver’s full device ID),
`operation` (add/remove), `name`, `port` and `protocol` (http/tcp). No remote target,
contact grant, public exposure, overwrite, or shell command is accepted. The receiver
checks the signed admin flag for the authenticated caller, its own ID and port exclusions.
Removal compares name, port, protocol and an empty contact list under the service lock.
An older node cannot advertise `manage`. The client uses `sol do sol.solnet.share`.

`GET /p/solnet/services` returns `{"state":"ready","services":[{"name":"studio","port":3690,"http":true}]}`.
The requester uses an existing authenticated sibling session and checks membership again
before accepting up to 256 unique service names in 64 KiB. It builds addresses from its
own signed directory. No peer URL, contact list, credentials or listener health is conveyed.
A sibling's accepted service offer invalidates the open view. No access grant changes.

`GET /p/solnet` with `Connection: Upgrade` and `Upgrade: sol-stream` opens the caller's packet
stream to the callee. The callee answers `101 Switching Protocols` and from then on only reads;
the caller sends frames `u16 len (big-endian) | IPv6 packet` (at most 65535 bytes; the stack's
MTU is 1280). Each device opens its own stream for its own packets, so packets in each direction
are checked by the device they are going to: an IPv6 packet whose payload length matches the
frame, whose source is the caller's derived Solnet address and whose destination is the
callee's. Anything else is dropped.

The callee accepts only a caller whose verified person is its own (relation `self`) and whose
device is on its current signed list, and only while Solnet is on. Otherwise it closes the stream
without sending anything (rule 7); the caller treats that, or any non-101 answer, as a refusal
and ends its TCP connections with that device. Turning Solnet off, removing the device from the
list, or the session ending closes the streams at once. When a session is replaced the caller
reopens its stream over the new one.

This is a new session endpoint, not a change to the handshake or the mux: no version bump. A
beta.7 node answers 404, which the caller treats as a refusal.

## Feeds on the wire

An entry is signed by the device key of the device that wrote it:
```
E = lp("sol entry v2") | lp(feed address) | u64(seq) | lp(prev hash) | u64(unix_ms)
    | lp(Ref(D)) | lp(app id) | lp(body: canonical JSON bytes)
sig = ML-DSA-87(D, E), checked with D's key from the owner's device list;  hash = sha256(E | sig)
```
A receiver accepts an entry only if: the device was in the owner's device list (at any `seq` it
has seen, unless the device was later removed **and** the entry's seq is after the removal
point it knows of), `seq` is exactly `last+1`, `prev` matches its last hash, and the signature
verifies. A gap means fetch the missing range first. Two different entries with the same `seq`
from the owner (a fork, e.g. two devices appending offline) are both kept: feeds are per
**device** under the hood (`<person>/<app>/<feed>@<device>`), and the API.md feed is the merge of
a person's device feeds ordered by `(unix_ms, device)`. This keeps every chain linear and
fork-free without coordination. A device stamps a new entry after every entry of the feed it
already holds (`unix_ms` is at least the newest one + 1, even if its own clock is behind), so an
entry written knowing another one sorts after it; blob releases (API.md §4) rely on this. The
wire format is unchanged: `release` is an ordinary body field that each daemon reads from the
entries it stores.

### `/p/sync` format (settled in C4)

Request JSON: `{"feeds": {"<address>": {"<device>": <have seq>}}, "all": <bool>}` (`all` is used
between my own devices: every feed). Response: newline-delimited JSON messages: `feed` (readable
with mode, or no longer readable), `entry` (a signed entry; time in unix ms), then one `live`
once the backlog is sent, then live `entry`/`feed` messages as they happen. Shares and contacts
are themselves internal feeds (`sol/shares`, `sol/contacts`) replicated between my devices.
What contacts share with me is the internal feed `sol/incoming`; pins are `sol/pins`.

## Blobs on the wire

`GET /p/blobs/{hash}` with `Range`. Large blobs are fetched in 4 MiB ranges, in parallel from every
online device that has them (`HEAD` first), verified as a whole by SHA-256 when complete; ranges
are cached so an interrupted fetch resumes.

### Blob headers (settled in C5)

`HEAD|GET /p/blobs/sha256:<hex>` answers with `Sol-Blob-Size`, `Sol-Blob-Ranges: a-b,c-d` (bytes
held, inclusive, merged), `Sol-Blob-Complete: true|false`, `Accept-Ranges: bytes` and
`ETag: "sha256:<hex>"`. 206 for a single range from complete or partial data; 200 only for a
complete blob; 416 (`Content-Range: bytes */size`) for a range out of bounds, not held, or
multi-part; 403 is decided before looking the blob up, so it reveals nothing about what I hold.
Anchors pull pinned blobs themselves when the replicated `sol/pins` feed changes.

### Offloading blobs

A device frees its copy of a blob after another device of the same person confirmed that it keeps
one (API.md §4 "Offloading"; `internal/blobnet/offload.go`, `internal/blob/holds.go`). Only
sessions between devices of one person may use these requests; anyone else gets 403.

- `GET /p/blobs/hold` → `{"ok", "free", "reason", "message"}`: whether the device keeps blobs for
  others, and how many bytes fit (its free space less 256 MiB it keeps for itself).
- `POST /p/blobs/{hash}/hold` with `{"id": "<16 to 64 characters, new for every offload>"}`: the
  device fetches the blob if it does not have it, writes it to disk, reads its own file back,
  compares the SHA-256, records the **hold** (asking device, id) durably and only then says so.
  The answer is JSON lines: progress at least once a second (`{"stage": "waiting" | "copying" |
  "checking", "have", "size"}`), then one last line, `{"held": true, "id", "size"}` or
  `{"reason", "message"}`. With `{"check": true}` it only reads back what it has and answers
  `{"ok": true, "size"}`; nothing is fetched or recorded.
- `POST /p/blobs/{hash}/unhold` with `{"id"}` → 204: the asking device needs the hold with that id
  no more. A release of an older hold does not touch a newer one.

A Sol without this answers 404 or 405, which means "too old to confirm": the asking device keeps
its copy. So does a lost connection, an answer that never ends (no progress for 2 minutes) or
anything else that is not `held` with the right id and size.

**The asking device** writes to disk, in this order: that it is about to ask (so that a hold
nobody heard back about can be released later), the confirmation, and only then deletes its copy.
A crash at any point leaves a copy too many or a hold too many, never a copy too few. Holds that
are not needed any more are released at once or when the devices next meet.

**The holding device** does not delete a held blob for garbage collection, unpinning or its own
offloading. Recording a hold (only while the checked file is still there) and evicting (only while
nobody holds) happen under one lock, so two devices that offload the same blob to each other at
the same time cannot both delete it: each finds the other's hold. Where both ask at once, the
device with the lower ID wins and the other is told `crossing`. A hold ends when its device
releases it, when that device is no longer on the person's device list, or when the content is
released by the feed that referenced it (deleted for good, API.md §4).

An anchor does not copy a pinned blob back that it offloaded itself. A blob read again after it was
offloaded is cached; when these copies pass 512 MiB the least recently used go, each only
after the holding device confirmed again.

## Liveness and healing

Built in C3b (`internal/session/paths.go`, `push.go`, `internal/netwatch`), ported from the PoC's
dialer and liveness supervisor. One session per pair of devices; if both dial at once, the session
opened by the device with the lower ID wins and the other drains; between two sessions dialed
by the same side, the newer wins (the older is likely dead, or was moved to a better path) and
the older drains (§Sessions: its open streams finish, new ones go over the winner).

- **Ranking.** A device's endpoints are tried in order: WireGuard, TLS direct, clearnet (LAN,
  tests), relay, Tor, I2P. Among the healthy ones, direct paths come first, then the path that last
  worked, then transports that are ready right now. A path that failed goes behind every healthy
  one (a last resort). Pair and join skip WireGuard: the callee can't know this device's key yet.
- **Hedged dialing.** The best path starts at once; the next starts `HedgeDelay` (2 s) later, or
  as soon as the one before fails; the first handshake to complete wins. Only one attempt at a
  time may send its Request (after the Hello), so a losing attempt is abandoned before the callee
  could complete a second session. An attempt that started before the winner and hasn't answered
  is slow and counts as failed. A refusal or garbage on one path doesn't stop the others; a bad
  signature, an incompatible version or the wrong person does. On Tor, the transport also hedges
  its own descriptor fetch (HSFETCH, `internal/transport/tordial.go`).
- **Backoff and probation.** A failed path backs off (1 min, doubling to 1 h). While a session
  this device dialed runs on a worse path, its keeper probes the better one (op `probe`) when the
  backoff ends; it is preferred again only after 3 probes in a row succeeded over at least 2 min,
  and then the session moves to it (a new session over that path replaces the old one, which
drains: streams open on it, a tunnel or a download, finish undisturbed). Any
  failure meanwhile doubles the backoff, so a flaky path drifts towards being tried rarely
  instead of flapping. A healthy better path the session doesn't use (a new endpoint, a lost
  hedge) is probed a minute after the session came up. Only the dialing side moves a session.
- **Redial.** A kept peer whose session died is redialed with backoff (2 s to 5 min, jittered).
  The mux pings every 20 s and closes a session after three missed pongs.
- **Network changes and sleep.** `internal/netwatch` watches the wall clock against the
  monotonic clock (a jump of over 20 s means the machine slept), the kernel's route netlink
  socket on Linux and Android (effective address, link and default-route changes), and elsewhere
  scans the interface addresses every 5 s; bursts collapse after 2 s. Address notifications that
  only refresh IPv6 preferred/valid lifetimes are ignored. A change, or `sol network-changed`,
  tells the transports (Tor, WireGuard re-check themselves), closes sessions whose local address
  is gone, checks every other session with a request (closed if no answer within 10 s, 60 s over
  Tor), makes every path backoff and redial due now, and re-signs the endpoint record if this
  device's published addresses moved (again 5 s later, once transports have relearned them),
  which pushes it to every peer.
- **What it chose.** Every session records its path and why (`{transport, inbound, reason}`:
  "best path", "direct failed: connection refused; tor answered", "direct was slower; tor
  answered", "direct is stable again"), and each peer device's troubled paths (`backoff` or
  `probation`, failures, last error, next probe); the admin API's `peer_sessions` shows both for
  the Sol app's Advanced view.

## Nearby (LAN discovery, built in C12)

Endpoint records only travel over sessions, so two devices whose LAN addresses changed while they
were apart (a new Wi-Fi, a new DHCP lease), or that share a network with no internet, would never
find each other. Nearby fixes that with a small multicast **beacon** that only my own devices and
my buddies' devices can recognise. A beacon grants nothing: a match only hands the session layer
a candidate address, and the handshake authenticates whoever answers as usual.

**Where.** UDP to `239.255.83.79:7748` (IPv4, administratively scoped), TTL 1 (never routed off
the link), sent from and received on every interface that is up, multicast-capable, not loopback,
not a container or VM bridge, and has a routable IPv4 address. Multicast loopback is on, so two
Sol devices on one machine see each other. Where the interfaces can't be listed (Android 11+), one
socket on the default interface. Not IPv6 yet: on an IPv6-only link the source of a link-local
multicast is `fe80::/10`, which the transports refuse as a peer candidate (addresses carry no
zone); IPv4 covers every home and office LAN today.

**When.** At start, at every network change (and again 5 s later, once DHCP and the transports
settle), every 30 s ±20 %, and once (at most every 5 s) when a beacon matched a device this
device has no session with, so the other side learns this device's address at once too. Nothing
is ever sent to the source of a beacon; a beacon is answered only by this device's own beacon to
the group.

**Who can recognise it.** For every pair of devices, both derive a key nobody else can, from the
device keys, as for Tor client authorization:

```
lo, hi = the two device keys, sorted bytewise
K      = SHA-256("sol nearby v1" | lo | hi | X25519(x(D_me), x(D_peer)))
w      = floor(unix seconds / 300)                       the time window
out    = HMAC-SHA256(K, "beacon" | D_sender | u64(w))
entry  = out[0:8] | (ports XOR out[8:16])                16 bytes
ports  = u16 wg | u16 direct | u16 clearnet | u16 0      this device's listening ports (0: off)
```

A beacon has one entry for each device this device keeps a session with: my own devices and the
devices of every buddy, never an anonymous contact (§Anonymous contacts), never anyone not paired.

```
datagram = "SOLN" | u8 version (1) | u8 n | n entries
```

`n` is a multiple of 8 (random entries pad it) and at most 64; more devices take several
datagrams. Entries are shuffled. There is nothing else: no public key, name, device ID or
counter.

**Receiving.** A receiver precomputes, for every device it keeps that is not an anonymous
contact's, the 8-byte tags for windows `w-1`, `w` and `w+1` (clocks may differ by a few minutes),
recomputed when the window or the set of kept devices changes. Each entry is one map lookup. On a
match it unmasks the ports (the last two bytes must be zero), and gives the session layer, as an
unsigned hint for that one device, the beacon's source address with each advertised port, for
each transport that device's newest signed endpoint record has: `wg` and `direct` get the address
prepended to the record's candidates (the record's keys stay), `clearnet` (tests) gets an extra
endpoint. Hints last 3 minutes (beacons renew them). The device's keeper is woken: without a
session it redials now; on a worse path (Tor) the better one is probed and the session moves as
in §Liveness and healing. Malformed datagrams, sources that are not unicast IPv4 (loopback only in
tests) and anything over 50 datagrams a second are dropped without a word.

**What an observer on the network learns, and what it doesn't.**

- That a Sol device is there (the port and the `SOLN` magic), and roughly how many devices it
  keeps (`n`, rounded up to 8). Discovery can't hide that something is being discovered.
- Not who it is: tags are HMAC outputs under keys only the two devices of a pair hold, and change
  every window, so beacons can't be linked across windows (or networks) without a key. Within one
  5-minute window a device's beacons repeat, as its IP and MAC address do anyway.
- Not who knows whom: tags are directed (`D_sender` is in the input), so the entry A sends for B
  never equals the one B sends for A, and two devices' beacons have nothing in common. Once they
  connect, the connection between their addresses is visible, as any direct path is.
- Not the ports in a recognisable form: they are masked per pair and window, so stable listening
  ports can't link a device across networks.
- **Replay** is the residual risk: someone on the same link can rebroadcast a captured beacon
  within about 10 minutes (the window tolerance); a device that recognises it dials the replayer,
  which tells the replayer that a device related to the original sender is on its network (and
  shows that dial's usual first bytes). It can't make anyone accept anything: the handshake still
  needs the right device key.

**Who is never told.** An anonymous contact gets no entry (it could match nothing) and its
devices' beacons are never matched (they aren't in the table), so I never dial them on a LAN.
Removing a contact or a device drops its entry at the next beacon: the keys are per pair and
derived, so there is nothing to revoke or rotate.

**The switch.** On by default; `"nearby": false` in `config.json` turns it off, as do `sol do
sol.nearby --state off`, `sol transports disable nearby` and `POST /admin/v1/transports/nearby`
`{enabled}` (the Sol app's Advanced view). Off closes the sockets: nothing is sent or received.
It also stays quiet when no transport listens on a non-loopback address (nothing on the LAN could
reach this device). `sol transports list` and `sol status` show it as the `nearby` row: `up` with
the interfaces and how many kept devices were seen in the last 3 minutes, `off`, or `idle` and why.

**Platforms.** Standard library only: a `net.ListenMulticastUDP` socket per interface (it binds
the wildcard address, so datagrams that arrive on several sockets are deduplicated), plus
`IP_MULTICAST_LOOP` set per OS (Linux and Android, macOS and the BSDs, Windows, where it is a
receive-side option); other systems report nearby as unavailable. On Android the shell holds a
`WifiManager.MulticastLock` while the node runs and nearby isn't off in its config (many Wi-Fi
drivers drop multicast without it), released when the node stops.

### Wi-Fi Direct (Android, nearby step 2)

Two phones with no shared Wi-Fi and no mobile data have no LAN for beacons. On Android the shell
can make one: a Wi-Fi Direct (P2P) group between the two phones, over which the beacons above,
and then the sessions, run unchanged. Android only for now: desktops answer `not_implemented`
(Linux would need wpa_supplicant's P2P interface, macOS and Windows have no comparable API).

**Who does what.** The Java shell drives `WifiP2pManager` (advertising, discovery, forming and
leaving the group); the daemon owns every key, tag and decision, through short commands that
the shell runs (`libsol.so nearby ...`, below), so Java never handles a key. Nothing here grants
anything: as with beacons, a match is a candidate, and the handshake authenticates.

**Advertising.** The shell registers a DNS-SD service (`WifiP2pDnsSdServiceInfo`, instance `sol`,
type `_sol._udp`) whose TXT record is `sol nearby ad`'s output: `v=2` and the entries, base64url
without padding, split into `t0`, `t1`, ... of at most 200 characters. One entry per kept device
(the same set as beacons: my devices and my buddies', never an anonymous contact's), those
without a live session first, at most 8, padded with random entries to a multiple of 4 and
shuffled:

```
mac(l, x) = HMAC-SHA256(K, l | D_sender | u64(w) | x)            K and w as for beacons
payload   = u8 kind | ssid[6] | pass[15]                         22 bytes
siv       = mac("wifi-direct siv", payload)[0:10]
entry     = mac("wifi-direct", "")[0:8] | siv | (payload XOR mac("wifi-direct mask", siv)[0:22])
                                                                 40 bytes
```

The receiver finds the entry by its tag, unmasks the payload and drops the entry unless the siv
matches it. Versions 1 (up to 0.3.30) and 2 ignore each other's ads: phones find each other over Wi-Fi Direct only once both have
this version. LAN beacons, Bluetooth and every other route are unchanged.

`kind` is 0 (no group: the rest is zero) or 1: this device owns a group, whose network name is
`DIRECT-` + base64url(ssid) and passphrase base64url(pass), both random per group (`crypto/rand`).
So only the devices of the pairs it is meant for can read the credentials, and no-one else can
join the group (WPA2 with a 20-character random passphrase). The ad is re-registered when the
window turns (`sol nearby ad` says when: `expires`) and whenever the group changes. A different
label from beacons (`"wifi-direct"`) keeps ads and beacons unlinkable.

**Discovering.** The shell asks for `_sol._udp` services (`discoverServices`) when the feature
starts, after every group change, and again every 2 minutes while it is on (Android ends a
discovery on its own after about 2 minutes; this is the protocol's scan, not polling of state). It hands
every TXT record seen in the last 5 minutes, keyed by the peer's P2P device address, to `sol
nearby match`, which checks each entry against the tags kept devices send in windows `w-1`,
`w`, `w+1` and decides one of:

- `join` (with that record's `id`, `ssid`, `pass`): a kept device without a session owns a group
  and gave me its credentials. Of several, the one whose device key sorts lowest.
- `lead` (with fresh credentials): kept devices without a session are around, none offers a
  group, and my device key sorts below all of theirs. The shell creates the group with those
  credentials (`WifiP2pConfig.Builder`, Android 10+), re-advertises with them, and the others
  join it. The lowest key leads, so two phones never both create a group, and a third device
  joins the same one.
- `wait`: a device with a lower key should lead; its next ad will carry the credentials.
- `stay`: this device is already in a group (one group per phone); `none`: nothing to do.

Joining with the credentials (`connect` with a `WifiP2pConfig` built from network name and
passphrase) needs no dialog on either phone: unlike classic Wi-Fi Direct negotiation, Android
shows no "invitation to connect". It needs Android 10 (API 29) or later; older phones show the
switch as unavailable.

**Beacons over the group.** Once the P2P interface has an address (`192.168.49.x` on
`p2p-wlan0-0` or similar; the group owner is `.1`), the shell runs `sol nearby interfaces
<ipv4>...` and `sol network-changed`. Android 11+ refuses apps the interface list (netlink), so
the daemon cannot see the new interface on its own: it opens one more beacon socket per given
address (joined to the group and sending on that address with `IP_MULTICAST_IF`), in addition
to the usual ones, and the beacon, hint and dial above carry on. With no addresses (group gone)
the extra sockets close. Android routes the group's subnet for every app (its `local_network`
table), so the sessions' unicast reaches the peer even with no default network.

**Leaving.** The group owner removes the group once nobody has been in it for 2 minutes; a client
leaves when the owner does, and both when the node stops or the switch goes off. The 5-minute
record age makes a phone that left range drop out of the decision.

**Permissions and the switch.** Off by default (`"wifi_direct": true` in `config.json` turns it
on) because it needs a permission prompt: `NEARBY_WIFI_DEVICES` (Android 13+, declared
`neverForLocation`) or `ACCESS_FINE_LOCATION` below that (Android requires location for Wi-Fi
scanning). Switched with `sol do sol.nearby --wifi_direct on|off` (dry-run as usual) or the
shell's `SolAndroid.wifiDirect(on)` page bridge, which asks for the permission first. Turned on
by an agent without the permission, the shell posts a notification that opens Sol to ask. It
works only while the node runs and nearby itself is on. `sol do sol.nearby` (and `sol status`'s
`nearby` row detail) shows `wifi_direct`: `{enabled, state, detail}`, with state reported by the
shell (`sol nearby report <state> [detail]`): `off`, `searching`, `connected`, `unsupported`,
`needs_permission`, `wifi_off` or `failed`; on desktops `unavailable`. Only the Android shell sets
`SOL_ANDROID_SHELL=1` for the node, and only then does the daemon accept the switch.

**What an observer in radio range learns.** That a Sol phone is there, and roughly how many kept
devices it has (entries rounded up to 4). Not who: entries change every window and only a pair
can compute them, as for beacons. Android itself, not Sol, shows the phone's Wi-Fi Direct
device name (the phone's name in Android's settings) to anyone scanning while P2P is active,
and a P2P MAC address (randomised per group on Android 10+): rename the phone in Android's
settings to hide its model or owner. The group's network name is random.

**Shell commands** (admin API, not user operations; the person's operation is `sol.nearby`):
`sol nearby ad [-]` (`-`: JSON `{"group":{"ssid","pass"}}` on stdin, so the passphrase is never
in argv) prints `{"txt":{...},"expires":unix}`; `sol nearby match -` reads `{"state":"none|owner|
client","seen":[{"id","txt"}]}` and prints `{"role","id","group","matched":[ids]}`; `sol nearby
interfaces [ipv4...]`; `sol nearby report <state> [detail]`. Endpoints: `POST
/admin/v1/nearby/wifi-direct/{ad,match,report}`, `POST /admin/v1/nearby/interfaces`.

### Bluetooth LE (Android, nearby step 3)

Wi-Fi Direct needs Wi-Fi on and its discovery can take minutes; some phones have none. Bluetooth
LE is on almost every phone and costs little to keep scanning, so on Android the shell also
advertises and scans over BLE. It does two things: **discovery** (a recognised advert triggers
the Wi-Fi Direct link above, or a session), and a **slow fallback carrier**: when no IP link can be
formed at all, an L2CAP connection-oriented channel between the two phones carries one session,
for the small syncs (notes, tasks, calendars, profiles). Files are not fetched over it (blobs skip
sessions on BLE): a phone's Bluetooth moves tens of kilobytes a second at best. Android only:
desktops answer `not_implemented`, and their status says `unavailable` (Linux would need BlueZ
over D-Bus, macOS and Windows a native bridge; nothing is built).

**Who does what.** As for Wi-Fi Direct: the shell drives the radio (`BluetoothLeAdvertiser`,
`BluetoothLeScanner`, L2CAP sockets) and the daemon owns every key, tag and decision through
short commands (`libsol.so nearby ble-...`, below). A match grants nothing: a link only carries
bytes, and the session handshake on it authenticates both ends as on any other transport.

**Advertising.** A connectable legacy advertising set (Android 8+ `AdvertisingSet`, interval
250 ms) whose advertisement and scan response each carry one 128-bit service data structure under
Sol's service UUID `36360d3f-85e7-4adb-8ab0-1a8849b5fa1b`. A legacy advertisement is 31 bytes: the
flags (3) and the service data header (2 + 16 for the UUID) leave **10 bytes**, so an entry is:

```
out   = HMAC-SHA256(K, "ble" | D_sender | u64(w))        K and w as for beacons
entry = u8 version (1) | out[0:6] | ([psm, flags, 0] XOR out[6:9])     10 bytes
psm   = the LE PSM this phone's L2CAP server listens on (dynamic PSMs are 0x80-0xFF; 0: none)
flags = bit 0: this phone's Wi-Fi Direct is on and working; other bits zero
```

One entry per kept device (the same set as beacons and Wi-Fi Direct ads), those without a session
over an IP path first, at most 8, padded with random entries to a multiple of 4 and shuffled
(`sol nearby ble-ad`). Two entries go out at a time (advertisement and scan response); the shell
rotates to the next pair every 3 seconds. The label `"ble"` keeps adverts unlinkable to beacons
and Wi-Fi Direct ads. When every kept device has a session over an IP path the list is empty and
the shell stops advertising (it asks again when the window turns, `expires`). Extended advertising
would fit every entry in one advert, but scanners in low-power mode, and many phones, only see
legacy adverts; it is not used.

**Scanning.** `BluetoothLeScanner` with a filter on Sol's service UUID (so Android keeps scanning
with the screen off, and in hardware where it can) in `SCAN_MODE_LOW_POWER`, duty-cycled: 30 s on,
30 s off. The shell collects the entries each advertiser sent in the last 5 minutes (it parses the
raw advert bytes, since an advert and its scan response carry two service data structures under
one UUID) and hands them, keyed by an opaque handle for the Bluetooth device, to `sol nearby
ble-match`. Each entry is one lookup in a table of the tags kept devices send in windows `w-1`,
`w`, `w+1`; the unmasked last byte must be zero and the flags' other bits too (15 check bits
behind the 48-bit tag). The reply says, per recognised device:

- nothing, if a session to it runs over an IP path;
- `wifi-direct`: both phones have Wi-Fi Direct on and working; the shell makes Wi-Fi Direct
  advertise and discover now (at most every 30 s) instead of waiting for its next round. This is
  tried for the first 60 s after a device without a session is seen, and every 2 minutes for a
  device whose only session runs over BLE (to move it to the faster link);
- `connect` (with the device's `psm` and a `link` handle): no session at all, and either this
  device's key sorts lower (so two phones don't both connect) or the device has been seen for
  20 s without a link from it (its scans may miss my adverts). At most every 30 s per device.

and `scan`: false when every kept device has a session over an IP path; the shell then stops
scanning (and advertising) for 5 minutes before it looks again.

**The link.** The shell listens with `BluetoothAdapter.listenUsingInsecureL2capChannel()` while
BLE is on (its PSM goes into the entries), and for `connect` opens
`BluetoothDevice.createInsecureL2capChannel(psm)` (Android 10+, API 29; older phones show the
switch as unsupported). "Insecure" means no Bluetooth pairing dialog: the channel's own encryption
is not relied on, the session's is. Each link is bridged to the daemon as one loopback TCP
connection to the BLE transport's bridge port (`bridge` in `ble-ad`'s reply), which starts with one
line: `SOLBLE1 out <link>\n` for a channel this phone opened, `SOLBLE1 in\n` for one it accepted.
After the line the connection is the channel's bytes, both ways; either end closing closes both.

- `in` connections go to a listener of their own that the session layer serves like the node
  listener, so an inbound session knows it came over BLE (`PathInfo.Via`).
- `out` connections are kept for 60 s under the address `ble:<device key, hex>` of the device the
  `link` handle was issued for (an unknown or expired handle is closed without a word), and the
  device's keeper is woken with that address as a hint (like a beacon's). It dials as usual; the
  BLE transport's `Dial` hands over the waiting link, once.

**Ranking.** `ble` is always ranked last, behind every IP path, healthy or failed, so it carries a
session only when nothing else answers, and counts as slow (probe timeouts as for Tor). While a
session runs on it the keeper keeps probing the better paths (§Liveness and healing) and moves it
the moment one is stable; LAN beacons and Wi-Fi Direct treat a device whose only session is on BLE
as not connected, so they keep looking for an IP path. No address for BLE is ever published in an
endpoint record: it exists only as a hint, while a link waits.

**Lifecycle and power.** Off by default (`"ble": true` in `config.json` turns it on), only while
the node runs and nearby itself is on: switched with `sol do sol.nearby --ble on|off` (dry-run as
usual) or the shell's `SolAndroid.ble(on)` bridge, which asks for the permissions first. Android 12+
needs `BLUETOOTH_SCAN` (declared `neverForLocation`), `BLUETOOTH_ADVERTISE` and
`BLUETOOTH_CONNECT`; Android 10 and 11 need the install-time `BLUETOOTH` and `BLUETOOTH_ADMIN` and
`ACCESS_FINE_LOCATION`. Turned on by an agent without them, the shell posts a notification that
opens Sol to ask. Off, nothing is advertised or scanned, the server socket is closed and every link
is cut. `sol do sol.nearby` (and the `nearby` row) shows `ble`: `{enabled, state, detail}`, the
state reported by the shell (`off`, `searching`, `connected`, `unsupported`, `needs_permission`,
`bluetooth_off`, `failed`); on desktops `unavailable`.

**What an observer in radio range learns.** That a Sol phone is there (the service UUID) and
roughly how many kept devices it has (entries rounded up to 4). Not who: entries are per pair and
window, as for beacons. Android randomises the advertising address (on Android 10+ it changes
about every 15 minutes), so within one address period the adverts can be linked, as the address
itself can; the entries change every 5 minutes regardless. An L2CAP link shows that two phones
talk; what they say is the session's (encrypted, authenticated). Replay is the residual risk, as
for beacons: a replayed advert can make a phone open a link to the replayer, which then fails the
handshake.

**Shell commands** (admin API, not user operations): `sol nearby ble-ad -` reads `{"psm":N}` and
prints `{"adverts":[base64 entries],"expires":unix,"bridge":port}`; `sol nearby ble-match -` reads
`{"seen":[{"id","data":[base64 entries]}]}` and prints `{"actions":[{"id","do","psm","link"}],
"matched":[ids],"scan":bool}`; `sol nearby ble-report <state> [detail]`. Link handles are
unguessable (128 bits) and never logged. Endpoints: `POST /admin/v1/nearby/ble/{ad,match,report}`.

## Anonymous contacts (built in C10)

Per person, I choose how much of my network a contact may see. **Buddies** (every contact by
default) and my own devices get my full endpoint record and are dialed WireGuard first, then TLS
direct, Tor last. An **anonymous** contact is Tor only, both ways, and never learns an address of
mine that isn't an onion:

- **Invites.** `sol invite --anonymous` (the Anonymous switch in Add a person, `POST invite`
  `{anonymous: true}`) issues a pair link that carries only this device's onion (an error while it
  has none; never a join link). Its secret is marked anonymous: redeeming it over anything but an
  anonymous transport is refused without burning it, and whoever redeems it is added to my
  contacts feed with `anonymous: true`. The link carries the anonymous flag (§Pairing links),
  so the redeemer adds me with `anonymous: true` as well and sends the onion-only form of its
  bundle already in the pairing handshake: Tor only, both ways. *(Built in C10b.)*
- **Records.** Every bundle of mine an anonymous contact receives (handshake, push, `GET
  /p/bundle`, probe) carries the onion-only form of my endpoint record: the same person
  certificate and device list, and an endpoint record with only the `tor` (and `i2p`) entries,
  signed by the same device key with the same `seq` as the full one. A contact only ever gets one
  of the two forms of a `seq`. My devices never relay their own or each other's bundles to
  contacts (relays go to my own devices only), so each of my devices tells an anonymous contact
  only its own onion, and only itself.
- **Dialing.** I dial an anonymous contact over anonymous transports only (their record is
  filtered before ranking), never tell WireGuard their key (so nothing punches towards them) and
  never probe a direct path. Nearby beacons carry no entry for them and never match theirs
  (§Nearby).
- **Refusing.** The onion's target is a listener of its own; a session with an anonymous contact
  is admitted only on it. Their dial on any other transport (they may know an old address) is
  refused at the callee decision like every refusal: the connection closes unanswered, and no
  bundle of mine is sent on it.
- **Switching.** The flag lives in my contacts feed (`anonymous` on the contact's record), so
  all my devices agree; `sol people set <name> --anonymous|--buddy`, `PATCH people/{id}`
  `{anonymous}`, the `sol.people.set` action or the person page's switch change it. Each device
  that sees a change (made there or replicated) closes that contact's sessions that no longer fit
  (direct ones, when they become anonymous), updates WireGuard, and re-signs its own endpoint
  record with a higher `seq`, which is pushed in the form each peer may see: the newest record an
  anonymous contact holds is always onion-only. Switching to anonymous warns that any IP address
  they already saw can't be taken back. The other side is not told; to them I am just a contact
  who is reachable over Tor.

The e2e test (`internal/e2e/transports_test.go`) records every byte an anonymous contact
receives over (fake) Tor and asserts no non-onion address of any of my devices is in it, before
and after my addresses change, and that its direct dial is refused; `TestAnonymousBothWays`
checks the same in both directions for the inviter and the redeemer.

## Device privacy (beta 9)

A contact needs my device keys and pair keys (to verify and reach each device) and the anchor
flag, not my device inventory. Every admin device therefore signs two forms of each device list
at the same seq: the full list (names, added times), kept in the keyring and sent only to my own
devices, and the **contact form** (`DeviceList.Redacted`: no names, `added` 0), stored in
`contact-devices.list` beside the keyring so a downgrade to an older Sol still reads its keyring.
Every bundle a contact receives (handshake, `GET`/`POST /p/bundle`, anonymous contacts too) uses
the contact form unless I chose to show my devices to that contact (`show_devices` in my
contacts feed; `sol.people.set --devices shown|hidden`, PATCH `/admin/v1/people/{id}`).

- A device without P cannot sign the contact form. My devices hand it to each other with
  `POST /p/devlist` (body: the signed list), accepted only from a device of mine, after every
  change and when a sibling session comes up. Until it has the form for its current seq, such a
  device sends the full list (contacts must still verify it); an older Sol answers 404 and keeps
  sending the full list.
- Two forms of one seq differ only in names and times. A receiver holding one keeps it when the
  other arrives (`SameMembers`) instead of refusing a conflict. So that a change of
  `show_devices` reaches a contact, an admin device re-signs the list at a new seq when it
  applies the change (`ResignDevices`); a change made on a device without P waits for an admin
  device of mine to see the replicated contacts feed.
- The receiving side shows a contact whose list carries no names as one person: online or last
  seen, never per-device names or per-device online (`devices_shown: false` in the admin and app
  APIs, with devices reduced to `id` and `anchor`, which apps need for per-device keys).
- Limits, stated in the UI: what a contact already received (names in an older list from before
  beta 9, or while devices were shown) can't be taken back. A contact still learns how many
  devices I have and, from which device keys answer, which are reachable; a modified client can
  observe that. Solnet uses my own full list only.
- Tests: `internal/identity/redact_test.go` (both forms, persistence, sibling adoption, re-sign,
  cache keeps either form) and `internal/e2e/device_privacy_test.go` (two persons, three devices:
  Bob holds no names by default from either of Ada's devices, sees them after Ada shows them, and
  loses them after Ada hides them again from her phone, which has no P).

## Versioning

The first 8 bytes of both hellos never change. Any change to what follows is a new version number;
old versions' code stays until it is deliberately dropped, which is a documented clean break.

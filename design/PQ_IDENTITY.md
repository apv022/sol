# Post-quantum identity: ML-DSA-87 only

Status: approved by APV 2026-12-05, built 2026-12-05 (protocol v4). Tested: make check, the
UI against real daemons, and an upgrade of a v0.2.0-beta.4 data directory
(internal/daemon/upgrade_test.go, testdata/ed25519-era). Follows protocol v3 (sessions end-to-end
encrypted with X25519 + ML-KEM-768, PROTOCOL.md §Post-quantum encryption).

## Decisions (APV)

- **ML-DSA-87 only** (FIPS 204, NIST level 5, Go's `crypto/mldsa`): every key that signs, no
  hybrid, Ed25519 gone from Sol's own code. Public key 2592 bytes, signature 4627 bytes.
- **Clean break now** (no users but APV): no successor statements, no transition period. Old and
  new nodes don't talk. Devices and contacts pair again.
- **No data wipe:** the first start of the new version upgrades the data directory in place
  (§Upgrade). Files, settings and app data stay.

## Keys and IDs

| Key | Is | Notes |
|---|---|---|
| R (recovery) | ML-DSA-87 from the words: seed = SHA-256("sol recovery v2" \| entropy) | the person ID is ID(Ref(R_pub)) |
| P (person, admin devices) | ML-DSA-87 | certified by R |
| D (device) | ML-DSA-87 | listed by Ref in the device list |
| G (agent), channel keys | ML-DSA-87 | |
| Pair key (new) | static X25519 per device, in its signed endpoint record | Tor client auth and nearby beacon keys: X25519 DH of two devices' pair keys, as the Ed25519-converted DH did before |
| TLS direct | its own key (`direct.key`), pinned in the address | transport only; Sol's handshake does authentication |

A **Ref** is SHA-256("sol key v2" \| public key), 32 bytes; IDs are its base32, still 52
characters, so apps see the same shape. Device lists hold Refs; the full public key travels where
a signature is checked (person certificate: R and P; endpoint record: D; agent certificate: D and
G; handshake: D).

Tor's own onion keys stay Ed25519: that is Tor's protocol, and Sol's encryption covers content.

## Upgrade (first start of the new version)

The daemon finds a keyring of the old format and upgrades in place, once, before anything else:

1. The old identity files move to `<data dir>/pre-pq/` (0700), never deleted by Sol:
   `keys/`, `peers.json`, `petnames.json`, `profiles.json`, `feeds/`, `agents`, `channels/`.
2. A new identity is made with the same person name and device name; the words are new (the
   Settings backup card asks to write them down). My profile name and picture are signed again.
3. **Kept as they are:** `config.json` (transports, ports, UI address, the synced folder's path),
   the synced folder (files, and `.sol/`: themes and appearance), `blobs/`, avatars and
   wallpapers, installed apps and their `appdata/`, the notification setting, shared services
   (their people dropped).
4. **My app data is copied:** every feed I own of every app (notes, tasks, calendars, the Files
   index) is replayed into the same app and feed name under the new identity, entry bodies in
   order. Entries carry their own CRDT stamps (device ID strings used only to order edits), so
   the copy merges exactly as before. Feeds shared with or from contacts, and Sol's internal
   contact and sharing feeds, are not copied (they name old IDs).
5. **Redone by hand:** pairing my other devices and contacts, agent keys, followed app channels.

`sol status` and Settings say the upgrade happened and what to redo. If the upgrade fails half
way, the next start resumes it from `pre-pq/`.

## Bluetooth

Adverts are unchanged (10-byte tags from the pair keys). Handshakes between known devices carry
two ML-DSA-87 signatures, the device key and the key exchange: about 14 KB, under two seconds on
L2CAP. Bundles by reference and resumption tickets (sending a bundle only when the peer's copy is
stale; a signature-free reconnect within 24 hours) are the follow-up that cuts this to about 2.5 KB.

## Costs accepted

Feed entries are signed one by one: 4.6 KB of signature per entry. Fine for how often apps write
(edits are debounced); signing only a chain's newest entry is a later optimisation if storage or
sync time shows it.

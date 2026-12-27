# Decision record · Sol Console and service boundaries

**Decision.** Console is an operator view of the same Sol core. A service
role identifies work a device should do. Enabling it grants no additional
authority to that device, its visitors, or the apps it hosts. Continue to
use [Sol identity](IDENTITY.md), the [admin boundary](ADMIN.md) and the
[app API](API.md). Keep the normal personal experience available without
configuring a server. The [relay route](CONSOLE_RELAYS.md) carries a separately installed relay. Sol does not implement a relay or issue a Nostr identity.

## What informed this choice

| Reference | Observed distinction | Consequence for Sol |
| --- | --- | --- |
| Tailscale [Serve](https://tailscale.com/docs/features/tailscale-serve), [Funnel](https://tailscale.com/docs/features/tailscale-funnel), [machine sharing](https://tailscale.com/docs/features/sharing) | Serve can supply tailnet identity headers. Public Funnel traffic lacks them. Shared machines have separate reachability rules and default quarantine. | Distinguish paired access, selected personal recipients and public traffic. Never convert a remote IP or incoming header into a Sol identity. Require separate explicit public approval. |
| YunoHost [webadmin](https://doc.yunohost.org/admin/webadmin), [groups, permissions and portal tiles](https://doc.yunohost.org/admin/users/groups_and_permissions), [package manifest](https://github.com/YunoHost/example_ynh/blob/master/manifest.toml) | A package declares permission resources. Operators manage groups including anonymous visitors. Portal visibility has its own switch. | Let apps declare supported operations. Operators decide exposure. Check permission at discovery and use even if someone knows a hidden URL. Keep administration outside published routes. |
| Syncthing [device authentication](https://docs.syncthing.net/users/security.html), [folder modes](https://docs.syncthing.net/users/foldertypes.html) | A certificate identifies the device. Folder membership and direction determine sync behavior. Receive-only folders can still redistribute cluster changes. | Pairing, granting a resource, replicating bytes and publishing a service are separate decisions. Explain where copies remain after revocation. |
| IPFS [gateways](https://docs.ipfs.tech/concepts/ipfs-gateway/), [privacy and encryption](https://docs.ipfs.tech/concepts/privacy-and-encryption/) | Recursive gateways can retrieve missing content. Provider records can connect a peer to content identifiers despite transport encryption. | Do not turn serving one resource into arbitrary retrieval, peer discovery, caching or advertising. Require independent opt-in for any future providing policy and disclose its metadata. |

## Three separate choices

| Action | Required review | Consequence |
| --- | --- | --- |
| Private Share | Explicit contacts, exact resource, rights and duration where supported | Grant selected peers access. No public route, Nostr event, relay lookup or media upload. |
| Host | Operator, device, app instance, allowed service, exact route and audience | Create a revocable serving grant. Public exposure requires explicit approval. The grant carries no signing authority. |
| Publish | App shows signing identity, exact event payload and tags, relay set, audience and media origin (or none) | Send only the reviewed public event to the selected relays. No automatic hosting, file sharing, URL translation or media upload. |

Never infer one choice from another. Keep existing personal sharing
private. If the app lacks an explicit publishing flow, leave Publish
unavailable. A public event may be copied across relays independently
of the selected destinations. A media URL can identify its original
host. Refuse private links and require a separate decision to release
media. Relay choice and audience are application decisions outside the
signature on a plain text note. Reconfirm changes before sending and
report per-relay acknowledgement or failure. A successful signature
alone does not prove delivery.

### Compatibility fixture

Run `test/console/publish.sh /path/to/solcrypt` with the reviewed
SolCrypt revision and its Go dependencies already cached. The script
archives that commit into temporary storage. It uses the real SolCrypt
extension v2 request and decision handlers against a disposable memsol
profile, with simulated user approval. It tests denial, replay, signing
a kind 1 text note, review changes, one loopback WebSocket relay
acknowledgement and rejection of a tampered event. Only the client
review and relay are test fixtures. This does not implement a Publish
action, exercise a browser extension UI, upload media or contact a
public relay.

## Decisions an operator should be able to review

* **Personal use.** Opening a native app on your own paired computer
  preserves its instance and data. Sharing an item with someone names a
  recipient and scope. Neither action publishes a URL. A forwarded service
  keeps its own login and stays in Shared Services.
* **Hosting.** Show the actual host, instance, route, audience, restrictions
  and status. A plan, local listener and externally confirmed working
  destination are distinct states. Keep public routes off by default.
  Bind one approved destination to one eligible service. Replacing a
  target or losing its identity requires review. A route change cannot
  silently transfer permission to another app.
* **Policy.** Sol checks the operator's authority and enforces ingress,
  method and resource limits. A trusted native caller context only exists
  on the authenticated app path. An app decides login, operations and
  content visibility. A public request must satisfy both policies. Allowing
  HTTP GET alone cannot guarantee a resource is safe for public reading.
* **Recovery.** Pause or revoke at the enforcement point even if the
  remote router is unavailable. Stop forwarding active traffic. Recheck
  authorization on restart. Keep actual router withdrawal separate from
  local revocation, as described in [router operations](CONSOLE_ROUTERS.md).
  Avoid storing request paths, tokens or cross-network identity mappings
  in diagnostics. Removing a route cannot recall downloaded content.

Review against direct requests as well as navigation. A private user
must fail after revocation even with a saved link. A public client with
forged identity headers must never reach personal UI, admin, app-internal
operations or another host. Verify that switching a role, restarting or
updating the app cannot silently create a route.

## Nostr relay and media boundary

A Nostr relay is a separate service with its own storage and policy.
A generic route cannot provide the following protocol behavior on its own.

* [NIP-01](https://github.com/nostr-protocol/nips/blob/master/01.md)
  defines signed events, WebSocket publishing, subscriptions and filters.
  Verify event identity and signature independently of connection access.
  Apply policy to writes, queries, historical results and live fanout.
* [NIP-11](https://github.com/nostr-protocol/nips/blob/master/11.md)
  describes relay metadata via HTTP on the same URI. Advertise only
  implemented capabilities and intentional public contact details.
  [NIP-42](https://github.com/nostr-protocol/nips/blob/master/42.md)
  authenticates a connection using an ephemeral kind 22242 challenge.
  Check freshness, relay URL and challenge, never broadcast that event,
  and require new authentication after reconnect. Successful authentication
  still requires a separate authorization decision.
* [NIP-65](https://github.com/nostr-protocol/nips/blob/master/65.md)
  publishes replaceable kind 10002 relay preferences. Never automatically
  advertise a private destination, fetch a user-supplied relay list into
  server configuration, or treat listing as permission.
* [Blossom](https://github.com/hzrd149/blossom) serves SHA-256 addressed
  blobs over HTTP. [Upload management](https://github.com/hzrd149/blossom/blob/master/buds/02.md)
  and [kind 24242 authorization](https://github.com/hzrd149/blossom/blob/master/buds/11.md)
  are distinct from relay authentication. Require explicit server, action,
  digest and expiry checks for uploads. Public retrieval, deletion, quota
  and retention each need policy. Never mirror a private attachment or
  SolDrive directory by default.

**Private relay candidate.** Require authenticated reachability plus
approved Nostr identities and scoped reads and writes. Deny by default,
avoid public discovery, and keep data separate from any public instance.
Do not assume a paired device authorizes the Nostr key presenting an event.

**Public relay candidate.** Require a separate operator decision for public
reads. Keep writes restricted until configured. Bound connections,
subscriptions, event sizes, query cost, rates and storage. Define moderation,
abuse response, retention and deletion before opening access. Encrypted
transport does not hide authorship, subscriptions or timing from the relay.

**Keep identities independent.** No automatic link between a Sol person,
device, route key, relay operator, Nostr author and Blossom uploader.
Repeated public keys, hostnames, content hashes and traffic patterns can
still correlate them. SolCrypt already offers reviewed client signing,
including explicit relay-list replacement and scoped image authorization.
Its browser provider and Android signer keep keys in the vault. Neither
a public-key login nor approval of one upload grants general signing,
relay hosting or relay authentication. Do not assume NIP-42 support from
the different kind 24242. No server needs the user's vault.

SolCrypt evidence reviewed at
[11c6f8e](https://github.com/apv022/solcrypt/tree/11c6f8ebb6c01fd7ceea92ce411165b166f2813e)
includes README lines 173–220, `extension/nostr-provider.js` and
`android/src/app/solcrypt/NostrActivity.java` lines 25 and 133–152.

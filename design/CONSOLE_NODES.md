# Console node contract

A native desktop app can offer control of one local HTTP listener. The installed
app keeps its existing control socket, process and storage. Starting or stopping
the node controls just this listener. The declaration cannot start executables,
run scripts, select a remote host, grant access, share a service or publish a route.

## Example manifest

```json
{
  "id": "gallery", "name": "Gallery", "version": "1.0.0", "exec": "gallery",
  "operator": {
    "service": "photos-2", "description": "Published albums",
    "node": {
      "port": 8721,
      "status": "gallery.view_state", "health": "gallery.check",
      "start": "gallery.node.on", "stop": "gallery.node.off",
      "capacity": 8, "storage_bytes": 1073741824,
      "bandwidth_bytes_per_second": 65536,
      "identity_volume": "signer", "data_volume": "albums"
    }
  },
  "actions": [
    {"name": "gallery.view_state", "effect": "read"},
    {"name": "gallery.check", "effect": "read"},
    {"name": "gallery.node.on", "effect": "write", "input": {"type": "object"}},
    {"name": "gallery.node.off", "effect": "write"}
  ]
}
```

The whole operator section is optional. Omitting its node leaves a display
hint only. Treat service and description as untrusted text. All four node
actions are distinct, scoped to this app, and accept no parameters. Implement
them through the app's ordinary SDK handler. Return only a JSON object such as
`{"running":true,"healthy":true}` (Go type `sol.NodeStatus`). Both flags
are required. Keep detailed errors, credentials and diagnostics out of this
response. Start and stop should be idempotent. Health should check the actual
listener and its prerequisites. A status report alone cannot establish that
someone outside the host can connect.

Reserve these exact names for local owner operations using
`Manifest.IsNodeAction`. Exclude them from ordinary action calls and agent,
peer, app and paired web delegation. Apps must not expose equivalent controls
through a less restricted handler. Upgrade Sol on the host before installing
an app using this contract. Older hosts can ignore unknown metadata and expose
the four actions as ordinary actions.

The only endpoint is HTTP at `127.0.0.1` on the declared fixed port. Refuse
a port conflict, address substitution or implicit fallback to another listener.
The owner separately verifies and registers an HTTP service, then reviews
routing, the exact hostname, scope and authentication. Do not infer service
ownership from the hint or automatically publish after start, restart or upgrade.
Keep the app's own authentication, private UI and management APIs separate.

Capacity means concurrent clients. Storage and outbound bandwidth are in
bytes and bytes per second. These optional nonnegative integers are bounded
at 2^53 − 1. Zero means unspecified. Apps enforce their own limits. Console
route limits are independent. Volume names are optional logical labels with
the same 1–32 character lowercase DNS-label syntax as service names. They
authorize no filesystem access. Preserve identity and data outside the
replaceable executable. Continue to use the installed signed update source
and explicit compatibility checks. Require tested backups and restore before
a schema change. Never infer reversibility from these labels or a healthy flag.

## Adoption review

These are source observations and acceptance criteria. Neither reviewed
checkout declares a node. No app source, publisher or deployment changed.

### Ares at 84a183e

[Media and index listeners](https://github.com/apv022/ares/blob/84a183e47ad71f0fb28741498078bc934288da9e/internal/node/serve.go#L80)
are separate. The defaults in `internal/node/config.go` are loopback ports
8791 and 8792. Pick one explicit role, initially published media only. Ensure
mode changes and restarts cannot reopen a stopped listener. Keep the private
player, Studio, phone login and submission-capable index off that route.
`ares.status` returns detailed state and `ares.onion` requests publication.
Neither is a suitable node control. Add four dedicated app actions and report
listener failures. Keep the current GitHub channel declaration and publisher.
Preserve `keys/artist.json`, configuration, library and managed Sol blobs
across a binary change (see `internal/node/node.go`, initialization and keyPath).

Acceptance requires a disposable creator with a published track and a draft.
Verify owner-only start, seek and stop, unchanged artist identity and playable
published bytes after restart and update, denial for a delegated caller, and
no visibility of the draft, index or private player.

### RayTube at ee27230

[ServePublic and ClosePublic](https://github.com/apv022/raytube/blob/ee27230869b919ab9c75f89375cff37c6109e237/public.go#L25)
are candidates for the Watch listener. `raytube.go` restores PublicListen
at startup and `actions.go` reconfigures it. Reconcile those paths with
explicit owner state first. Keep the configured port fixed. Do not repurpose
`raytube.status` (detailed metrics), `raytube.stream.stop` (one stream) or
`raytube.public.onion` (publication). Preserve Studio editor policy, channel
identity, media and ingest authentication. The reviewed app.json lacks
an enrolled update source. A release workflow alone does not establish one.

Acceptance requires restoring a disposable stopped-node backup to a fresh
directory, checking channel identity and video bytes, and testing owner
start, health, stop and restart. A viewer must not control the listener,
edit Studio, see private videos or publish a stream. Confirm Watch routing
requires independent owner approval and preserve its stopped state on update.

## Run the two adapter examples

Use a Sol checkout with Go 1.27.5, the pinned app commits above in local
repositories and a populated Go module cache. Run from Sol's root.

```sh
bash test/console/adapters.sh /path/to/ares /path/to/raytube
```

The [driver](../test/console/adapters.sh) archives each exact commit to a
temporary directory, replaces its Sol v0.3.39 module **only in the copy**
with the local SDK and runs the race detector offline. No router, Sol
daemon, release signer or live profile is needed. The test uses a fresh
loopback port for each run, frozen in the in-memory example manifest.

The [shared example](../test/console/adapters/common.go.txt) starts with
the app's actual manifest. It adds four actions named
`<id>.console.status`, `<id>.console.health`, `<id>.console.start` and
`<id>.console.stop`, then re-parses the resulting manifest. A private
`sol.NewActions` test router receives simulated SDK caller headers. It
refuses guest, sibling, agent and app start requests, handles dry runs and
bind conflicts, and checks idempotent owner start and stop. It verifies
that the app's existing detailed status is unsuitable for `sol.NodeStatus`.
Never accept these caller headers from the listener under test.

| Example | Interface exercised | Checks on disposable data |
| --- | --- | --- |
| [Ares](../test/console/adapters/ares.go.txt) | `node.Open`, `UploadAudio`, `MediaHandler`, `CreatorState` | The media handler serves public CSS. An Ogg draft from the app's test fixtures stays inaccessible even by exact hash. Reopening the data directory preserves the artist ID and draft hash. |
| [RayTube](../test/console/adapters/raytube.go.txt) | `raytube.New`, `CreateChannel`, `ServePublic`, `ClosePublic`, `Channels` | The Watch listener serves a newly created channel's catalog. Studio remains inaccessible. Reopening the directory preserves the channel ID and name. |

Both listeners reject control requests. Only the test harness implements
the four new actions. Quotas and logical volumes are declarations only.
These checks cover source compatibility and listener isolation. Production
owner authentication, media playback, backup restore, upgrade continuity,
resource enforcement and persistence of a stopped listener still require
separate integrated app tests before adoption.

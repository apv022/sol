# AGENTS.md

Rules for anyone (human or agent) building Sol. Short on purpose; read it fully.

Start here: [design/VISION.md](design/VISION.md) (why), [design/ARCHITECTURE.md](design/ARCHITECTURE.md)
(how), [design/API.md](design/API.md) (the app contract), [design/PLAN.md](design/PLAN.md)
(tickets). The old proof of concept is in `~/solbak` (read-only reference; port code from it,
never edit it).

## Commands

```sh
make check   # gofmt + go vet + tests with -race. Must pass before you report a ticket done
make build   # bin/sol
make browser-test  # every */test/index.html in headless Firefox (~/.local/opt/firefox)
```

Open work: [TASKS.md](TASKS.md).

## Rules

1. **Purity.** The daemon does only what needs keys or the network, what two or more apps
   would otherwise each build, or managing Sol itself. Everything with its own noun (file,
   song, document) is an app.
2. **Apps use only the app API.** Default apps live in separate repos (see design/BUNDLES.md). They use public SDKs and the shared UI kit, never
   `internal/`. If an app needs something the API lacks, change `design/API.md` first.
3. **No third-party Go dependencies.** Keep the daemon limited to `wireguard-go`. The embedded Raygent runner also pulls in its existing TOML parser and terminal library. No
   Node.js anywhere (not even for tests), no npm, no build step for UIs: plain JS modules and
   `ui/kit`. Browser JS is tested in a browser with `ui/kit/testing.js` (`<suite>/test/index.html`).
4. **Agent first.** Every user-visible operation is an action in the app's manifest, reachable
   from `sol do` with `--json`, `--dry-run` and generated `--help`. The CLI is the agent
   interface (no MCP). A button that isn't an action is a bug.
5. **No polling.** State changes are pushed (events stream, feed replication).
6. **Never log secrets** (keys, tokens, pairing secrets, request bodies). Secret files `0600`,
   secret dirs `0700`, writes atomic.
7. **Never send bytes to a rejected connection.** Close and log.
8. **Honest stubs.** Unbuilt behaviour returns `not_implemented`, never fake success.
9. **Tests with every change.** Apps test against `memsol`; the daemon has e2e tests with
   several nodes in one process over the clearnet transport.
10. **Godoc on every exported identifier**, a package comment saying the package's job and
    invariants. Comment the why.
11. **Snappy and light UIs.** Read from local state, render immediately, no spinners for local
    data. Use the `ui/kit` tokens; escape every value that came from data before it reaches
    the DOM. Before building settings, a player, tiles, media rows or a full-screen view, use the
    ready-made kit patterns in `ui/kit/PATTERNS.md` (live at `/kit/patterns.html`): settings are
    rows with a switch, segmented control, choice or slider, never a bare text button per value.
12. **Linux and Android first,** but nothing Linux-only without a fallback: macOS must build and
    pass tests. Windows is not a native port: `Sol.exe` (`cmd/solwin`) runs the Linux build in
    WSL2 ([design/WINDOWS.md](design/WINDOWS.md)); Windows-specific code lives only there.
13. **One job, done well.** Each app does one thing and stands alone: installable, removable and
    replaceable without touching other apps. It keeps its data in the model that fits it
    (synced feeds with CRDTs for notes, tasks and calendars; the synced folder for files and
    media), and it can always export and import a standard format (Markdown, `.ics`, the original
    files), so nothing is locked in.

## Branches

Default branch only (APV, 2026-12-12): no feature branches, worktrees or PRs. Pull, small green commit, push; revert on main if needed. Two files are canonical in every repo: AGENTS.md (rules; this file) and TASKS.md (open work, briefs, handoffs). Read both before starting; update TASKS.md in the same commit as the work.

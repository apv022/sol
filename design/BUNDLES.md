# Default apps

A regular `make build` links Files, Notes, Tasks, Calendar and Raygent. The first build downloads Go modules. End users need only the Sol binary. The release build also embeds Tor. No app checkout, package installation, provider login or network request is required to start the bundled UIs.

Each app owns its manifest, UI, tests and data format. The Go module versions in go.mod and checksums in go.sum select the source. No sibling checkout or replace directive is needed. The four extracted apps use the public Sol SDK, shared UI kit and embedded JavaScript module. Their source history through 22f7656 is in this repo under apps/. Standalone repos are github.com/apv022/sol-files, sol-notes, sol-tasks and sol-calendar. Raygent lives at github.com/apv022/raygent.

## Updating an app

1. Run make check and make browser-test in the app repo. Use a reviewed commit from the remote.
2. In Sol, run `go get github.com/apv022/sol-notes@<commit>` (substitute the app), then `go mod tidy`. Review all version changes. Keep Sol's SDK independent of builtin imports.
3. Run `make check`, `make browser-test` and `make build`. Build the Android node as well. Test upgrades with a disposable copy. Existing app IDs, action names and data paths must survive. Existing external installations and uninstall markers take precedence.
4. For new icons, use `make icons MANIFESTS="../sol-notes/app.json"` with a writable app worktree. Never edit the Go module cache.

## Raygent

The host changes only the embedded manifest's executable to builtin:raygent. The standalone executable still works. The embedded runner serves the normal UI on Sol's listener. Local config, secrets and session state live under the app data directory. A local SolDrive can supply the shared brain. With a fresh profile, `sol do raygent.status --json` should report model_configured false. A scripted demo is available until the owner configures a model. Keep real provider keys out of tests.

Before shipping, verify a physical phone can reach the paired desktop and run a task. Verify the configured model, sandbox and remote execution separately from the offline demo.

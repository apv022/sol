# Default apps

A regular `make build` links Files, Photos, Notes, Tasks and Calendar. Raygent is installed separately. The first build downloads Go modules. End users need only the Sol binary. The release build also embeds Tor. No app checkout, package installation, provider login or network request is required to start the bundled UIs.

Each app owns its manifest, UI, tests and data format. The Go module versions in go.mod and checksums in go.sum select the source. No sibling checkout or replace directive is needed. The extracted apps use the public Sol SDK, shared UI kit and embedded JavaScript. Their source history through 22f7656 is in this repo under apps/. Standalone repos are github.com/apv022/sol-files, sol-photos, sol-notes, sol-tasks and sol-calendar. Raygent lives at github.com/apv022/raygent.

## Updating an app

1. Run make check and make browser-test in the app repo. Use a reviewed commit from the remote.
2. In Sol, run `go get github.com/apv022/sol-notes@<commit>` (substitute the app), then `go mod tidy`. Review all version changes. Keep Sol's SDK independent of builtin imports.
3. Run `make check`, `make browser-test` and `make build`. Build the Android node as well. Test upgrades with a disposable copy. Existing app IDs, action names and data paths must survive. Existing external installations and uninstall markers take precedence.
4. For new icons, use `make icons MANIFESTS="../sol-notes/app.json"` with a writable app worktree. Never edit the Go module cache.

## Raygent and other external apps

Raygent is not part of the current core binary. Follow the
[Raygent install guide](https://github.com/apv022/raygent#get-started), then open its installed app
on the execution host. Configure a model and credentials on that host. The shared brain can live
in SolDrive; local execution state and provider credentials stay on the runner. Earlier bundled
Android-local chats are not automatically visible in the separate APK: keep the existing Sol app
and its data until a supported migration is verified.

External projects build and update their own packages. Installation and updates use their own
documented trust path; a Sol build does not upgrade them merely because it was rebuilt.
See [hosted native UIs](API.md#hosted-native-uis-and-updates) for paired app discovery and
hosted updates.

Before shipping an external app release, verify the actual installed package and a paired device
on the target hardware. For Raygent, verify model configuration, tool isolation and remote
execution separately from its scripted offline demo.

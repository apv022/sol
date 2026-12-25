# Sol Home review

These Chromium captures use disposable Sol nodes and synthetic data. The two hosts each run a manually installed Reader fixture with the same app ID, a non-root landing page and no followed channels.

- [Apps on desktop](desktop.png) shows the two registrations and a shortcut to Homelab.
- [Sol Home](home.png) shows the selected device. The sidebar still lists all apps.
- [Apps on a narrow screen](phone.png) shows the directory filtered by name.
- [Settings on a narrow screen](phone-settings.png) shows the searchable categories.
- [Android bridge simulation](android-bridge-simulated.png) shows web controls with a test double for the Android bridge. No Android launcher is shown.

## Try it

Open **Apps** in Sol and search for an app or device. Open **More (…) → Add to Sol Home** on a specific registration. Home starts with an empty shortcut list. The full directory stays in Apps. Reload, open the tile and verify the host. Stop that host while another copy stays online. The shortcut should become unavailable. Choose **Remove from Sol Home** in Apps to remove it even when offline.

These preferences belong to this browser origin and device. Signing out clears them. Adding or removing a shortcut does not change installation, access or the publisher list. On Android, **Add to Android home screen** requests a separate launcher shortcut. Use the launcher to remove that shortcut.

In **Settings**, search for “wallpaper” or “automation” and expand the matching category. **Permissions** lists authorized connected apps when present. **Account** contains browser sessions. **Apps → Get apps** contains signed releases and publisher controls.

## Automated checks

Run `make check`, `make browser-test` and `make ui-e2e`. For the two-host fixture alone, run `go test -count=1 ./internal/e2e -run 'TestHomeShortcutHosts|TestHostedAppDirectory'`. Browser coverage for registration identities, offline states, missing permissions and Android bridge eligibility lives in `ui/home/test/grid.test.js`.

## Integration handoff

The desktop code commit is `3c64cd08addae9e669a303d96277d0b5bf46fa6b` on base `692932d`. The [shared-file resolution](android-integration.patch) targets Android commit `af9ea29b13995687ca85cffce22af3be00691a86`. Only use this resolution for those exact revisions. The patch requires the Android lane's embedded android.js and launcher changes. The desktop branch works independently with the existing bridge.

For the integrator, start from the clean common base with both branches fetched. To stage the tested combination without overwriting unrelated work, use a clean integration checkout. The first cherry-pick applies the desktop code only. The second will stop on the two shared UI files.

```sh
git cherry-pick 3c64cd08addae9e669a303d96277d0b5bf46fa6b
git cherry-pick af9ea29b13995687ca85cffce22af3be00691a86
git status --short
```

After checking that the only conflicts are ui/home/app.js and ui/home/home.css, take those files from the desktop code commit, then apply the bridge and safe-area integration.

```sh
git restore --source=3c64cd08addae9e669a303d96277d0b5bf46fa6b --staged --worktree -- ui/home/app.js ui/home/home.css
git show origin/ux-sol-desktop:docs/media/sol-home/android-integration.patch | git apply --index
git diff --cached --check
git cherry-pick --continue
make build check browser-test ui-e2e
```

Keep both TASKS entries. The combined source was exercised separately using the Android tree, the desktop changes and the shared-file resolution. No release was made. Run the Android lane’s build and emulator or device checks on the final integration.

## Workspace contract

Reviewed the UI Kit workspace at `683e159c12cf57abd1fd051908ca0af830608e2e`. Sol uses its existing icon registry, menu, preferences, theme and bottom navigation. The reading column is 44rem, the floating rail is at most 15rem, and primary row targets are 44px on desktop, 40px compact and 48px on phones. The app name launches, More exposes destination-specific actions and the empty Home links to Apps. Missing pins remain visible and removable to support temporarily disconnected devices. Settings use searchable disclosures in the existing route.

Chromium checks covered Apps and expanded Settings at 320, 390, 768 and 1440 CSS pixels. Checks also exercised 200% root text, keyboard menu activation, Escape, search, reload, exact host launch, disconnection and unpin. Physical IME, screen-reader speech, real Android launcher approval and browser zoom controls require separate checks.

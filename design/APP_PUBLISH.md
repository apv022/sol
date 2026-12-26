# Publish a native Sol app

A developer controls the app repository, builds, APK signing certificate and
Sol release key. An owner chooses the source and publisher on first install.
A downloaded manifest, an asset host or a CI build alone cannot confer trust.
The SDK requires no catalog entry or change to Sol for a new app.

## One desktop install, subsequent app updates

After publication, give each user the exact line from `solpublish verify` for
their platform. The general form is

```sh
sol app bootstrap APP OWNER/REPO CHANNEL_FINGERPRINT PLATFORM_ARTIFACT_SHA256
```

Before running it, confirm the app, repository and publisher fingerprint
through an independent authenticated path, such as the maintainer's signed
announcement. Installing grants execution as the local user. The digest
binds this command to the verified platform build. It will stop working if
Latest changes. Get a fresh verified line in that case. Accepting a key and
digest from a compromised asset host alone would defeat the initial check.
Keep the key fingerprint pinned across versions. Do not pipe an installer
from the release into a shell.

```sh
sol update --apps --check
sol update --apps
```

These are explicit checks and upgrades. The app does not supply an update
command. Stop local trust with `sol app revoke-updates APP INSTALLED_VERSION`.
Changing publisher or repository requires deliberate migration. Back up state
and verify a restore first. Check the app's migration and compatibility policy
before an upgrade. Reverting the binary alone cannot repair a database.

## Maintainer workflow

Use a reviewed version of Sol containing this command. To build the tools
from its checkout and run the native disposable smoke test on Linux or macOS:

```sh
go build -o bin/sol ./cmd/sol
go build -o bin/solpublish ./cmd/solpublish
export SOL="$PWD/bin/sol" SOLPUBLISH="$PWD/bin/solpublish"
bash cmd/solpublish/desktop_test.sh
```

The smoke builds the [example](../sdk/go/publish/example/main.go), signs two
versions under an ephemeral channel, compares deterministic archives,
runs `sol do comet.version --json` in a disposable local host and tests
explicit trust and revocation. It never uploads a release or contacts the
example repository.

Create one distinct Sol channel key per publisher boundary using
`sol channel new my-channel --out /protected/channel.key` on a protected
signing machine. Back it up securely. Keep the file private (0600, private
directory, equivalent ACL on Windows), outside the checkout, build and upload
trees. Keep the public fingerprint separately. The example below uses
Bash, `PIN` set to the independently reviewed fingerprint, `CHANNEL_KEY_FILE`
set to the secure path, and a clean build tree. Replace the example app,
binary and repository with your own. For an independent app use the public
`github.com/apv022/sol/sdk/go/sol` module package at a pinned Sol revision.

```bash
mkdir -p stage out
version=1.0.0
target="$(go env GOOS)-$(go env GOARCH)"
common=(--app comet --version "$version" --repository example/comet --publisher "${PIN:?}")
"$SOLPUBLISH" init "${common[@]}" --example --exec comet --out stage/app.json
go build -trimpath -buildvcs=false -o stage/comet ./sdk/go/publish/example
"$SOLPUBLISH" pack --dir stage --out "out/comet-$target.tar"
files=(--artifact "$target=out/comet-$target.tar")
args=("${common[@]}" "${files[@]}" --first)
# In a protected signing job with trusted tooling
"$SOLPUBLISH" sign "${args[@]}" --key "${CHANNEL_KEY_FILE:?}" --out out/sol-channel.bin
# On an independent verifier with no signing key
"$SOLPUBLISH" verify "${args[@]}" --record out/sol-channel.bin
```

Use `init` as a starting point. Omit `--example` for a real application and
maintain your own actions, permissions and UI in app.json. The repository
option declares `updates.method=github-channel`, `format=sol-app`,
`repository=OWNER/REPO`, and the exact `publisher`. Hand the same inputs to
sign and verify. Package only reviewed files. All regular files in stage are
public. Hidden files, common key file extensions and links are rejected.
The packer is not a secret scanner. Every output must be a new path.
The SDK also exposes `publish.Pack(writer, stageDir)`.

Build one canonical uncompressed tar per desktop target. File order, timestamps
and owner fields are normalized. Keep executable bits stable on helper files.
The verifier checks the executable header and architecture (Linux ELF,
Windows PE or macOS Mach-O), not that the app works. Test every build on the
target OS. The signature and record time can vary even with identical artifacts.
Use stable X.Y.Z versions and repeat `--artifact` for all platforms in **one**
record, up to eight artifacts, each at most 512 MiB. Publish the exact
filenames alongside `sol-channel.bin` on the same `vX.Y.Z` GitHub release.
Sol reads `https://github.com/OWNER/REPO/releases/latest/download/sol-channel.bin`.
The signed URLs point to that repository's versioned assets.

Use `--first` only for a new channel/app pair. Thereafter, replace it with
`--previous PATH_TO_LATEST_VERIFIED_RECORD` and bump the version everywhere.
Keep a protected ledger of the most recent release per app and serialize
signing jobs. Offline validation cannot know whether an older record was
supplied or another job signed concurrently. The previous record must verify
against the same app and publisher. The new version and sequence must advance.
To ship a repair, build a higher compatible version instead of replaying an old
record. Preserve all prior artifacts and records for investigation.

### Hosted updates with unchanged data

For a native app with a tested paired UI, explicitly set `paired_ui: true` and
a safe landing path in the installed manifest. Verify authorization, upgrade,
health and rollback on disposable data first. **Only** if the new version has
no data change relative to the exact previous version, pass both
`--previous prior.bin --no-data-change-from 1.0.0` to sign and verify
(using the actual prior version). This signs the release note
`Sol-No-Data-Change-From: 1.0.0`. The publisher is responsible for this
claim. Testing and the host's backup and health safeguards are still necessary.

For GitHub sources, run `sol update --apps --check` on the host before
requesting the offered version on an authorized paired administrator device.
The host verifies the request against the signed offer again. Leave the flag
off for first releases, unverified compatibility or data migrations. Signing
does not grant access to an app, enable pairing or opt users into updates.

### CI example for subsequent releases

In an isolated protected job, supply pinned tools, the reviewed app's clean
artifact, trusted public variables and the last signed record from protected
storage. Mount the key read-only on the signing runner. Never expose signing
credentials to pull requests or to an untrusted binary or build script.
The step prepares files only. Follow it with an independent verify job and your
normal gated release mechanism. Upload only the record and named artifacts.

```yaml
- name: Check version and sign the staged Linux build
  shell: bash
  run: |
    set -euo pipefail
    test "$GITHUB_REF_NAME" = "v$VERSION"
    args=(--app "$APP_ID" --repository "$GITHUB_REPOSITORY" --publisher "$PIN"
          --version "$VERSION" --previous "$PREVIOUS_RECORD"
          --artifact linux-amd64=out/app-linux-amd64.tar)
    "$SOLPUBLISH" sign "${args[@]}" --key "$CHANNEL_KEY_FILE" --out out/sol-channel.bin
    "$SOLPUBLISH" verify "${args[@]}" --record out/sol-channel.bin
```

### Sol-hosted channel option

Omit `--repository` throughout to declare `sol-channel`. Use the existing
[Sol channel](CHANNELS.md) hosting and explicit follow/install workflow.
The host can ingest a signed record and bytes via
`sol channel import out/sol-channel.bin --name my-channel --blob out/app-linux-amd64.tar`.
Only perform that step when ready to publish. Optional
`--mirror PLATFORM=https://host/path` entries must be public URLs without
credentials or query strings. GitHub bootstrap is specific to GitHub channels.

### Android

Start with your normal Android-signed APK. Sol's additional signature covers
the artifact hash and size. The Android signing key remains with the APK
builder. Register the matching external SDK manifest using the real package
ID and independently pinned, lowercase SHA-256 signing certificate digest.
For the example, replace the desktop init and file arguments above with

```bash
"$SOLPUBLISH" init "${common[@]}" --package org.example.comet --cert "$CERT_SHA256" --out android.json
files=(--artifact android-arm64=out/comet.apk --android-manifest android.json
       --build-tools "$ANDROID_HOME/build-tools/35.0.0")
```

For subsequent releases also include `--previous-apk PATH_TO_PREVIOUS_APK`.
One universal APK may be listed for several Android GOARCH targets. This
version checks upgrades against a single prior APK. Use one signer and a
positive increasing versionCode without versionCodeMajor. The tools verify
the old APK against the old record and check both APKs with Android Build
Tools. Supplying an Android registration manifest does not embed it into an
APK. Connect that same manifest from the app. Keep package, certificate,
publisher and repository unchanged. The desktop bootstrap snippet does not
apply to Android. Use the normal Android installer and user confirmation.

Run `bash cmd/solpublish/android_test.sh` with the two binaries above, JDK on
PATH, and an absolute ANDROID_HOME containing platform 35 and Build Tools
35.0.0. The test signs two disposable no-code APKs and rejects wrong package,
wrong certificate and unchanged version code. It does not install an APK,
exercise Package Manager, or publish to a public channel.

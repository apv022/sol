# Disposable SDK acceptance

Use one owner with a paired laptop, another computer (optionally an Anchor) and an Android client. Use test data and keys. Keep computer labels different. Use a second identity as a negative control.

| Installation | Upgrade and refusal checks |
| --- | --- |
| Computer bundle from a followed channel | Verify selected publisher, format, app and predecessor. Start with automatic updates off. Reject key changes, commands, wrong formats and new permissions. A copied directory has no channel authority. |
| CONNECT Android client | Review the declared publisher. Offer a higher signed version on that channel. Verify Android shows the expected package and requires confirmation. Cancel once, then confirm and reopen. Reject a different APK signer, package, stale offer or modified bytes before handoff. |
| Bundled UI and separately installed local UI | Declare `android` in app.json. Try `microphone` from Notes and `share-file` from Files, then both from a separate app serving its own data. Deny once, grant once, revoke during capture or pending export. Repeat without the capability and from a hosted page. Expect denial. |

1. On the laptop open Apps. Select between local and remote instances, reopen and verify the chosen data. Browse a private synthetic commit using the [Gitbox check](API.md#disposable-gitbox-check). Host another declared app on the laptop and open it from the other computer. No port share is required. Two ordinary authenticated services must remain under Shared Services with their own login.
2. From Android request the same eligible hosted update twice. Close the client during download. Reopen, verify one installation and the original data, then fail the next health check and verify rollback. Disconnect the host and revoke the caller separately. Check for no data fallback, unauthorized access or remote Sol update action.
3. Warm Sol’s long-press menu. Change only pin order under Apps, reopen and check long-press rank without moving home icons. Tap notices for two signed clients and two sender devices with the same thread token. Verify app and device isolation, legacy Raygent chat, and Inbox fallback after revocation.

The Android API is documented in [API.md](API.md#android-client-capabilities). Notes and Files should supply their own declarations when their pinned versions support them. Files can switch to the SDK helper from a user gesture. Raygent can adopt `notice-thread` and verify the three extras against its own authenticated context. No camera-roll permission follows from either bridge. Photos backup needs separate consent, scoped OS access and offline import, deduplication and independent restore tests. Keep Studio access decisions in RayTube and vault operations local.

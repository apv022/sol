# Sol on Windows

Sol does not run natively on Windows. `Sol.exe` is a small launcher that runs the Linux build of
`sol` in its own WSL2 distro, the way a JVM runs Java: one runtime, the same everywhere. Decided
2026-12-06, after the native beta.6 build opened a console window per app (console children of a
detached daemon) that came back when closed.

Why: everything Sol does is Unix-shaped (sockets, permissions, inotify, signals). The native port
was small but every Windows difference was a bug nobody saw until a user did, and no one
working on Sol develops on Windows. WSL2 ships with Windows 11 and runs a real Linux kernel, so
Windows gets exactly the tested Linux build.

## Shape

```
Sol.exe (Windows, GUI subsystem: never a console window)
  ├─ wsl.exe -d Sol -u sol --exec /mnt/c/…/Programs/Sol/sol-linux run      (hidden; the daemon)
  │     stdout: "sol-host: {json}" lines (internal/hostlink); stderr: the daemon log
  ├─ watches %USERPROFILE%\SolDrive (ReadDirectoryChangesW) → `sol host-touch` (paths on stdin)
  ├─ shows toasts and opens the browser when the daemon asks
  └─ autostart (HKCU Run key), Start menu entry, install, update, uninstall
```

- **The distro** is `Sol`: Alpine minirootfs (pinned version and SHA-256 in
  `scripts/fetch-alpine.sh`, embedded in `Sol.exe`) plus a user `sol` (uid 1000) and
  `/etc/wsl.conf`. Not a scratch image: WSL mounts `C:\` by running the distro's own `mount`,
  which a scratch image lacks (seen on the probe). Its disk is `%LOCALAPPDATA%\Sol\wsl\ext4.vhdx`.
  Interop is off (`[interop] enabled=false`): nothing inside may start Windows programs, so an
  app cannot leave Linux that way; Sol needs none (the launcher does the Windows side).
  Automount stays on, so processes inside see `C:\` as the user, as a native Sol's apps see the
  user's home.
- **The binary** is `%LOCALAPPDATA%\Programs\Sol\sol-linux`, run from `/mnt/c`: updating Sol is
  replacing that file, the distro never changes. The data directory stays inside the distro
  (`/home/sol/.local/share/sol`, ext4), because drvfs has no real file permissions and secrets
  must stay `0600`.
- **Non-root, always.** The daemon signs in a browser whose loopback connection belongs to its
  own uid (ADMIN.md). Connections forwarded from Windows arrive from WSL's relay, never as uid
  1000, so Windows browsers get the login screen and `Sol.exe` signs them in with a login code.
  Running as root would let the relay (root) sign in any Windows user on the machine.
- **The synced folder** is `%USERPROFILE%\SolDrive` (`/mnt/c/Users/<u>/SolDrive`), next to the
  user's own folders, not `\\wsl$`. Not Documents: on Windows 11 that is often redirected into
  OneDrive, and two sync engines on one folder fight. `Sol.exe` passes it as
  `SOL_DEFAULT_FILES` (WSLENV `/p` translates the path); it is only the default of a new setup.
- **Live changes.** inotify inside WSL2 does not see writes made by Windows programs on `/mnt/c`
  (checked on the probe), so neither Files nor Notes (nor any app declaring `folders`) would
  notice a Word save. `Sol.exe` watches the folder with `ReadDirectoryChangesW` and, 1 s after the
  last change, sends the changed paths to `sol host-touch`, which sets each one's mtime to its own
  value inside Linux. Nothing changes on disk, but inotify raises `IN_MODIFY`, so every app's own
  watcher sees it: no app-specific call, no API change. A deleted path is reported through its
  nearest existing folder (apps rescan a folder they get an event for); a watcher overflow
  touches the whole folder. Changes made inside Linux reach the apps' watchers directly. Sol's
  own writes come back as Windows events and cost one touch that changes nothing, never a loop.
- **Lifetime.** `Sol.exe` holds the `wsl.exe` that runs the daemon. Ending that `wsl.exe` ends the
  daemon (checked), so there are no stray daemons. The daemon exiting 0 (`sol stop`) ends
  `Sol.exe`; any other exit restarts it with backoff (1 s doubling to 1 min).

## The host link

The daemon writes one line per message to stdout when `SOL_HOST=wsl`; the launcher parses lines
starting `sol-host: ` and ignores the rest. Messages (`internal/hostlink`):

| `t`      | fields         | the launcher                                                     |
|----------|----------------|------------------------------------------------------------------|
| `setup`  | `url`          | opens it if the person is waiting for Sol (the setup page)       |
| `ready`  | `ui`           | runs `sol open --print` and opens the login URL, if waiting      |
| `notify` | `title`,`body` | shows a toast (hidden PowerShell; text through the environment)  |
| `open`   | `url`          | opens it                                                         |

The launcher opens only `http://localhost:<port>/…`, `http://127.0.0.1:<port>/…` and
`http://<name>.localhost:<port>/…` URLs, never anything else a message names, and never logs a
host line (setup and login URLs carry secrets). On Linux the daemon's notifier and browser opener
send these messages instead of running `notify-send` and `xdg-open`, and the app-menu entries are
not written (WSLg would copy them into the Windows Start menu, where they cannot work).

## Commands

| command | what it does |
|---|---|
| `Sol.exe` | install or update if needed, start Sol if it is not running, open it in the browser |
| `Sol.exe --background` | the same without the browser (the login entry) |
| `Sol.exe install` | install or update only (CI, scripts) |
| `Sol.exe stop` | stop Sol (the daemon, then the launcher) |
| `Sol.exe autostart on\|off\|status` | the `HKCU\…\Run` entry; on by default after install |
| `Sol.exe uninstall` | after a confirmation: stop, unregister the distro (Sol's data on this PC), remove the login entry, Start menu entry and program folder. SolDrive is kept |
| `Sol.exe open [app]` | `sol open --print [app]` inside, opened on Windows |
| `Sol.exe <anything else>` | runs `sol <args>` inside with the same environment: `Sol.exe do files.list --json` is the agent interface (pipes work; an interactive console needs `start /wait` because the launcher is a GUI program). It runs in the current folder, and arguments that are Windows drive paths (alone or as `--flag=C:\x`) become `/mnt/c/...`, so `Sol.exe app install C:\x\myapp` works |

The second `Sol.exe` (a double-click while Sol runs) does not start anything: it drops a request
file in `%LOCALAPPDATA%\Sol\requests\` and the running launcher, which watches that folder,
opens the browser (or quits, for `stop`). The single-instance lock is
`%LOCALAPPDATA%\Sol\launcher.lock` opened with no sharing.

## Install and update

1. No WSL (`wsl.exe --status` fails): ask, run `wsl.exe --install --no-distribution` (it asks for
   admin itself), say a restart is needed, exit.
2. Copy `Sol.exe` to `%LOCALAPPDATA%\Programs\Sol\` and write `sol-linux` when its version
   differs (only the running launcher does this, and its daemon is not running yet).
3. No `Sol` distro: import the embedded Alpine, add the `sol` user, write `wsl.conf`, terminate it
   so the config applies.
4. First install only: turn on the login entry, add the Start menu entry, and ask whether other
   devices on the network may connect directly. Yes sets `networkingMode=mirrored` in
   `%USERPROFILE%\.wslconfig`. That file is shared by every WSL distro, which is why it is a
   question. It applies the next time WSL starts.

## Apps

Nothing changes in the app API. On Windows every app runs as a Linux process inside the distro,
so a third-party app ships its `linux-amd64` build for Windows users (a channel release's
`windows-amd64` artifact is never used). Apps see `SOL_FILES` as `/mnt/c/Users/<u>/SolDrive`.

## What Windows does not have

- **Bluetooth LE nearby.** WSL2 has no Bluetooth. Wi-Fi/LAN discovery works with mirrored
  networking; otherwise contacts connect through the transports that work behind NAT.
- **A tray icon.** Not built; `Sol.exe stop` or Settings stop it.
- **Windows on Arm.** Only amd64 is built.

## Testing

GitHub's `windows-latest` (Windows Server 2025) runs real WSL2. The `windows` CI job runs the
launcher's unit tests natively and an end-to-end test: build `Sol.exe` with its payload, install,
`Sol.exe init`, start in the background, create, edit and delete files from Windows in SolDrive
and see each reach Files, stop and check no daemon is left (`test/windows/e2e.ps1`). Everything else (daemon, apps) is tested on Linux and macOS.

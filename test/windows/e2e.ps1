# Sol.exe end to end on a Windows machine with WSL2 (GitHub's windows-latest has it): install,
# set up, start in the background, see a file written by Windows reach Files, stop.
# design/WINDOWS.md. Run from the repository root after scripts/build-windows.sh bin/Sol.exe.
$ErrorActionPreference = 'Stop'
$env:SOL_UNATTENDED = '1'   # no dialogs: every question is answered No
$env:SOL_NO_BROWSER = '1'
$exe = (Resolve-Path 'bin\Sol.exe').Path
$drive = Join-Path $env:USERPROFILE 'SolDrive'
$logs = Join-Path $PWD 'sol-logs'

# Sol.exe is a GUI program: run it with redirected output and wait, the way an agent would.
function Invoke-Sol([string[]]$argv, [switch]$AllowFail) {
    $out = New-TemporaryFile; $err = New-TemporaryFile
    $p = Start-Process -FilePath $exe -ArgumentList $argv -Wait -PassThru -NoNewWindow `
        -RedirectStandardOutput $out -RedirectStandardError $err
    $o = Get-Content -Raw $out; $e = Get-Content -Raw $err
    Remove-Item $out, $err
    if (-not $AllowFail -and $p.ExitCode -ne 0) {
        throw "Sol.exe $($argv -join ' ') exited $($p.ExitCode)`n$o`n$e"
    }
    return [pscustomobject]@{ Code = $p.ExitCode; Out = "$o"; Err = "$e" }
}

function Wait-Until([string]$what, [scriptblock]$ok, [int]$seconds = 90) {
    $deadline = (Get-Date).AddSeconds($seconds)
    while (-not (& $ok)) {
        if ((Get-Date) -gt $deadline) { throw "timed out waiting for $what" }
        Start-Sleep -Milliseconds 500
    }
    "ok: $what"
}

try {
    "--- install"
    Invoke-Sol @('install') | Out-Null
    $env:WSL_UTF8 = '1'
    if (-not ((wsl.exe --list --quiet) -contains 'Sol')) { throw 'the Sol distro is missing' }
    $who = wsl.exe -d Sol --exec /bin/sh -c 'id -un'
    if ($who -ne 'sol') { throw "default user is '$who', want sol" }
    if (-not (Test-Path $drive)) { throw "$drive was not created" }

    "--- set up (passthrough)"
    Invoke-Sol @('init', '--name', 'CI', '--transport', 'direct') | Out-Null
    $cfg = wsl.exe -d Sol --exec /bin/cat /home/sol/.local/share/sol/config.json
    $want = '/mnt/c' + ($drive.Substring(2) -replace '\\', '/')
    if (-not ($cfg -match [regex]::Escape($want))) { throw "synced folder is not $want`n$cfg" }

    "--- start in the background"
    $bg = Start-Process -FilePath $exe -ArgumentList '--background' -PassThru
    Wait-Until 'the daemon to answer' { (Invoke-Sol @('status') -AllowFail).Code -eq 0 }
    Wait-Until 'Files to run' { (Invoke-Sol @('do', 'files.status', '--json') -AllowFail).Code -eq 0 }

    "--- a file written by Windows reaches Files"
    Set-Content -Path (Join-Path $drive 'hello.txt') -Value 'hello from Windows' -NoNewline
    New-Item -ItemType Directory -Force (Join-Path $drive 'Notes') | Out-Null
    Set-Content -Path (Join-Path $drive 'Notes\todo.md') -Value '- milk' -NoNewline
    Wait-Until 'hello.txt in files.list' { (Invoke-Sol @('do', 'files.list', '--json') -AllowFail).Out -match 'hello\.txt' } 60
    Wait-Until 'Notes/todo.md in files.list' { (Invoke-Sol @('do', 'files.list', '--path', 'Notes', '--json') -AllowFail).Out -match 'todo\.md' } 60

    "--- an edit made by Windows reaches Files"
    $before = (Invoke-Sol @('do', 'files.stat', '--path', 'hello.txt', '--json')).Out
    Set-Content -Path (Join-Path $drive 'hello.txt') -Value 'hello again, longer now' -NoNewline
    Wait-Until 'the edit in files.stat' { $s = (Invoke-Sol @('do', 'files.stat', '--path', 'hello.txt', '--json') -AllowFail).Out; $s -match '"size":\s*23' } 60

    "--- a delete made by Windows reaches Files"
    Remove-Item (Join-Path $drive 'Notes\todo.md')
    Wait-Until 'todo.md gone from files.list' { -not ((Invoke-Sol @('do', 'files.list', '--path', 'Notes', '--json') -AllowFail).Out -match 'todo\.md') } 60

    "--- a second Sol.exe does not start another daemon"
    Invoke-Sol @('--background') | Out-Null
    if ($bg.HasExited) { throw 'the first Sol.exe exited' }

    "--- stop"
    Invoke-Sol @('stop') | Out-Null
    if (-not $bg.WaitForExit(30000)) { throw 'Sol.exe did not exit after stop' }
    $left = wsl.exe -d Sol -u root --exec /bin/sh -c 'ps -o args | grep -c "[s]ol-linux run" || true'
    if ([int]$left -ne 0) { throw "a daemon is still running in WSL ($left)" }
    "PASS"
}
catch {
    "FAILED: $_"
    "--- SolDrive as Linux sees it"
    wsl.exe -d Sol --exec /bin/sh -c ('ls -laR ' + $want)
    "--- files.status"; (Invoke-Sol @('do', 'files.status', '--json') -AllowFail).Out -split ',' | Select-String 'watch|scan|error|err'
    "--- inotify on /mnt/c: what busybox inotifyd sees"
    wsl.exe -d Sol --exec /bin/sh -c ('cd ' + $want + ' && (timeout 6 inotifyd - .:wcMymnd > /tmp/ino.txt 2>&1 &) ; sleep 1; echo linux > linux.txt; touch hello.txt; touch -c -m -r hello.txt hello.txt; sleep 2; echo === events; cat /tmp/ino.txt')
    "(Windows write while watching:)"
    $job = Start-Job { wsl.exe -d Sol --exec /bin/sh -c ('timeout 5 inotifyd - ' + $using:want + ':wcMymnd') }
    Start-Sleep 2; Set-Content -Path (Join-Path $drive 'win2.txt') -Value 'w'; Start-Sleep 4
    Receive-Job -Wait $job
    "--- files.list"; (Invoke-Sol @('do', 'files.list', '--json') -AllowFail).Out
    "--- after a manual files.sync"; Invoke-Sol @('do', 'files.sync', '--json') -AllowFail | Out-Null
    (Invoke-Sol @('do', 'files.list', '--json') -AllowFail).Out
    throw
}
finally {
    New-Item -ItemType Directory -Force $logs | Out-Null
    Copy-Item -ErrorAction SilentlyContinue (Join-Path $env:LOCALAPPDATA 'Sol\*.log') $logs
    "--- launcher.log"; Get-Content -ErrorAction SilentlyContinue (Join-Path $logs 'launcher.log') | Select-Object -Last 40
    "--- sol.log"; Get-Content -ErrorAction SilentlyContinue (Join-Path $logs 'sol.log') | Select-Object -Last 60
}

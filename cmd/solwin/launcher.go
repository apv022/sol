package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/apv022/sol/internal/hostlink"
)

const (
	distro    = "Sol"
	linuxUser = "sol"

	reqOpen = "open"
	reqQuit = "quit"

	settle     = time.Second      // quiet time after the last change in SolDrive before telling Sol
	restartMin = time.Second      // the daemon's restart backoff starts here...
	restartMax = time.Minute      // ...doubles up to here...
	healthyRun = 2 * time.Minute  // ...and resets after a run this long
	lockWait   = 30 * time.Second // how long a new Sol.exe waits for the old one to quit
	logMax     = 10 << 20         // a log this large at start moves to .1
)

// provision runs as root once, right after the import: the unprivileged user and wsl.conf.
// Interop is off: nothing inside the distro may start Windows programs (Sol needs none, and an
// app must not be able to leave Linux that way). Automount stays on: SolDrive and the binary
// are on C:.
const provision = `set -e
id sol >/dev/null 2>&1 || adduser -D -u 1000 -s /sbin/nologin sol
cat > /etc/wsl.conf <<'EOF'
[user]
default=sol
[interop]
enabled=false
appendWindowsPath=false
[automount]
enabled=true
root=/mnt/
EOF
test -s /etc/ssl/certs/ca-certificates.crt`

// payload is what Sol.exe carries: the Linux sol and the Alpine root filesystem.
type payload struct {
	Version string
	Sol     []byte
	Alpine  []byte
}

// launcher is one Sol.exe invocation.
type launcher struct {
	sys   sys
	wsl   string // wsl.exe; SOL_WSL_EXE replaces it (tests)
	prog  string // %LOCALAPPDATA%\Programs\Sol: Sol.exe and sol-linux
	state string // %LOCALAPPDATA%\Sol: lock, requests, logs, the distro's disk
	drive string // %USERPROFILE%\SolDrive
	pay   payload
	log   *slog.Logger
	logf  *os.File
	lock  func()
}

func newLauncher(s sys) (*launcher, error) {
	local, home := s.Env("LOCALAPPDATA"), s.Env("USERPROFILE")
	if local == "" || home == "" {
		return nil, errors.New("LOCALAPPDATA and USERPROFILE must be set")
	}
	l := &launcher{sys: s, wsl: "wsl.exe", prog: filepath.Join(local, "Programs", "Sol"),
		state: filepath.Join(local, "Sol"), drive: filepath.Join(home, "SolDrive"), pay: embedded()}
	if w := s.Env("SOL_WSL_EXE"); w != "" {
		l.wsl = w
	}
	l.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := os.MkdirAll(l.state, 0o700); err != nil {
		return nil, err
	}
	rotate(filepath.Join(l.state, "launcher.log"))
	if f, err := os.OpenFile(filepath.Join(l.state, "launcher.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
		l.logf = f
		l.log = slog.New(slog.NewTextHandler(f, nil))
	}
	return l, nil
}

func (l *launcher) close() {
	if l.lock != nil {
		l.lock()
		l.lock = nil
	}
	if l.logf != nil {
		_ = l.logf.Close()
		l.logf = nil
	}
}

func rotate(p string) {
	if fi, err := os.Stat(p); err == nil && fi.Size() > logMax {
		_ = os.Rename(p, p+".1")
	}
}

func (l *launcher) lockPath() string    { return filepath.Join(l.state, "launcher.lock") }
func (l *launcher) requestDir() string  { return filepath.Join(l.state, "requests") }
func (l *launcher) solExe() string      { return filepath.Join(l.prog, "sol-linux") }
func (l *launcher) versionFile() string { return filepath.Join(l.prog, "sol-linux.version") }

// wslCmd is a hidden wsl.exe with UTF-8 output.
func (l *launcher) wslCmd(args ...string) *exec.Cmd {
	c := l.sys.Command(l.wsl, args...)
	c.Env = append(os.Environ(), "WSL_UTF8=1")
	return c
}

// solCmd runs the Linux sol inside the distro as the unprivileged user, with the launcher's
// environment: the host link on, and the default synced folder (WSLENV /p translates it).
func (l *launcher) solCmd(hidden bool, args ...string) (*exec.Cmd, error) {
	return l.solCmdIn("~", hidden, args...)
}

// solCmdIn is solCmd started in dir (a Linux path, or ~).
func (l *launcher) solCmdIn(dir string, hidden bool, args ...string) (*exec.Cmd, error) {
	bin, err := l.sys.LinuxPath(l.solExe())
	if err != nil {
		return nil, err
	}
	argv := append([]string{"-d", distro, "-u", linuxUser, "--cd", dir, "--exec", bin}, args...)
	var c *exec.Cmd
	if hidden {
		c = l.wslCmd(argv...)
	} else {
		c = exec.Command(l.wsl, argv...)
		c.Env = append(os.Environ(), "WSL_UTF8=1")
	}
	wslenv := hostlink.Env + ":SOL_DEFAULT_FILES/p"
	if old := os.Getenv("WSLENV"); old != "" {
		wslenv += ":" + old
	}
	c.Env = append(c.Env, hostlink.Env+"="+hostlink.Value, "SOL_DEFAULT_FILES="+l.drive, "WSLENV="+wslenv)
	return c, nil
}

// errRestart means WSL was just installed and Windows must restart first.
var errRestart = errors.New("restart Windows, then open Sol again")

// start is plain Sol.exe (open) and the login entry (--background).
func (l *launcher) start(open bool) error {
	release, err := l.sys.Lock(l.lockPath())
	if errors.Is(err, errLocked) {
		if l.pay.Version == "" || l.pay.Version == l.installedVersion() {
			if open {
				return l.sendRequest(reqOpen)
			}
			return nil
		}
		// A newer Sol.exe: the running one quits, then this one updates and takes over.
		l.log.Info("update: asking the running Sol.exe to quit", "to", l.pay.Version)
		if err := l.sendRequest(reqQuit); err != nil {
			return err
		}
		release, err = l.waitLock()
	}
	if err != nil {
		return err
	}
	l.lock = release
	defer func() { // let a waiting Sol.exe (an update) take over as soon as this one is done
		if l.lock != nil {
			l.lock()
			l.lock = nil
		}
	}()
	if err := l.install(); err != nil {
		if errors.Is(err, errRestart) {
			return nil
		}
		return err
	}
	return l.serve(open)
}

// waitLock waits for a quitting launcher to let go of the lock. A bounded wait on a handoff,
// not a watch on state: the old launcher is already stopping.
func (l *launcher) waitLock() (func(), error) {
	deadline := time.Now().Add(lockWait)
	for {
		release, err := l.sys.Lock(l.lockPath())
		if !errors.Is(err, errLocked) || time.Now().After(deadline) {
			return release, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// sendRequest hands a request to the running launcher; with none running, open starts one
// and quit has nothing to do. quit waits until that launcher has gone.
func (l *launcher) sendRequest(kind string) error {
	if release, err := l.sys.Lock(l.lockPath()); err == nil {
		release()
		if kind == reqOpen {
			return l.start(true)
		}
		if l.sys.AttachConsole() {
			fmt.Println("Sol is not running.")
		}
		return nil
	}
	if err := os.MkdirAll(l.requestDir(), 0o700); err != nil {
		return err
	}
	p := filepath.Join(l.requestDir(), fmt.Sprintf("%s-%d", kind, time.Now().UnixNano()))
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		return err
	}
	if kind != reqQuit {
		return nil
	}
	release, err := l.waitLock()
	if err != nil {
		return err
	}
	release()
	return nil
}

// request is `Sol.exe stop` and friends.
func (l *launcher) request(kind string) error { return l.sendRequest(kind) }

func (l *launcher) installedVersion() string {
	b, _ := os.ReadFile(l.versionFile())
	return strings.TrimSpace(string(b))
}

// install makes sure WSL, the program folder, the Linux sol and the distro are in place.
// Idempotent; only the launcher holding the lock (or `Sol.exe install` while none runs) calls it.
func (l *launcher) install() error {
	if l.lock == nil {
		release, err := l.sys.Lock(l.lockPath())
		if err != nil {
			return fmt.Errorf("stop Sol first (Sol.exe stop): %w", err)
		}
		l.lock = release
	}
	if l.pay.Version == "" || len(l.pay.Sol) == 0 || len(l.pay.Alpine) == 0 {
		return errors.New("this Sol.exe was built without its Linux payload (build it with `make windows`)")
	}
	if err := l.wslCmd("--status").Run(); err != nil {
		l.log.Warn("WSL is not available", "err", err)
		if !l.sys.Message("Sol", "Sol runs on Windows Subsystem for Linux (WSL), which is not installed.\n\nInstall it now? Windows asks for permission, and you restart the PC afterwards.", true) {
			return errors.New("Sol needs WSL: run `wsl --install --no-distribution` as administrator, restart, then open Sol again")
		}
		c := exec.Command(l.wsl, "--install", "--no-distribution") // visible on purpose: it shows its progress
		if err := c.Run(); err != nil {
			return fmt.Errorf("installing WSL: %w", err)
		}
		l.sys.Message("Sol", "WSL is installed. Restart Windows, then open Sol again.", false)
		return errRestart
	}
	if err := os.MkdirAll(l.prog, 0o755); err != nil {
		return err
	}
	if exe, err := os.Executable(); err == nil {
		target := filepath.Join(l.prog, "Sol.exe")
		if !samePath(exe, target) {
			if err := copyFile(exe, target); err != nil {
				return fmt.Errorf("installing Sol.exe: %w", err)
			}
		}
	}
	if l.installedVersion() != l.pay.Version {
		l.log.Info("installing sol", "version", l.pay.Version)
		if err := writeAtomic(l.solExe(), l.pay.Sol); err != nil {
			return fmt.Errorf("installing sol: %w", err)
		}
		if err := writeAtomic(l.versionFile(), []byte(l.pay.Version+"\n")); err != nil {
			return err
		}
	}
	out, err := l.wslCmd("--list", "--quiet").Output()
	if err != nil && len(out) == 0 {
		out = nil // no distributions at all exits non-zero
	}
	if !hasDistro(out, distro) {
		if err := l.importDistro(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(l.drive, 0o755); err != nil {
		return err
	}
	return l.firstInstall()
}

// importDistro creates the Sol distro from the embedded Alpine.
func (l *launcher) importDistro() error {
	l.log.Info("creating the Sol distro")
	tmp := filepath.Join(l.state, "alpine.tar.gz")
	if err := os.WriteFile(tmp, l.pay.Alpine, 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	disk := filepath.Join(l.state, "wsl")
	if out, err := l.wslCmd("--import", distro, disk, tmp, "--version", "2").CombinedOutput(); err != nil {
		return fmt.Errorf("creating the Sol distro: %v: %s", err, bytes.TrimSpace(out))
	}
	if out, err := l.wslCmd("-d", distro, "-u", "root", "--exec", "/bin/sh", "-c", provision).CombinedOutput(); err != nil {
		_ = l.wslCmd("--unregister", distro).Run() // half-made: the next start tries again
		return fmt.Errorf("setting up the Sol distro: %v: %s", err, bytes.TrimSpace(out))
	}
	return l.wslCmd("--terminate", distro).Run() // wsl.conf applies from the next start
}

// firstInstall does the once-only parts: login entry, Start menu entry, the network question.
func (l *launcher) firstInstall() error {
	marker := filepath.Join(l.state, "installed")
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	on := true
	if _, err := l.sys.Autostart(&on, l.autostartCommand()); err != nil {
		l.log.Warn("no login entry", "err", err)
	}
	if lnk := l.shortcutPath(); lnk != "" {
		if err := l.sys.Shortcut(lnk, filepath.Join(l.prog, "Sol.exe")); err != nil {
			l.log.Warn("no Start menu entry", "err", err)
		}
	}
	if l.sys.Message("Sol", "Let your other devices on this network connect to Sol directly?\n\n"+
		"This turns on WSL's mirrored networking, which applies to every WSL distro on this PC, from the next time WSL starts. "+
		"Without it Sol still works, through connections that go around the local network.", true) {
		if err := l.setMirrored(); err != nil {
			l.log.Warn("mirrored networking not set", "err", err)
		}
	}
	return os.WriteFile(marker, []byte(l.pay.Version+"\n"), 0o600)
}

func (l *launcher) autostartCommand() string {
	return `"` + filepath.Join(l.prog, "Sol.exe") + `" --background`
}

func (l *launcher) shortcutPath() string {
	if a := l.sys.Env("APPDATA"); a != "" {
		return filepath.Join(a, "Microsoft", "Windows", "Start Menu", "Programs", "Sol.lnk")
	}
	return ""
}

func (l *launcher) setMirrored() error {
	p := filepath.Join(l.sys.Env("USERPROFILE"), ".wslconfig")
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeAtomic(p, []byte(withMirrored(string(b))))
}

// serve runs the daemon until it is stopped: restarts it when it fails, answers requests,
// relays host messages and SolDrive changes.
func (l *launcher) serve(open bool) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := os.MkdirAll(l.requestDir(), 0o700); err != nil {
		return err
	}
	if old, err := os.ReadDir(l.requestDir()); err == nil { // left by a launcher that died
		for _, e := range old {
			_ = os.Remove(filepath.Join(l.requestDir(), e.Name()))
		}
	}
	reqs, err := l.sys.Watch(ctx, l.requestDir())
	if err != nil {
		return fmt.Errorf("watching for requests: %w", err)
	}
	drive, err := l.sys.Watch(ctx, l.drive)
	if err != nil {
		l.log.Warn("SolDrive is not watched; Windows changes reach Sol at its next sync", "err", err)
	}
	// A daemon left by a launcher that was killed would make ours exit at once.
	if c, err := l.solCmd(true, "stop"); err == nil {
		_ = c.Run()
	}

	msgs := make(chan hostlink.Msg, 16)
	var done chan error
	var started time.Time
	backoff := restartMin
	run := func() {
		done = make(chan error, 1)
		started = time.Now()
		if err := l.startDaemon(msgs, done); err != nil {
			done <- err
		}
	}
	run()

	wantOpen := open
	setupURL, ready, quitting := "", false, false
	pending := map[string]bool{}
	var settleC, restartC <-chan time.Time
	var settleT *time.Timer
	for {
		select {
		case m := <-msgs:
			switch m.T {
			case hostlink.Setup:
				setupURL, ready = m.URL, false
				if wantOpen {
					l.openURL(setupURL)
					wantOpen = false
				}
			case hostlink.Ready:
				setupURL, ready = "", true
				if wantOpen {
					go l.openLogin()
					wantOpen = false
				}
				if len(pending) > 0 {
					settleC = time.After(0)
				}
			case hostlink.Notify:
				go func() {
					if err := l.sys.Toast(m.Title, m.Body); err != nil {
						l.log.Warn("notification not shown", "err", err)
					}
				}()
			case hostlink.Open:
				l.openURL(m.URL)
			}
		case p, ok := <-reqs:
			if !ok {
				reqs = nil
				continue
			}
			kind, ok := takeRequest(l.requestDir(), p)
			if !ok {
				continue
			}
			switch kind {
			case reqOpen:
				switch {
				case setupURL != "":
					l.openURL(setupURL)
				case ready:
					go l.openLogin()
				default:
					wantOpen = true
				}
			case reqQuit:
				l.log.Info("stopping")
				quitting = true
				if done == nil {
					return nil
				}
				go func() {
					if c, err := l.solCmd(true, "stop"); err == nil {
						_ = c.Run()
					}
				}()
			}
		case p, ok := <-drive:
			if !ok {
				l.log.Warn("SolDrive watcher stopped; Windows changes reach Sol at its next sync")
				drive = nil
				continue
			}
			pending[p] = true
			if settleT == nil {
				settleT = time.NewTimer(settle)
			} else {
				settleT.Reset(settle)
			}
			settleC = settleT.C
		case <-settleC:
			settleC = nil
			if !ready || len(pending) == 0 {
				continue
			}
			batch := pending
			pending = map[string]bool{}
			go l.touch(batch)
		case err := <-done:
			done, ready, setupURL = nil, false, ""
			if quitting || err == nil {
				l.log.Info("Sol stopped")
				return nil
			}
			if time.Since(started) > healthyRun {
				backoff = restartMin
			}
			l.log.Warn("Sol exited; restarting", "err", err, "in", backoff)
			restartC = time.After(backoff)
			backoff = min(backoff*2, restartMax)
		case <-restartC:
			restartC = nil
			run()
		}
	}
}

// startDaemon starts `sol run` in the distro. Host lines go to msgs (never logged), anything
// else on stdout and all of stderr to sol.log; done gets the exit.
func (l *launcher) startDaemon(msgs chan<- hostlink.Msg, done chan<- error) error {
	c, err := l.solCmd(true, "run")
	if err != nil {
		return err
	}
	logPath := filepath.Join(l.state, "sol.log")
	rotate(logPath)
	logf, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	c.Stderr = logf
	out, err := c.StdoutPipe()
	if err != nil {
		logf.Close()
		return err
	}
	if err := c.Start(); err != nil {
		logf.Close()
		return fmt.Errorf("starting Sol in WSL: %w", err)
	}
	l.sys.Contain(c)
	l.log.Info("Sol started", "pid", c.Process.Pid)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			if m, ok := hostlink.Parse(sc.Text()); ok {
				msgs <- m
			} else {
				_, _ = fmt.Fprintln(logf, sc.Text())
			}
		}
		err := c.Wait()
		logf.Close()
		done <- err
	}()
	return nil
}

// takeRequest reads a request file the watcher reported and removes it; ok is false for
// events that are not a new request (the removal itself, stray files).
func takeRequest(dir, p string) (string, bool) {
	if filepath.Dir(p) != filepath.Clean(dir) {
		return "", false
	}
	if err := os.Remove(p); err != nil {
		return "", false
	}
	kind, _, _ := strings.Cut(filepath.Base(p), "-")
	return kind, kind == reqOpen || kind == reqQuit
}

// touch tells the apps inside about paths Windows programs changed (`sol host-touch`).
func (l *launcher) touch(batch map[string]bool) {
	var lines []string
	for p := range batch {
		if p == "" {
			p = l.drive // the watcher lost track: everything
		}
		lp, err := l.sys.LinuxPath(p)
		if err != nil {
			continue
		}
		lines = append(lines, lp)
	}
	sort.Strings(lines)
	c, err := l.solCmd(true, "host-touch")
	if err != nil {
		return
	}
	c.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	if out, err := c.CombinedOutput(); err != nil {
		l.log.Warn("host-touch failed", "err", err, "out", string(bytes.TrimSpace(out)), "paths", len(lines))
	} else {
		l.log.Info("told Sol about Windows changes", "paths", len(lines))
	}
}

// openURL opens a loopback URL of the Sol UI; anything else is refused. The URL is not logged:
// setup and login URLs carry secrets.
func (l *launcher) openURL(u string) {
	if !loopbackURL(u) {
		l.log.Warn("refused to open a URL that is not Sol's own")
		return
	}
	if l.sys.Env("SOL_NO_BROWSER") == "1" {
		return
	}
	if err := l.sys.OpenURL(u); err != nil {
		l.log.Warn("could not open the browser", "err", err)
	}
}

// openLogin opens Sol (or one app) signed in: `sol open --print [app]` inside, opened here.
func (l *launcher) openLogin(app ...string) error {
	c, err := l.solCmd(true, append([]string{"open", "--print"}, app...)...)
	if err != nil {
		return err
	}
	out, err := c.Output()
	if err != nil {
		l.log.Warn("sol open failed", "err", err)
		return fmt.Errorf("sol open: %w", err)
	}
	u := lastLine(out)
	if !loopbackURL(u) {
		return errors.New("sol open printed no URL")
	}
	l.openURL(u)
	return nil
}

// openCmd is `Sol.exe open [app]`.
func (l *launcher) openCmd(args []string) error {
	if len(args) == 0 {
		return l.sendRequest(reqOpen)
	}
	return l.openLogin(args...)
}

// passthrough runs any other command as `sol <args>` inside and returns its exit code.
func (l *launcher) passthrough(args []string) int {
	console := l.sys.AttachConsole()
	out, _ := l.wslCmd("--list", "--quiet").Output()
	if !hasDistro(out, distro) || l.installedVersion() == "" {
		fmt.Fprintln(os.Stderr, "Sol is not installed yet: run Sol.exe first.")
		return 1
	}
	// Windows paths become the paths Linux sees them at (Sol.exe app install C:\x\app), and
	// the command runs in the folder Sol.exe was started in, so relative paths work too.
	dir := "~"
	if wd, err := os.Getwd(); err == nil {
		if lp, err := l.sys.LinuxPath(wd); err == nil {
			dir = lp
		}
	}
	args = l.linuxArgs(args)
	// With a console, wsl.exe shares it (no new window); without one it must be hidden.
	c, err := l.solCmdIn(dir, !console, args...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Sol:", err)
		return 1
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "Sol:", err)
		return 1
	}
	return 0
}

// linuxArgs translates arguments that are Windows drive paths, alone or as a flag's value
// (--out=C:\x), into Linux paths; everything else passes unchanged.
func (l *launcher) linuxArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = a
		prefix, val := "", a
		if strings.HasPrefix(a, "-") {
			k, v, ok := strings.Cut(a, "=")
			if !ok {
				continue
			}
			prefix, val = k+"=", v
		}
		if !looksLikeDrivePath(val) {
			continue
		}
		if lp, err := l.sys.LinuxPath(val); err == nil {
			out[i] = prefix + lp
		}
	}
	return out
}

// looksLikeDrivePath: C:\x or C:/x.
func looksLikeDrivePath(s string) bool {
	return len(s) >= 3 && isLetter(s[0]) && s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

// autostartCmd is `Sol.exe autostart on|off|status`.
func (l *launcher) autostartCmd(args []string) error {
	var on *bool
	switch {
	case len(args) == 0 || args[0] == "status":
	case args[0] == "on" || args[0] == "off":
		b := args[0] == "on"
		on = &b
	default:
		return errors.New("usage: Sol.exe autostart on|off|status")
	}
	enabled, err := l.sys.Autostart(on, l.autostartCommand())
	if err != nil {
		return err
	}
	if l.sys.AttachConsole() {
		if enabled {
			fmt.Println("Sol starts when you sign in to Windows.")
		} else {
			fmt.Println("Sol does not start at sign-in.")
		}
	}
	return nil
}

// uninstall removes Sol from this PC after a confirmation; SolDrive stays.
func (l *launcher) uninstall() error {
	if !l.sys.Message("Sol", "Remove Sol from this PC?\n\nSol's data on this PC (your identity here, apps, settings) is deleted. "+
		"Your other devices and the files in "+l.drive+" are kept. Make sure you have your backup words.", true) {
		return nil
	}
	if err := l.sendRequest(reqQuit); err != nil {
		return err
	}
	if err := l.wslCmd("--unregister", distro).Run(); err != nil {
		l.log.Warn("unregister", "err", err)
	}
	off := false
	_, _ = l.sys.Autostart(&off, l.autostartCommand())
	if lnk := l.shortcutPath(); lnk != "" {
		_ = os.Remove(lnk)
	}
	l.close()
	_ = os.RemoveAll(l.state)
	exe, _ := os.Executable()
	for _, name := range []string{"sol-linux", "sol-linux.version", "sol-linux.tmp"} {
		_ = os.Remove(filepath.Join(l.prog, name))
	}
	if !samePath(exe, filepath.Join(l.prog, "Sol.exe")) {
		_ = os.Remove(filepath.Join(l.prog, "Sol.exe"))
		_ = os.Remove(l.prog)
	}
	l.sys.Message("Sol", "Sol is removed. "+filepath.Join(l.prog, "Sol.exe")+" can be deleted now.", false)
	return nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return writeAtomic(to, b)
}

// writeAtomic writes through a temporary file in the same folder and renames it into place.
func writeAtomic(p string, b []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

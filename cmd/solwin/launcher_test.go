package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The launcher is tested against a fake wsl.exe: this test binary, started again with
// SOLWIN_FAKE_WSL set to a folder where it keeps its state and records what it was asked.

func TestMain(m *testing.M) {
	if d := os.Getenv("SOLWIN_FAKE_WSL"); d != "" && len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		os.Exit(fakeWSL(d, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func appendFile(p, s string) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		f.WriteString(s)
		f.Close()
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func fakeWSL(d string, args []string) int {
	appendFile(filepath.Join(d, "calls"), strings.Join(args, " ")+"\n")
	switch args[0] {
	case "--status":
		if exists(filepath.Join(d, "nowsl")) {
			return 1
		}
		return 0
	case "--list":
		b, _ := os.ReadFile(filepath.Join(d, "distros"))
		os.Stdout.Write(b)
		return 0
	case "--import":
		if b, err := os.ReadFile(args[3]); err != nil || len(b) == 0 {
			return 2
		}
		appendFile(filepath.Join(d, "distros"), args[1]+"\n")
		return 0
	case "--terminate", "--unregister":
		return 0
	}
	i := slices.Index(args, "--exec")
	if i < 0 {
		return 9
	}
	rest := args[i+1:]
	if rest[0] == "/bin/sh" {
		os.WriteFile(filepath.Join(d, "provision"), []byte(rest[2]), 0o600)
		return 0
	}
	appendFile(filepath.Join(d, "env"), "SOL_HOST="+os.Getenv("SOL_HOST")+"\nSOL_DEFAULT_FILES="+os.Getenv("SOL_DEFAULT_FILES")+"\nWSLENV="+os.Getenv("WSLENV")+"\n")
	switch rest[1] {
	case "run":
		os.WriteFile(filepath.Join(d, "running"), nil, 0o600)
		defer os.Remove(filepath.Join(d, "running"))
		os.Stdout.WriteString("Sol is running for Ann on pc.\n")
		os.Stdout.WriteString(`sol-host: {"t":"ready","ui":"http://localhost:7777"}` + "\n")
		os.Stdout.WriteString(`sol-host: {"t":"notify","title":"Ann","body":"hi"}` + "\n")
		os.Stdout.WriteString(`sol-host: {"t":"open","url":"http://evil.example:1/"}` + "\n")
		os.Stdout.WriteString(`sol-host: {"t":"open","url":"http://files.localhost:7777/"}` + "\n")
		os.Stderr.WriteString("a log line\n")
		for {
			if exists(filepath.Join(d, "stopped")) {
				os.Remove(filepath.Join(d, "stopped"))
				return 0
			}
			if exists(filepath.Join(d, "crash")) {
				os.Remove(filepath.Join(d, "crash"))
				return 3
			}
			time.Sleep(20 * time.Millisecond)
		}
	case "stop":
		if exists(filepath.Join(d, "running")) {
			os.WriteFile(filepath.Join(d, "stopped"), nil, 0o600)
		}
		return 0
	case "open":
		os.Stdout.WriteString("Opening Sol...\nhttp://localhost:7777/login?code=abc\n")
		return 0
	}
	os.Stdout.WriteString("ran: " + strings.Join(rest[1:], " ") + "\n")
	if rest[1] == "fail" {
		return 4
	}
	return 0
}

// fakeSys records what the launcher asks of Windows. The requests folder is watched by
// polling (test only).
type fakeSys struct {
	env map[string]string

	mu        sync.Mutex
	locks     map[string]bool
	messages  []string
	autostart string
	shortcuts []string

	opened chan string
	toasts chan string
}

func newFakeSys(env map[string]string) *fakeSys {
	return &fakeSys{env: env, locks: map[string]bool{},
		opened: make(chan string, 16), toasts: make(chan string, 16)}
}

func (f *fakeSys) Command(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }
func (f *fakeSys) Contain(*exec.Cmd)                             {}
func (f *fakeSys) Lock(p string) (func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locks[p] {
		return nil, errLocked
	}
	f.locks[p] = true
	return func() { f.mu.Lock(); delete(f.locks, p); f.mu.Unlock() }, nil
}

func (f *fakeSys) Watch(ctx context.Context, dir string) (<-chan string, error) {
	out := make(chan string)
	go func() {
		seen := map[string]bool{}
		for ctx.Err() == nil {
			es, _ := os.ReadDir(dir)
			for _, e := range es {
				if p := filepath.Join(dir, e.Name()); !seen[p] {
					seen[p] = true
					select {
					case out <- p:
					case <-ctx.Done():
						return
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	return out, nil
}

func (f *fakeSys) Message(title, text string, yesNo bool) bool {
	f.mu.Lock()
	f.messages = append(f.messages, text)
	f.mu.Unlock()
	return false
}
func (f *fakeSys) OpenURL(u string) error         { f.opened <- u; return nil }
func (f *fakeSys) Toast(title, body string) error { f.toasts <- title + ": " + body; return nil }
func (f *fakeSys) Autostart(on *bool, cmd string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if on != nil {
		f.autostart = ""
		if *on {
			f.autostart = cmd
		}
	}
	return f.autostart != "", nil
}
func (f *fakeSys) Shortcut(lnk, target string) error {
	f.mu.Lock()
	f.shortcuts = append(f.shortcuts, lnk+" -> "+target)
	f.mu.Unlock()
	return nil
}
func (f *fakeSys) AttachConsole() bool                { return false }
func (f *fakeSys) LinuxPath(p string) (string, error) { return "/lx" + filepath.ToSlash(p), nil }
func (f *fakeSys) Env(k string) string                { return f.env[k] }

type rig struct {
	t     *testing.T
	fake  string // the fake wsl's folder
	sys   *fakeSys
	local string
	home  string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	d := t.TempDir()
	r := &rig{t: t, fake: filepath.Join(d, "wsl"), local: filepath.Join(d, "local"), home: filepath.Join(d, "home")}
	for _, p := range []string{r.fake, r.local, r.home} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SOLWIN_FAKE_WSL", r.fake)
	r.sys = newFakeSys(map[string]string{"LOCALAPPDATA": r.local, "USERPROFILE": r.home,
		"APPDATA": filepath.Join(d, "appdata"), "SOL_WSL_EXE": os.Args[0]})
	return r
}

func (r *rig) launcher(version string) *launcher {
	r.t.Helper()
	l, err := newLauncher(r.sys)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(l.close)
	if version != "" {
		l.pay = payload{Version: version, Sol: []byte("ELF " + version), Alpine: []byte("alpine.tar.gz")}
	}
	return l
}

func (r *rig) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.fake, name))
	return string(b)
}

func (r *rig) waitFor(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func recv(t *testing.T, c chan string, what string) string {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return ""
	}
}

// The whole life of Sol.exe: install, start, open signed in, relay host messages, restart a
// crashed daemon, stop on request.
func TestStartServesAndStops(t *testing.T) {
	r := newRig(t)
	l := r.launcher("v1")
	errc := make(chan error, 1)
	go func() { errc <- l.start(true) }()

	got := []string{recv(t, r.sys.opened, "the login URL"), recv(t, r.sys.opened, "the app URL")}
	slices.Sort(got)
	if want := []string{"http://files.localhost:7777/", "http://localhost:7777/login?code=abc"}; !slices.Equal(got, want) {
		t.Fatalf("opened %v, want %v", got, want)
	}
	if n := recv(t, r.sys.toasts, "the toast"); n != "Ann: hi" {
		t.Fatalf("toast %q", n)
	}

	// Installed: the binary, its version, the distro made from the payload as the sol user.
	if b, _ := os.ReadFile(filepath.Join(r.local, "Programs", "Sol", "sol-linux")); string(b) != "ELF v1" {
		t.Fatalf("sol-linux %q", b)
	}
	if !hasDistro([]byte(r.read("distros")), "Sol") || !strings.Contains(r.read("provision"), "adduser -D -u 1000") ||
		!strings.Contains(r.read("provision"), "[interop]\nenabled=false") {
		t.Fatalf("distro %q, provision %q", r.read("distros"), r.read("provision"))
	}
	r.sys.mu.Lock()
	if !strings.HasSuffix(r.sys.autostart, `Sol.exe" --background`) || len(r.sys.shortcuts) != 1 || len(r.sys.messages) != 1 ||
		!strings.Contains(r.sys.messages[0], "mirrored") {
		t.Fatalf("first install: autostart %q, shortcuts %v, messages %v", r.sys.autostart, r.sys.shortcuts, r.sys.messages)
	}
	r.sys.mu.Unlock()
	env := r.read("env")
	if !strings.Contains(env, "SOL_HOST=wsl\n") || !strings.Contains(env, "SOL_DEFAULT_FILES="+filepath.Join(r.home, "SolDrive")+"\n") ||
		!strings.Contains(env, "WSLENV=SOL_HOST:SOL_DEFAULT_FILES/p") {
		t.Fatalf("daemon environment:\n%s", env)
	}
	if !strings.Contains(r.read("calls"), "-u sol --cd ~ --exec") || strings.Contains(r.read("calls"), "-u root --cd") {
		t.Fatalf("not run as sol:\n%s", r.read("calls"))
	}
	if b, _ := os.ReadFile(filepath.Join(r.local, "Sol", "sol.log")); !strings.Contains(string(b), "a log line") ||
		strings.Contains(string(b), "sol-host") || !strings.Contains(string(b), "Sol is running") {
		t.Fatalf("sol.log %q", b)
	}

	// A crash is restarted.
	os.WriteFile(filepath.Join(r.fake, "crash"), nil, 0o600)
	r.waitFor("the restart", func() bool {
		return strings.Count(r.read("calls"), " run\n") == 2 && exists(filepath.Join(r.fake, "running"))
	})
	if u := recv(t, r.sys.opened, "the restarted daemon's open"); u != "http://files.localhost:7777/" {
		t.Fatalf("after the restart opened %q (the login page must open only once)", u)
	}

	// A second Sol.exe asks this one to open the browser, then to stop.
	l2 := r.launcher("v1")
	if err := l2.start(true); err != nil {
		t.Fatal(err)
	}
	if u := recv(t, r.sys.opened, "the second open"); u != "http://localhost:7777/login?code=abc" {
		t.Fatalf("second open %q", u)
	}
	if err := l2.request(reqQuit); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Sol.exe did not stop")
	}
	select {
	case u := <-r.sys.opened:
		t.Fatalf("opened %q too (only loopback URLs may open)", u)
	default:
	}
}

// A newer Sol.exe makes the running one quit, updates the binary and takes over.
func TestUpdateTakesOver(t *testing.T) {
	r := newRig(t)
	old := r.launcher("v1")
	errc := make(chan error, 1)
	go func() { errc <- old.start(false) }()
	r.waitFor("v1 running", func() bool { return exists(filepath.Join(r.fake, "running")) })

	l := r.launcher("v2")
	errc2 := make(chan error, 1)
	go func() { errc2 <- l.start(false) }()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	sol := filepath.Join(r.local, "Programs", "Sol", "sol-linux")
	r.waitFor("v2 installed and running", func() bool {
		b, _ := os.ReadFile(sol)
		return string(b) == "ELF v2" && strings.Count(r.read("calls"), " run\n") == 2 && exists(filepath.Join(r.fake, "running"))
	})
	if strings.Count(r.read("calls"), "--import") != 1 {
		t.Fatal("the distro was imported again on update")
	}
	if err := r.launcher("").request(reqQuit); err != nil {
		t.Fatal(err)
	}
	if err := <-errc2; err != nil {
		t.Fatal(err)
	}
}

func TestInstallNeedsPayloadAndWSL(t *testing.T) {
	r := newRig(t)
	l := r.launcher("")
	if err := l.install(); err == nil || !strings.Contains(err.Error(), "payload") {
		t.Fatalf("no payload: %v", err)
	}
	l.close()
	os.WriteFile(filepath.Join(r.fake, "nowsl"), nil, 0o600)
	err := r.launcher("v1").install()
	if err == nil || !strings.Contains(err.Error(), "wsl --install") {
		t.Fatalf("no WSL: %v", err)
	}
	r.sys.mu.Lock()
	defer r.sys.mu.Unlock()
	if len(r.sys.messages) != 1 || !strings.Contains(r.sys.messages[0], "not installed") {
		t.Fatalf("messages %v", r.sys.messages)
	}
	if strings.Contains(r.read("calls"), "--install") {
		t.Fatal("installed WSL although the person said No")
	}
}

func TestPassthrough(t *testing.T) {
	r := newRig(t)
	if code := r.launcher("").passthrough([]string{"status"}); code != 1 {
		t.Fatalf("not installed: exit %d", code)
	}
	l := r.launcher("v1")
	if err := l.install(); err != nil {
		t.Fatal(err)
	}
	l.close()
	pr, pw, _ := os.Pipe()
	old := os.Stdout
	os.Stdout = pw
	code := r.launcher("").passthrough([]string{"status", "--json"})
	code2 := r.launcher("").passthrough([]string{"fail"})
	os.Stdout = old
	pw.Close()
	out, _ := io.ReadAll(pr)
	if code != 0 || code2 != 4 || string(out) != "ran: status --json\nran: fail\n" {
		t.Fatalf("exit %d, %d; output %q", code, code2, out)
	}
}

// winPaths is a fakeSys that translates paths the way Windows does.
type winPaths struct{ *fakeSys }

func (winPaths) LinuxPath(p string) (string, error) { return winToWSL(p) }

// `Sol.exe app install C:\...\raychat-app` must reach sol as the path Linux sees.
func TestLinuxArgs(t *testing.T) {
	l := &launcher{sys: winPaths{newFakeSys(nil)}}
	got := l.linuxArgs([]string{"app", "install", `C:\Users\Ann\raychat\build\raychat-app`, `--out=D:/keys/bot.key`,
		"--name", "C:", `relative\dir`, `--files`, `C:\Users\Ann\SolDrive`, "do", "files.read", "--path", "Notes/a.md"})
	want := []string{"app", "install", "/mnt/c/Users/Ann/raychat/build/raychat-app", "--out=/mnt/d/keys/bot.key",
		"--name", "C:", `relative\dir`, `--files`, "/mnt/c/Users/Ann/SolDrive", "do", "files.read", "--path", "Notes/a.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestPublishRequests(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "requests")
	if err := publishRequest(dir, reqQuit); err == nil {
		t.Fatal("published into missing directory")
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatalf("staging leak: %v, %v", entries, err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{reqOpen, reqQuit} {
		if err := publishRequest(dir, want); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatalf("published %v, %v", entries, err)
		}
		p := filepath.Join(dir, entries[0].Name())
		if got, ok := takeRequest(dir, p); !ok || got != want {
			t.Fatalf("claim: %q %v", got, ok)
		}
		if _, ok := takeRequest(dir, p); ok {
			t.Fatal("duplicate event claimed twice")
		}
	}
}

//go:build linux

package gateway

import (
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise Git's own smart HTTP implementation rather than emulating its
// endpoints. The localhost service deliberately requires its own login to push.
func TestSmartHTTP(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	git := func(ok bool, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if ok != (err == nil) {
			t.Fatalf("git result %v (expected success %t): %s", err, ok, out)
		}
		return strings.TrimSpace(string(out))
	}
	backend := filepath.Join(git(true, "--exec-path"), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend is not installed")
	}
	git(true, "init", "--bare", "-b", "main", "team/repo.git")
	git(true, "-C", "team/repo.git", "config", "http.receivepack", "true")
	git(true, "init", "-b", "main", "seed")
	commit := func(dir string) {
		git(true, "-C", dir, "-c", "user.name=Tester", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "Synthetic commit")
	}
	commit("seed")
	git(true, "-C", "seed", "push", "../team/repo.git", "main")
	first := git(true, "-C", "seed", "rev-parse", "HEAD")
	cgiHandler := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	var denied, posted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack" {
			if r.Header.Get("Authorization") != "Bearer synthetic" {
				denied.Add(1)
				http.Error(w, "requires login", 401)
				return
			}
			if r.Method == "POST" {
				posted.Add(1)
			}
		}
		cgiHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	a, b, _ := writeCert(t, root, read.Domain, 1, time.Now().Add(time.Hour))
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	route := func(p Policy) string {
		t.Helper()
		edge, ln, err := Listen("127.0.0.1:0", a, b, p.Wrap(p.Wrap(Origin(port), false), true))
		if err != nil {
			t.Fatal(err)
		}
		go edge.Serve(ln)
		t.Cleanup(func() { edge.Close() })
		return p.Domain + ":" + portString(ln)
	}
	fetch := route(read)
	write := route(Policy{read.Domain, read.Prefix, "full"})
	options := func(host string) []string {
		return []string{"-c", "http.proxy=", "-c", "credential.helper=", "-c", "http.curloptResolve=" + host + ":127.0.0.1", "-c", "http.sslCAInfo=" + a}
	}
	git(true, append(options(fetch), "clone", "https://"+fetch+"/team/repo.git", "copy")...)
	if got := git(true, "-C", "copy", "rev-parse", "HEAD"); got != first {
		t.Fatal("clone mismatch")
	}
	commit("copy")
	push := func(host string, auth, ok bool) {
		t.Helper()
		opts := options(host)
		if auth {
			opts = append(opts, "-c", "http.extraHeader=Authorization: Bearer synthetic")
		}
		git(ok, append(opts, "-C", "copy", "push", "https://"+host+"/team/repo.git", "main")...)
	}
	push(fetch, true, false)
	if denied.Load() != 0 || posted.Load() != 0 {
		t.Fatal("read grant allowed push request")
	}
	push(write, false, false)
	if denied.Load() == 0 || posted.Load() != 0 {
		t.Fatal("service login not enforced")
	}
	if got := git(true, "-C", "team/repo.git", "rev-parse", "HEAD"); got != first {
		t.Fatal("denied push changed repository")
	}
	push(write, true, true)
	if got := git(true, "-C", "team/repo.git", "rev-parse", "HEAD"); got != git(true, "-C", "copy", "rev-parse", "HEAD") || posted.Load() == 0 {
		t.Fatal("authenticated push failed")
	}
}

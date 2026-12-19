package cliupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/internal/identity"
)

func TestCompare(t *testing.T) {
	for _, v := range []string{"dev", "1.0.0-beta.1", "1.0.01", "99999999999999.3.4", "v1.2.3", ""} {
		if _, err := Compare(v, "0.1.2"); err == nil {
			t.Fatal(v)
		}
	}
	for v, want := range map[string]int{"0.3.14": 1, "0.3.9": 0, "0.2.99": -1} {
		if got, err := Compare(v, "0.3.9"); err != nil || got != want {
			t.Fatal(v)
		}
	}
}

// Test the real entry points with a test-only Go overlay. To include the
// separate Raygent checkout, set SOL_TEST_RAYGENT to its path and use a Go
// workspace containing both modules. No release has a runtime trust override.
func TestPersonalCLI(t *testing.T) {
	if testing.Short() || runtime.GOOS != "linux" {
		t.Skip("Linux executable integration")
	}
	t.Run("sol", func(t *testing.T) {
		exercise(t, "sol", "../../..", "github.com/apv022/sol/internal/daemon.Version", SolPublisher)
	})
	if dir := os.Getenv("SOL_TEST_RAYGENT"); dir != "" {
		t.Run("raygent", func(t *testing.T) {
			exercise(t, "raygent", dir, "github.com/apv022/raygent/internal/version.Version", RaygentPublisher)
		})
	}
}

func exercise(t *testing.T, name, dir, symbol, pin string) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte { b, e := os.ReadFile(path); must(e); return b }
	root := t.TempDir()
	bin := filepath.Join(root, ".local", "bin", name)
	must(os.MkdirAll(filepath.Dir(bin), 0700))
	config := filepath.Join(root, "config.json")
	must(os.WriteFile(config, []byte("keep me"), 0600))
	key, err := identity.NewKey()
	must(err)
	var record atomic.Value
	var asset, checks []byte
	var mode atomic.Int32
	started := make(chan bool, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			http.Error(w, "offline", 503)
			return
		case 2:
			started <- true
			<-r.Context().Done()
			return
		}
		switch r.URL.Path {
		case "/" + name + "/releases/latest/download/sol-channel.bin":
			w.Write(record.Load().([]byte))
		case "/" + name + "/releases/download/v1.2.4/SHA256SUMS":
			w.Write(checks)
		case "/" + name + "/releases/download/v1.2.4/" + name + "-" + platform:
			if mode.Load() == 3 {
				w.Write([]byte("partial"))
				return
			}
			w.Write(asset)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ca := filepath.Join(root, "ca.pem")
	must(os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600))
	src, err := filepath.Abs("update.go")
	must(err)
	overlay := filepath.Join(root, "overlay.json")
	patched := strings.ReplaceAll(strings.ReplaceAll(string(read(src)), origin, server.URL+"/"), pin, identity.ID(key.Ref()))
	file := filepath.Join(root, "update.go")
	must(os.WriteFile(file, []byte(patched), 0600))
	data, err := json.Marshal(map[string]any{"Replace": map[string]string{src: file}})
	must(err)
	must(os.WriteFile(overlay, data, 0600))
	build := func(version string) []byte {
		cmd := exec.Command("go", "build", "-overlay", overlay, "-ldflags", "-X "+symbol+"="+version, "-o", bin, "./cmd/"+name)
		cmd.Dir = dir
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v: %s", e, b)
		}
		return read(bin)
	}
	asset = build("1.2.4")
	old := build("1.2.3")
	must(os.Chmod(bin, 0700))
	publish := func(version, target string) {
		contents := asset
		file := name + "-" + target
		if name == "raygent" {
			checks = []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(asset), file))
			contents = checks
			file = "SHA256SUMS"
			target = "checksums"
		}
		sum := sha256.Sum256(contents)
		r := identity.Release{App: name, Version: version, Seq: 1, Time: 1700000000, Artifacts: []identity.Artifact{{Kind: identity.KindSolApp, Platform: target, Size: uint64(len(contents)), SHA256: sum[:], Mirrors: []string{server.URL + "/" + name + "/releases/download/v" + version + "/" + file}}}}
		must(r.Sign(key))
		record.Store(r.Marshal())
	}
	command := func(args ...string) *exec.Cmd {
		c := exec.Command(bin, append([]string{"update"}, args...)...)
		c.Env = []string{"HOME=" + root, "SSL_CERT_FILE=" + ca, "PATH=/usr/bin:/bin"}
		return c
	}
	run := func(ok bool, args ...string) string {
		t.Helper()
		b, e := command(args...).CombinedOutput()
		if (e == nil) != ok {
			t.Fatalf("%s %v: %v %s", name, args, e, b)
		}
		return string(b)
	}
	publish("1.2.4", platform)
	run(true, "--check")
	mode.Store(1)
	run(false)
	mode.Store(2)
	wait := command()
	must(wait.Start())
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		wait.Process.Kill()
		t.Fatal("no update request")
	}
	mode.Store(0)
	if !strings.Contains(run(false), "in progress") {
		t.Fatal("missing lock")
	}
	must(wait.Process.Kill())
	_ = wait.Wait()
	mode.Store(3)
	run(false)
	mode.Store(0)
	bad := bytes.Clone(record.Load().([]byte))
	bad[len(bad)-1] ^= 1
	record.Store(bad)
	run(false)
	publish("1.2.4", "other-platform")
	run(false)
	publish("1.2.2", platform)
	run(false)
	publish("1.2.4-beta.1", platform)
	run(false)
	if !bytes.Equal(read(bin), old) {
		t.Fatal("changed before verified update")
	}
	publish("1.2.4", platform)
	run(true)
	if !strings.Contains(run(true), "up to date") {
		t.Fatal("missing no-op")
	}
	st, err := os.Stat(bin)
	must(err)
	if st.Mode().Perm() != 0700 || !bytes.Equal(read(bin), asset) || !bytes.Equal(read(bin+".previous"), old) || string(read(config)) != "keep me" {
		t.Fatal("unexpected files after swap")
	}
}

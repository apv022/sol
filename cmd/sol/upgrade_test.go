package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
)

// TestSignedSelfUpdate builds both real executables. The Go overlay substitutes
// the publisher fingerprint and HTTPS origin in the first build. The second
// case additionally forces shutdown to race with the install reply.
// No runtime switch exists for changing either in a release.
func TestSignedSelfUpdate(t *testing.T) {
	if testing.Short() || runtime.GOOS != "linux" {
		t.Skip("Linux binary integration")
	}
	t.Run("normal", func(t *testing.T) { signedSelfUpdate(t, false) })
	t.Run("shutdown_before_reply", func(t *testing.T) { signedSelfUpdate(t, true) })
}

func signedSelfUpdate(t *testing.T, workerFirst bool) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	put := func(path string, b []byte) { must(os.WriteFile(path, b, 0600)) }
	read := func(path string) []byte { b, e := os.ReadFile(path); must(e); return b }
	key, err := identity.NewKey()
	must(err)
	var record, asset []byte
	var hits atomic.Int32
	var corrupt atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/sol/releases/latest/download/sol-channel.bin":
			w.Write(record)
		case "/binary":
			if corrupt.Load() {
				w.Write([]byte("incomplete"))
				return
			}
			w.Write(asset)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cert := filepath.Join(root, "ca.pem")
	put(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	t.Setenv("SSL_CERT_FILE", cert)
	src, err := filepath.Abs("../../internal/daemon/latest.go")
	must(err)
	patched := strings.ReplaceAll(string(read(src)), "https://github.com/apv022/", server.URL+"/")
	patched = regexp.MustCompile(`"sol":\s*"[a-z2-7]{52}"`).ReplaceAllString(patched, `"sol":"`+identity.ID(key.Ref())+`"`)
	if workerFirst {
		// Make the real restart worker request shutdown before the successful
		// handler can reply. Fail rather than hanging if the worker never starts.
		const marker = `row.Status = "restarting"`
		if strings.Count(patched, marker) != 1 {
			t.Fatal("missing self-update restart point")
		}
		patched = strings.Replace(patched, marker, marker+`
		select {
		case <-d.ShutdownRequested():
		case <-time.After(5 * time.Second):
			return nil, errors.New("worker did not request shutdown")
		}
		time.Sleep(100 * time.Millisecond)`, 1)
	}
	override := filepath.Join(root, "latest.go")
	put(override, []byte(patched))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{src: override}})
	must(err)
	manifest := filepath.Join(root, "overlay.json")
	put(manifest, overlay)
	bin := filepath.Join(root, "sol")
	build := func(path, v string, extra ...string) {
		args := append([]string{"build", "-o", path, "-ldflags", "-X github.com/apv022/sol/internal/daemon.Version=" + v}, extra...)
		if out, e := exec.Command("go", append(args, ".")...).CombinedOutput(); e != nil {
			t.Fatalf("build: %v %s", e, out)
		}
	}
	build(bin, "0.3.0", "-overlay", manifest)
	build(bin+".new", "0.3.1")
	asset = read(bin + ".new")
	sum := sha256.Sum256(asset)
	r := identity.Release{App: "sol", Version: "0.3.1", Time: 1700000000, Seq: 1, Artifacts: []identity.Artifact{{Kind: identity.KindSolApp, Platform: daemon.ThisPlatform, Size: uint64(len(asset)), SHA256: sum[:], Mirrors: []string{server.URL + "/binary"}}}}
	must(r.Sign(key))
	record = r.Marshal()
	dir, peer := filepath.Join(root, "d"), filepath.Join(root, "peer")
	for _, d := range []string{dir, peer} {
		solRun(t, bin, d, "init", "--name", filepath.Base(d), "--device", "test", "--files", filepath.Join(d, "drive"), "--listen", "127.0.0.1:0", "--transport", "clearnet")
		solRun(t, bin, d, "start")
		t.Cleanup(func() { _ = exec.Command(bin, "stop", "--dir", d).Run() })
	}
	c, err := daemon.Connect(dir)
	must(err)
	ctx := context.Background()
	var invite struct{ Link string }
	must(c.Do(ctx, "POST", "/admin/v1/invite", map[string]bool{}, &invite))
	other, err := daemon.Connect(peer)
	must(err)
	must(other.Do(ctx, "POST", "/admin/v1/pair", map[string]string{"link": invite.Link}, nil))
	before, err := daemon.Running(dir)
	must(err)
	data := filepath.Join(dir, "drive", "continuity.txt")
	put(data, []byte("kept"))
	cfg := read(filepath.Join(dir, "config.json"))
	if hits.Load() != 0 {
		t.Fatal("startup contacted source")
	}
	var rows []struct{ ID, Offer, Status string }
	must(c.Do(ctx, "POST", "/admin/v1/updates/check", struct{}{}, &rows))
	if len(rows) != 1 || rows[0].Offer == "" {
		t.Fatalf("no offer: %+v", rows)
	}
	var result struct{ ID, Status string }
	install := func(out any) error { return c.Do(ctx, "POST", "/admin/v1/updates/install", rows[0], out) }
	corrupt.Store(true)
	if install(nil) == nil {
		t.Fatal("corrupt bytes accepted")
	}
	corrupt.Store(false)
	must(install(&result))
	if result.ID != "sol" || result.Status != "restarting" {
		t.Fatalf("wrong install response: %+v", result)
	}
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		after, e := daemon.Running(dir)
		if e == nil && after.Version == "0.3.1" && len(after.PeerSessions) > 0 {
			if after.Me.Person.ID != before.Me.Person.ID || after.Me.Device.ID != before.Me.Device.ID || !bytes.Equal(cfg, read(filepath.Join(dir, "config.json"))) || string(read(data)) != "kept" || after.PID == before.PID {
				t.Fatal("continuity failure")
			}
			if _, e := os.Stat(bin + ".previous"); e != nil {
				t.Fatal(e)
			}
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("new version or peer failed to reconnect")
}

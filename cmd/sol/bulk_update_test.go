package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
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

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
)

// The fixture builds the actual CLI with a local TLS publisher and test pins.
// No release build can change its publisher through the environment.
func TestBulkUpdateAnchor(t *testing.T) {
	if testing.Short() || runtime.GOOS != "linux" {
		t.Skip("Linux disposable install")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	path := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	write := func(p string, b []byte) { must(os.MkdirAll(filepath.Dir(p), 0700)); must(os.WriteFile(p, b, 0700)) }
	read := func(p string) []byte { b, e := os.ReadFile(p); must(e); return b }
	key, e := identity.NewKey()
	must(e)
	var downloads, unexpected atomic.Int32
	data := map[string][]byte{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := data[r.URL.Path]
		if !ok {
			unexpected.Add(1)
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/blob/") {
			downloads.Add(1)
		}
		w.Write(b)
	}))
	defer srv.Close()
	write(path("ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	t.Setenv("SSL_CERT_FILE", path("ca.pem"))
	src, e := filepath.Abs("../../internal/daemon/latest.go")
	must(e)
	patched := strings.ReplaceAll(string(read(src)), "https://github.com/apv022/", srv.URL+"/")
	for _, id := range []string{"raygent", "raychat", "solcrypt", "ares"} {
		patched = regexp.MustCompile(`"`+id+`":\s*"[a-z2-7]{52}"`).ReplaceAllString(patched, `"`+id+`":"`+identity.ID(key.Ref())+`"`)
	}
	write(path("latest.go"), []byte(patched))
	overlay, e := json.Marshal(map[string]any{"Replace": map[string]string{src: path("latest.go")}})
	must(e)
	write(path("overlay.json"), overlay)
	bin := path("sol")
	if out, e := exec.Command("go", "build", "-overlay", path("overlay.json"), "-o", bin, ".").CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	dir := path("node")
	runOK := func(args ...string) string { return solRun(t, bin, dir, args...) }
	runPartial := func(args ...string) string {
		t.Helper()
		c := exec.Command(bin, args...)
		c.Env = append(os.Environ(), "HOME="+root, "SOL_DIR="+dir)
		out, err := c.CombinedOutput()
		if err == nil {
			t.Fatalf("expected partial exit: %s", out)
		}
		return string(out)
	}
	contains := func(out string, parts ...string) {
		t.Helper()
		for _, s := range parts {
			if !strings.Contains(out, s) {
				t.Fatalf("missing %q in %s", s, out)
			}
		}
	}
	bundle := func(id, v string) []byte {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		w := tar.NewWriter(z)
		for name, body := range map[string]string{
			"app.json": fmt.Sprintf(`{"id":%q,"version":%q,"name":"Fixture","exec":"run","scopes":[]}`, id, v),
			"run":      "#!/bin/sh\nexec sleep 3600\n",
		} {
			must(w.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(body)), Typeflag: tar.TypeReg}))
			_, e := w.Write([]byte(body))
			must(e)
			write(path("src", id, v, name), []byte(body))
		}
		must(w.Close())
		must(z.Close())
		return buf.Bytes()
	}
	release := func(id, v string, seq uint64, blob []byte) identity.Release {
		digest := sha256.Sum256(blob)
		return identity.Release{App: id, Version: v, Seq: seq, Time: 1700000000 + seq, Artifacts: []identity.Artifact{{Platform: daemon.ThisPlatform, Kind: identity.KindSolApp, Size: uint64(len(blob)), SHA256: digest[:], Mirrors: []string{srv.URL + "/blob/" + id}}}}
	}
	for id, v := range map[string]string{"raygent": "1.0.1", "raychat": "0.9.0", "solcrypt": "1.0.1", "ares": "1.0.1"} {
		blob := bundle(id, v)
		r := release(id, v, 2, blob)
		must(r.Sign(key))
		record := r.Marshal()
		if id == "solcrypt" {
			record[len(record)-1] ^= 1
		}
		data["/"+id+"/releases/latest/download/sol-channel.bin"] = record
		data["/blob/"+id] = blob
	}
	runOK("init", "--name", "Owner", "--device", "Anchor", "--listen", "127.0.0.1:0", "--transport", "clearnet", "--files", path("drive"))
	runOK("start")
	t.Cleanup(func() { _ = exec.Command(bin, "stop", "--dir", dir).Run() })
	runOK("update", "--apps", "--check")
	cfg := read(path("node", "config.json"))
	settings := []byte(`{"data":"/private/studio","allow":"paired-laptop"}`)
	for _, id := range []string{"ares", "raytube", "raygent", "raychat", "solcrypt", "git"} {
		bundle(id, "1.0.0")
		if id == "raytube" {
			write(path("src", id, "1.0.0", "studio-config.json"), settings)
		}
		runOK("app", "install", path("src", id, "1.0.0"))
	}
	contains(runPartial("update", "--apps", "--check"), "git 1.0.0: skipped: no trusted offer, use a signed channel")
	runOK("app", "remove", "git")
	ch, e := channels.NewKey("fixture")
	must(e)
	runOK("do", "sol.apps.follow", "--link", channels.FormatLink(ch.Public(), strings.Repeat("a", 56)+".onion"))
	offer := func(id, v string, seq uint64) {
		blob := bundle(id, v)
		r := release(id, v, seq, blob)
		must(r.Sign(ch.Private()))
		write(path("record"), r.Marshal())
		write(path("blob"), blob)
		runOK("channel", "import", path("record"), "--blob", path("blob"))
	}
	for _, id := range []string{"git", "removed"} {
		offer(id, "1.0.0", 1)
		runOK("do", "sol.apps.install", "--id", id, "--channel", ch.ID(), "--seq", "1")
		offer(id, "1.0.1", 2)
	}
	runOK("app", "remove", "removed")
	write(path("node", "appdata", "git", "state"), []byte("untouched"))
	runPartial("update", "--apps", "--app", "raygent")
	runPartial("update", "--apps", "--peer", "other")
	runPartial("update", "--apps=false")
	check := runPartial("update", "--apps", "--check")
	contains(check, "git 1.0.0: available 1.0.1", "raygent 1.0.0: available 1.0.1", "solcrypt 1.0.0: failed", "raychat 1.0.0: skipped: older", "ares 1.0.0: available 1.0.1", "raytube 1.0.0: skipped: managed")
	if downloads.Load() != 0 || strings.Contains(check, "removed 1.") {
		t.Fatal(check)
	}
	apply := runPartial("update", "--apps")
	contains(apply, "ares 1.0.0: updated 1.0.1", "git 1.0.0: updated 1.0.1", "raygent 1.0.0: updated 1.0.1", "solcrypt 1.0.0: failed")
	runOK("restart")
	contains(runPartial("update", "--apps"), "ares 1.0.1: up to date", "git 1.0.1: up to date", "raygent 1.0.1: up to date")
	runOK("do", "sol.apps.rollback", "--id", "git")
	contains(runPartial("update", "--apps"), "git 1.0.0: skipped: release held")
	runOK("do", "sol.apps.unfollow", "--channel", ch.ID())
	contains(runPartial("update", "--apps"), "git 1.0.0: skipped: no trusted offer")
	if _, err := os.Stat(path("node", "apps", "removed")); !os.IsNotExist(err) {
		t.Fatal("reinstalled removed app")
	}
	if !bytes.Equal(settings, read(path("node", "apps", "raytube", "studio-config.json"))) || !bytes.Equal(cfg, read(path("node", "config.json"))) || string(read(path("node", "appdata", "git", "state"))) != "untouched" || downloads.Load() != 2 || unexpected.Load() != 0 {
		t.Fatal("unexpected change or network request", downloads.Load(), unexpected.Load())
	}
	for _, id := range []string{"raytube", "ares", "git", "solcrypt", "raychat"} {
		runOK("app", "remove", id)
	}
	contains(runOK("update", "--apps"), "raygent 1.0.1: up to date")
}

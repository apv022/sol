package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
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
	"github.com/apv022/sol/sdk/go/sol"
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
	var upgraded atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		url := r.URL.Path
		if url == "/demo/catalog/releases/latest/download/sol-channel.bin" && !upgraded.Load() {
			url = "initial"
		}
		b, ok := data[url]
		if !ok {
			t.Log("unexpected URL", r.URL.Path)
			unexpected.Add(1)
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/releases/download/") {
			downloads.Add(1)
		}
		w.Write(b)
	}))
	defer srv.Close()
	write(path("ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	t.Setenv("SSL_CERT_FILE", path("ca.pem"))
	src, e := filepath.Abs("../../internal/daemon/latest.go")
	must(e)
	data["/apv022/sol/releases/latest/download/sol-channel.bin"] = []byte("no core fixture")
	patched := strings.ReplaceAll(string(read(src)), "https://github.com/", srv.URL+"/")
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
		manifest := fmt.Sprintf(`{"id":%q,"version":%q,"name":"Fixture","exec":"run","scopes":[]}`, id, v)
		if id == "reader" {
			manifest = strings.TrimSuffix(manifest, "}") + fmt.Sprintf(`,"updates":{"method":"github-channel","repository":"demo/catalog","publisher":%q,"format":"sol-app"}}`, identity.ID(key.Ref()))
		}
		if id == "folio" || id == "parcel" {
			manifest = strings.TrimSuffix(manifest, "}") + `,"updates":{"method":"sol-channel","publisher":"install","format":"sol-app"}}`
		}
		run := "#!/bin/sh\nexec sleep 3600\n"
		if id == "journal" {
			manifest = strings.TrimSuffix(manifest, "}") + `,"ui":"/landing","updates":{"method":"sol-channel","publisher":"install","format":"sol-app"}}`
			exe, err := os.Executable()
			must(err)
			run = fmt.Sprintf("#!/bin/sh\nexec %q -test.run '^TestLocalUpdateProcess$'\n", exe)
		}
		for name, body := range map[string]string{
			"app.json": manifest,
			"run":      run,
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
		return identity.Release{App: id, Version: v, Seq: seq, Time: 1700000000 + seq, Artifacts: []identity.Artifact{{Platform: daemon.ThisPlatform, Kind: identity.KindSolApp, Size: uint64(len(blob)), SHA256: digest[:], Mirrors: []string{srv.URL + "/apv022/" + id + "/releases/download/v" + v + "/bundle"}}}}
	}
	for id, v := range map[string]string{"raygent": "1.0.1", "raychat": "0.9.0", "solcrypt": "1.0.1", "ares": "1.0.1"} {
		blob := bundle(id, v)
		r := release(id, v, 2, blob)
		must(r.Sign(key))
		record := r.Marshal()
		if id == "solcrypt" {
			record[len(record)-1] ^= 1
		}
		data["/apv022/"+id+"/releases/latest/download/sol-channel.bin"] = record
		data["/apv022/"+id+"/releases/download/v"+v+"/bundle"] = blob
	}
	initial := bundle("reader", "1.0.0")
	initialRecord := release("reader", "1.0.0", 1, initial)
	initialRecord.Artifacts[0].Mirrors = []string{srv.URL + "/demo/catalog/releases/download/v1.0.0/bundle"}
	must(initialRecord.Sign(key))
	data["initial"] = initialRecord.Marshal()
	data["/demo/catalog/releases/download/v1.0.0/bundle"] = initial
	blob := bundle("reader", "1.0.1")
	record := release("reader", "1.0.1", 2, blob)
	record.Artifacts[0].Mirrors = []string{srv.URL + "/demo/catalog/releases/download/v1.0.1/bundle"}
	must(record.Sign(key))
	data["/demo/catalog/releases/latest/download/sol-channel.bin"] = record.Marshal()
	data["/demo/catalog/releases/download/v1.0.1/bundle"] = blob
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
	contains(runPartial("update", "--apps", "--check"), "raygent 1.0.0: skipped: no trusted offer")
	for _, id := range []string{"ares", "raygent", "raychat", "solcrypt"} {
		runOK("app", "trust-updates", id, "1.0.0", "apv022/"+id, identity.ID(key.Ref()))
	}
	runOK("app", "remove", "git")
	ch, e := channels.NewKey("fixture")
	must(e)
	runOK("do", "sol.apps.follow", "--link", channels.FormatLink(ch.Public(), strings.Repeat("a", 56)+".onion"))
	offer := func(id, v string, seq uint64) {
		blob := bundle(id, v)
		r := release(id, v, seq, blob)
		if id == "journal" {
			r.Notes = "Sol-No-Data-Change-From: 1.0.0"
		}
		must(r.Sign(ch.Private()))
		write(path("record"), r.Marshal())
		write(path("blob"), blob)
		runOK("channel", "import", path("record"), "--blob", path("blob"))
	}
	for _, id := range []string{"git", "removed", "parcel"} {
		offer(id, "1.0.0", 1)
		runOK("do", "sol.apps.install", "--id", id, "--channel", ch.ID(), "--seq", "1")
		offer(id, "1.0.1", 2)
	}
	runOK("app", "remove", "removed")
	// Unlisted desktop install through the real signed channel and Settings API.
	offer("folio", "1.0.0", 1)
	runOK("do", "sol.apps.install", "--id", "folio", "--channel", ch.ID(), "--seq", "1")
	offer("folio", "1.0.1", 2)
	client, e := daemon.ConnectLocal(dir)
	must(e)
	var rows []struct{ ID, Offer, Publisher string }
	must(client.Do(context.Background(), "POST", "/admin/v1/updates/check", nil, &rows))
	selected := ""
	for _, row := range rows {
		if row.ID == "folio" {
			if row.Publisher != ch.ID() {
				t.Fatal("missing verified signing fingerprint")
			}
			selected = row.Offer
		}
	}
	if selected == "" {
		t.Fatal("missing verified Settings offer", rows)
	}
	install := func(token string) error {
		return client.Do(context.Background(), "POST", "/admin/v1/updates/install", map[string]string{"ID": "folio", "Offer": token}, nil)
	}
	if install("stale") == nil {
		t.Fatal("installed stale offer")
	}
	must(install(selected))
	contains(runOK("update", "--app", "folio", "--check"), "up to date")
	runOK("do", "sol.apps.rollback", "--id", "folio")
	runOK("app", "revoke-updates", "folio", "1.0.0")
	runPartial("do", "sol.apps.update", "--id", "folio")
	runOK("app", "remove", "folio")

	write(path("node", "appdata", "parcel", "state"), []byte("retained"))
	write(path("node", "appdata", "git", "state"), []byte("untouched"))
	runPartial("update", "--apps", "--app", "raygent")
	runPartial("update", "--apps", "--peer", "other")
	runPartial("update", "--apps=false")
	check := runPartial("update", "--apps", "--check")
	contains(check, "parcel 1.0.0: available 1.0.1", "git 1.0.0: available 1.0.1", "raygent 1.0.0: available 1.0.1", "solcrypt 1.0.0: failed", "raychat 1.0.0: skipped: older", "ares 1.0.0: available 1.0.1", "raytube 1.0.0: skipped: managed")
	if downloads.Load() != 0 || strings.Contains(check, "removed 1.") {
		t.Fatal(check)
	}
	apply := runPartial("update", "--apps")
	contains(apply, "parcel 1.0.0: updated 1.0.1", "ares 1.0.0: updated 1.0.1", "git 1.0.0: updated 1.0.1", "raygent 1.0.0: updated 1.0.1", "solcrypt 1.0.0: failed")
	runOK("restart")
	contains(runPartial("update", "--apps"), "ares 1.0.1: up to date", "git 1.0.1: up to date", "raygent 1.0.1: up to date")
	runOK("do", "sol.apps.rollback", "--id", "parcel")
	if string(read(path("node", "appdata", "parcel", "state"))) != "retained" {
		t.Fatal("rollback lost app data")
	}
	contains(runPartial("update", "--apps", "--check"), "parcel 1.0.0: skipped: release held")
	runOK("app", "remove", "parcel")
	runOK("do", "sol.apps.rollback", "--id", "git")
	contains(runPartial("update", "--apps"), "git 1.0.0: skipped: release held")
	// A signed no-data-change UI update must restore the working version
	// even for a local-only client and leave the app data intact.
	offer("journal", "1.0.0", 1)
	runOK("do", "sol.apps.install", "--id", "journal", "--channel", ch.ID(), "--seq", "1")
	write(path("node", "appdata", "journal", "notes"), []byte("original"))
	offer("journal", "1.0.1", 2)
	contains(runPartial("update", "--app", "journal"), "restored healthy release")
	if string(read(path("node", "appdata", "journal", "notes"))) != "original" || !bytes.Contains(read(path("node", "apps", "journal", "app.json")), []byte("1.0.0")) {
		t.Fatal("UI rollback lost installation or data")
	}
	offer("journal", "1.0.2", 3)
	contains(runPartial("update", "--apps"), "journal 1.0.0: updated 1.0.2")
	runOK("app", "remove", "journal")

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
	// An independent owner approval installs a signed desktop app once.
	pin := identity.ID(key.Ref())
	digest := initialRecord.Artifacts[0].Hash()
	runPartial("app", "bootstrap", "reader", "https://server.invalid/feed", pin)
	runPartial("app", "bootstrap", "reader", "demo/catalog", ch.ID())
	runPartial("app", "bootstrap", "reader", "demo/catalog", pin, strings.Repeat("0", 64))
	runPartial("app", "bootstrap", "sol", "demo/catalog", pin)
	runPartial("app", "bootstrap", "other", "demo/catalog", pin)
	if downloads.Load() != 2 {
		t.Fatal("download before verifying approval")
	}
	contains(runOK("app", "bootstrap", "reader", "demo/catalog", pin, digest), "Installed reader 1.0.0")
	runPartial("app", "bootstrap", "reader", "demo/catalog", pin)
	upgraded.Store(true)
	runOK("restart")
	contains(runOK("update", "--apps", "--check"), "reader 1.0.0: available 1.0.1")
	contains(runOK("update", "--apps"), "reader 1.0.0: updated 1.0.1")
	contains(runOK("update", "--apps"), "reader 1.0.1: up to date")
	runOK("do", "sol.apps.rollback", "--id", "reader")
	contains(runPartial("update", "--apps"), "reader 1.0.0: skipped: release held")
	runOK("app", "remove", "reader")
	if unexpected.Load() != 0 || downloads.Load() != 4 {
		t.Fatal("unexpected network request", unexpected.Load(), downloads.Load())
	}
	// An unbound directory cannot choose its signer or repository.
	bundle("reader", "1.0.0")
	runOK("app", "install", path("src", "reader", "1.0.0"))
	runPartial("update", "--app", "reader", "--check")
	runPartial("app", "trust-updates", "reader", "1.0.0", "demo/other", pin)
	runPartial("app", "trust-updates", "reader", "1.0.0", "demo/catalog", ch.ID())
	runOK("app", "trust-updates", "reader", "1.0.0", "demo/catalog", pin)
	runOK("restart")
	contains(runOK("update", "--app", "reader", "--check"), "1.0.1")
	contains(runOK("update", "--app", "reader"), "Updated local Sol app reader to 1.0.1")
	runOK("app", "revoke-updates", "reader", "1.0.1")
	runOK("restart")
	runPartial("update", "--app", "reader", "--check")
	runOK("app", "trust-updates", "reader", "1.0.1", "demo/catalog", pin)
	contains(runOK("update", "--app", "reader", "--check"), "up to date")
}

func TestLocalUpdateProcess(t *testing.T) {
	if os.Getenv("SOL_APP_LISTEN") == "" {
		t.Skip("only runs in the installed test app")
	}
	api, err := sol.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := sol.LoadManifest("app.json")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /landing", func(w http.ResponseWriter, r *http.Request) {
		if manifest.Version == "1.0.1" {
			http.Error(w, "bad update", 500)
			return
		}
		fmt.Fprint(w, manifest.Version)
	})
	if err := sol.Serve(t.Context(), api, mux); err != nil {
		t.Fatal(err)
	}
}

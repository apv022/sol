package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestUpdateOrigins(t *testing.T) {
	url := "https://github.com/team/project/releases/download/v1.2.3/bundle"
	req := func(u string) *http.Request {
		r, e := http.NewRequest("GET", u, nil)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	for _, u := range []string{"https://foreign.example/file", "https://github.com/other/project/releases/download/v1.2.3/bundle", url + "/../other", url + "?url=x", "https://github.com/team/project/releases/download/v1.2.4/bundle"} {
		if repositoryAsset("team/project", "1.2.3", identity.Artifact{Mirrors: []string{u}}) == nil {
			t.Fatal(u)
		}
	}
	if repositoryAsset("team/project", "1.2.3", identity.Artifact{Mirrors: []string{url}}) != nil {
		t.Fatal("valid asset")
	}
	for _, u := range []string{"https://foreign.example/file", "https://github.com/team/other/releases/download/v1.2.3/bundle", "http://github.com/team/project/releases/download/v1.2.3/bundle", "https://release-assets.githubusercontent.com.example.org/file"} {
		if mirrorRedirect(req(u), []*http.Request{req(url)}) == nil {
			t.Fatal(u)
		}
	}
	if mirrorRedirect(req("https://release-assets.githubusercontent.com/asset"), []*http.Request{req(url)}) != nil {
		t.Fatal("CDN")
	}
	if mirrorRedirect(req("https://foreign.example/file"), []*http.Request{req("https://mirror.example/file")}) == nil {
		t.Fatal("cross-origin mirror")
	}
}

func TestMigrateUpdateReceipts(t *testing.T) {
	d := testDaemon(t)
	cs := d.chans
	install := func(id string) *sol.Manifest {
		dir := t.TempDir()
		if e := os.WriteFile(filepath.Join(dir, "app.json"), []byte(fmt.Sprintf(`{"id":%q,"name":"test","version":"1.2.3","exec":"run"}`, id)), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dir, "run"), []byte("#!/bin/sh\nexit 0\n"), 0700); e != nil {
			t.Fatal(e)
		}
		m, e := d.Host.Install(dir)
		if e != nil {
			t.Fatal(e)
		}
		return m
	}
	for _, id := range []string{"raygent", "raychat", "solcrypt", "ares"} {
		m := install(id)
		if _, e := cs.installedSource(m); e == nil {
			t.Fatal("inferred publisher by name")
		}
		b := appBinding{App: id, Version: m.Version, Channel: legacyPin(id), Seq: 9, Kind: identity.KindSolApp, Policy: PolicyOff}
		if e := cs.putBinding(b); e != nil {
			t.Fatal(e)
		}
		cs.migrateSources()
		got, e := cs.installedSource(m)
		if e != nil || got.Repository != "apv022/"+id || got.Channel != b.Channel || got.Seq != 9 {
			t.Fatal(id, got, e)
		}
		if pinFor(id) != "" {
			t.Fatal("app in bootstrap map")
		}
	}
	m := install("reader")
	k, e := identity.NewKey()
	if e != nil {
		t.Fatal(e)
	}
	pin := identity.ID(k.Ref())
	b := appBinding{App: m.ID, Version: m.Version, Channel: pin, Seq: 3, Kind: identity.KindSolApp, Policy: PolicyOff}
	if e = cs.putBinding(b); e != nil {
		t.Fatal(e)
	}
	cs.migrateSources()
	if _, e = cs.installedSource(m); e == nil {
		t.Fatal("unrecognized old binding")
	}
	cs.mu.Lock()
	cs.follows[pin] = &chanFollow{followed: true, onion: "first"}
	cs.mu.Unlock()
	cs.migrateSources()
	got, e := cs.installedSource(m)
	if e != nil || got.Onion != "first" || got.Channel != pin {
		t.Fatal(got, e)
	}
	changed := *m
	changed.Updates = &sol.UpdateSource{Method: "sol-channel", Format: "sol-app", Publisher: "install"}
	if _, e = cs.installedSource(&changed); e == nil {
		t.Fatal("changed declaration")
	}
	cs.mu.Lock()
	cs.follows[pin].onion = "other"
	cs.mu.Unlock()
	if _, e = cs.installedSource(m); e == nil {
		t.Fatal("origin changed")
	}
	cs.mu.Lock()
	cs.follows[pin].onion = "first"
	cs.mu.Unlock()
	if e = cs.approveSource(m.ID, SourceApproval{Version: m.Version, Revoke: true}); e != nil {
		t.Fatal(e)
	}
	cs.markAsked(got, 5)
	if _, e = cs.installedSource(m); e == nil {
		t.Fatal("stale notification revived revoked pin")
	}
	if e = cs.approveSource(m.ID, SourceApproval{Version: m.Version, Repository: "sol-channel", Publisher: pin}); e != nil {
		t.Fatal(e)
	}
	if b, e = cs.installedSource(m); e != nil || b.Seq != 3 || b.Policy != PolicyOff {
		t.Fatal(b, e)
	}
	for _, route := range []string{"source", "bootstrap"} {
		req := httptest.NewRequest("POST", "/admin/v1/updates/"+route+"/reader", strings.NewReader(`{"Version":"1.2.3","Revoke":true}`))
		response := httptest.NewRecorder()
		d.adminHandler().ServeHTTP(response, req.WithContext(context.WithValue(req.Context(), browserKey{}, "cookie")))
		if response.Code != http.StatusForbidden {
			t.Fatal(route, response.Code)
		}
	}
}

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubAndroidChannel(t *testing.T) {
	t.Setenv("SOL_ANDROID_SHELL", "1")
	d := testDaemon(t)
	key, err := identity.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := identity.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	const repo = "independent/catalog"
	const pkg = "org.example.tuner"
	const asset = "https://github.com/independent/catalog/releases/download/v1.1.0/tuner.apk"
	pin := identity.ID(key.Ref())
	m := &sol.Manifest{ID: "tuner", Name: "Tuner", Version: "1.0.0", Updates: &sol.UpdateSource{Method: "github-channel", Format: "apk", Repository: repo, Publisher: pin, Package: pkg, Cert: extCert}}
	if _, err = d.RegisterExternal(m, pkg, extCert, nil); err != nil {
		t.Fatal(err)
	}
	installed := func(cert string) {
		if err := os.WriteFile(filepath.Join(d.dir, "android-versions.json"), []byte(fmt.Sprintf(`{%q:{"cert":%q,"version":"1.0.0"}}`, pkg, cert)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	installed("wrong certificate")
	if _, ok := d.updateTargets()["tuner"]; ok {
		t.Fatal("mismatched app signer")
	}
	installed(extCert)
	if target := d.updateTargets()["tuner"]; target.Package != pkg || target.Cert != extCert {
		t.Fatal("missing Android binding")
	}
	apk := []byte("synthetic Android handoff bytes")
	sum := sha256.Sum256(apk)
	record := func(k identity.PrivateKey, url string) []byte {
		r := identity.Release{App: "tuner", Version: "1.1.0", Seq: 2, Time: 1700000000, Artifacts: []identity.Artifact{{Kind: "apk", Platform: "android-" + runtime.GOARCH, Size: uint64(len(apk)), SHA256: sum[:], Mirrors: []string{url}}}}
		if err := r.Sign(k); err != nil {
			t.Fatal(err)
		}
		return r.Marshal()
	}
	valid := record(key, asset)
	bad := record(other, asset)
	current := bad
	change := true
	client := &http.Client{Transport: updateTransport(func(req *http.Request) (*http.Response, error) {
		var data []byte
		switch req.URL.String() {
		case "https://github.com/independent/catalog/releases/latest/download/sol-channel.bin":
			data = current
		case asset:
			data = apk
			if change {
				current = bad
			}
		default:
			return nil, fmt.Errorf("unexpected update request %q", req.URL.Host)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}, Request: req}, nil
	})}
	d.chans.mu.Lock()
	d.chans.client = client
	d.chans.mu.Unlock()
	src := githubLatest{client}
	lookup := func() updateRow { row, _, _ := d.lookupUpdate(t.Context(), src, "tuner", "1.0.0"); return row }
	if lookup().Offer != "" {
		t.Fatal("wrong publisher")
	}
	current = record(key, strings.Replace(asset, repo, "other/catalog", 1))
	if lookup().Offer != "" {
		t.Fatal("wrong repository")
	}
	current = valid
	row := lookup()
	if row.Offer == "" || row.Publisher != pin {
		t.Fatal(row)
	}
	install := func() error { _, err := d.installLatest(t.Context(), src, "tuner", row.Offer); return err }
	if err := install(); err == nil || !strings.Contains(err.Error(), "offer changed") {
		t.Fatal("changed during download", err)
	}
	receipt := filepath.Join(d.dir, "android-install.json")
	if _, err := os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatal("created premature receipt")
	}
	current = valid
	change = false
	if err := install(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(receipt)
	var got map[string]string
	if err != nil || json.Unmarshal(data, &got) != nil || len(got) != 5 || got["hash"] != fmt.Sprintf("%x", sum) || got["package"] != pkg || got["cert"] != extCert || got["app"] != "tuner" || got["version"] != "1.1.0" {
		t.Fatal("invalid receipt")
	}

	req := httptest.NewRequest("POST", "/admin/v1/apps/tuner/remove", nil)
	response := httptest.NewRecorder()
	d.adminHandler().ServeHTTP(response, req)
	if response.Code != 200 && response.Code != 204 {
		t.Fatal("disconnect failed", response.Code)
	}
	if _, err := os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatal("stale receipt after disconnect")
	}
}

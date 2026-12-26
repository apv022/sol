package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestSignedAndroidClient(t *testing.T) {
	t.Setenv("SOL_ANDROID_SHELL", "1")
	d := testDaemon(t)
	ctx := context.Background()
	k, err := identity.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := identity.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	pin := identity.ID(k.Ref())
	m := sol.Manifest{ID: "reader", Name: "Reader", Version: "1.0.0", Updates: &sol.UpdateSource{Method: "sol-channel", Format: "apk", Publisher: pin}}
	if _, err = d.RegisterExternal(&m, "org.example.reader", extCert, nil); err != nil {
		t.Fatal(err)
	}
	changed := m
	changed.Updates = &sol.UpdateSource{Method: "sol-channel", Format: "apk", Publisher: identity.ID(other.Ref())}
	if _, err = d.RegisterExternal(&changed, "org.example.reader", extCert, nil); err == nil {
		t.Fatal("changed registration publisher")
	}
	if err = os.WriteFile(filepath.Join(d.dir, "android-versions.json"), []byte(fmt.Sprintf(`{"org.example.reader":{"cert":%q,"version":"1.0.0"}}`, extCert)), 0600); err != nil {
		t.Fatal(err)
	}
	if d.updateTargets()["reader"].Version != "1.0.0" {
		t.Fatal("not listed")
	}
	data := []byte("disposable APK staging fixture")
	mirror := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer mirror.Close()
	sum := sha256.Sum256(data)
	cs := d.chans
	cs.fold()
	cs.mu.Lock()
	cs.client = mirror.Client()
	cs.follows[pin] = &chanFollow{followed: true}
	cs.mu.Unlock()
	r := identity.Release{App: "reader", Seq: 3, Version: "1.1.0", Time: 1700000000, Artifacts: []identity.Artifact{{Kind: "apk", Platform: "android-" + runtime.GOARCH, Size: uint64(len(data)), SHA256: sum[:], Mirrors: []string{mirror.URL + "/client.apk"}}}}
	lookup := func(key identity.PrivateKey, kind string) updateRow {
		record := r
		record.Artifacts = append([]identity.Artifact(nil), r.Artifacts...)
		record.Artifacts[0].Kind = kind
		if err := record.Sign(key); err != nil {
			t.Fatal(err)
		}
		cs.mu.Lock()
		cs.releases[pin] = map[string]identity.Release{"reader": record}
		cs.mu.Unlock()
		// Exercise the background binding pass while each fixture is in
		// the cache, including the record deliberately filed under a wrong key.
		cs.bindExternal()
		row, _, _ := d.lookupUpdate(ctx, nil, "reader", "1.0.0")
		return row
	}
	if lookup(other, "apk").Offer != "" || lookup(k, "sol-app").Offer != "" {
		t.Fatal("wrong signer or format")
	}
	if _, ok := cs.binding("reader"); ok {
		t.Fatal("invalid record created a durable binding")
	}
	valid := lookup(k, "apk")
	offer := valid.Offer
	if offer == "" {
		t.Fatalf("missing offer: %s", valid.Status)
	}
	if _, err = d.installLatest(ctx, nil, "reader", "wrong"); err == nil {
		t.Fatal("unchecked offer")
	}
	// A cached offer cannot override a revoked channel or changed origin.
	for _, entry := range []chanFollow{{followed: false}, {followed: true, onion: "other"}} {
		cs.mu.Lock()
		cs.follows[pin] = &entry
		cs.mu.Unlock()
		if _, err = d.installLatest(ctx, nil, "reader", offer); err == nil {
			t.Fatal("revoked channel or changed origin")
		}
	}
	cs.mu.Lock()
	cs.follows[pin] = &chanFollow{followed: true}
	cs.mu.Unlock()
	if _, err = d.installLatest(ctx, nil, "reader", offer); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(d.dir, "android-install.json"))
	var stage map[string]string
	if err != nil || json.Unmarshal(b, &stage) != nil || stage["package"] != "org.example.reader" || stage["hash"] != fmt.Sprintf("%x", sum) || stage["cert"] != extCert {
		t.Fatal("wrong handoff")
	}
}

func TestBundleSource(t *testing.T) {
	m := &sol.Manifest{Updates: &sol.UpdateSource{Method: "sol-channel", Format: "sol-app", Publisher: "chosen"}}
	if bundleSource(m, "other") == nil || bundleSource(m, "chosen") != nil {
		t.Fatal("publisher substitution")
	}
	m.Updates.Format = "apk"
	if bundleSource(m, "chosen") == nil {
		t.Fatal("format substitution")
	}
}

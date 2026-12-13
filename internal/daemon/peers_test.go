package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/sol/internal/identity"
)

func TestPeerBookIgnoresOlderCallback(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	kr, err := identity.Create(filepath.Join(dir, "keys"), "Peer", "Laptop", now)
	if err != nil {
		t.Fatal(err)
	}
	older, err := kr.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kr.BumpEndpoints(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	newer, err := kr.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "peers.json")
	p, err := openPeers(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.putAll([]identity.Bundle{newer, older}); err != nil {
		t.Fatal(err)
	}
	reopened, err := openPeers(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.bundles()
	if len(got) != 1 || got[0].Endpoints.Seq != newer.Endpoints.Seq {
		t.Fatalf("reopened peer cache did not keep endpoint revision %d", newer.Endpoints.Seq)
	}
}

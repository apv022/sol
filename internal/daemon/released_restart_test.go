//go:build linux && amd64

package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/identity"
)

// TestReleasedRestart exercises the updater's swap and restart worker on private copies of
// signed Linux binaries. A paired client has to regain a session with the original identity.
// SOL_RESTART_FIXTURE contains {0.3.8,0.3.9}/{sol-channel.bin,sol-linux-amd64}.
func TestReleasedRestart(t *testing.T) {
	root := os.Getenv("SOL_RESTART_FIXTURE")
	if root == "" {
		t.Skip("set SOL_RESTART_FIXTURE to local signed Linux releases")
	}
	artifact := func(version string) (identity.Artifact, []byte) {
		t.Helper()
		dir := filepath.Join(root, version)
		raw, err := os.ReadFile(filepath.Join(dir, "sol-channel.bin"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := identity.ParseRelease(raw)
		if err != nil || r.Version != version {
			t.Fatalf("invalid record for %s: %v", version, err)
		}
		a, err := selectUpdate(r, "sol", "sol", "0.3.7", "linux-amd64")
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "sol-linux-amd64"))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(b)
		if uint64(len(b)) != a.Size || !bytes.Equal(digest[:], a.SHA256) {
			t.Fatal("unverified executable")
		}
		return a, b
	}
	priorVersion, nextVersion := "0.3.8", "0.3.9"
	routing := os.Getenv("SOL_ROUTING_GUEST") == "1"
	if routing {
		priorVersion, nextVersion = "0.3.10", "0.3.11"
		if !guestNetwork() {
			t.Fatal("routing drill requires an isolated root namespace")
		}
	}
	old, previous := artifact(priorVersion)
	next, candidate := artifact(nextVersion)
	tmp := t.TempDir()
	bin, blob := filepath.Join(tmp, "sol"), filepath.Join(tmp, "next")
	if err := os.WriteFile(bin, previous, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blob, candidate, 0600); err != nil {
		t.Fatal(err)
	}
	if routing {
		if attr, err := routingXattr(bin); err != nil || attr != "" {
			t.Fatal("fresh install has unexpected capabilities")
		}
		if err := exec.Command("setcap", "cap_net_admin=ep", bin).Run(); err != nil {
			t.Fatal(err)
		}
		if attr, err := routingXattr(bin); err != nil || attr != routingCapability {
			t.Fatal("missing prior grant")
		}
	}
	host := filepath.Join(tmp, "host")
	initNode := func(dir, name string, join bool) {
		t.Helper()
		cfg := Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "files"), Transports: []TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}
		if err := Init(dir, InitOptions{Name: "Alice", Device: name, Join: join, Config: cfg}); err != nil {
			t.Fatal(err)
		}
	}
	initNode(host, "test-host", false)
	if err := exec.CommandContext(t.Context(), bin, "start", "--dir", host).Run(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := exec.Command(bin, "stop", "--dir", host).Run(); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	}()
	before, err := Running(host)
	if err != nil || before.Version != priorVersion {
		t.Fatalf("initial version %q: %v", before.Version, err)
	}
	admin, err := Connect(host)
	if err != nil {
		t.Fatal(err)
	}
	var invite struct{ Link string }
	if err = admin.Do(t.Context(), "POST", "/admin/v1/invite", map[string]bool{"join": true}, &invite); err != nil {
		t.Fatal(err)
	}
	phone := filepath.Join(tmp, "phone")
	initNode(phone, "phone", true)
	client, err := Start(Options{Dir: phone, InProcessApps: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, _, err = client.Pair(t.Context(), invite.Link); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(host, "appdata", "test-state")
	if err = os.MkdirAll(filepath.Dir(marker), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(marker, []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	healthy := func(version string, oldPID int) int {
		t.Helper()
		for deadline := time.Now().Add(35 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			st, err := Running(host)
			if err != nil || st.Version != version || st.PID == oldPID {
				continue
			}
			if st.Me.Person.ID != before.Me.Person.ID || st.Me.Device.ID != before.Me.Device.ID {
				t.Fatal("identity changed")
			}
			if data, e := os.ReadFile(marker); e != nil || string(data) != "kept" {
				t.Fatal("lost app state")
			}
			for _, s := range st.PeerSessions {
				if s.ID == client.DeviceID() {
					t.Logf("paired session healthy on %s", version)
					return st.PID
				}
			}
		}
		t.Fatalf("no fresh paired session on %s", version)
		return 0
	}
	pid := healthy(priorVersion, 0)
	if err = replaceSol(bin, blob, old, host); !errors.Is(err, channels.ErrTampered) {
		t.Fatalf("expected digest rejection, got %v", err)
	}
	if b, err := os.ReadFile(bin); err != nil || !bytes.Equal(b, previous) {
		t.Fatal("digest rejection changed the executable")
	}
	if err = replaceSol(bin, blob, next, host); err != nil {
		t.Fatal(err)
	}
	pid = healthy(nextVersion, pid)
	if routing {
		if attr, err := routingXattr(bin); err != nil || attr != "" {
			t.Fatal("silent capability inheritance")
		}
		path := fmt.Sprintf("/proc/%d/exe", pid)
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		raw, e := os.ReadFile(filepath.Join(root, nextVersion, "sol-channel.bin"))
		if e != nil {
			t.Fatal(e)
		}
		release, e := identity.ParseRelease(raw)
		if e != nil {
			t.Fatal(e)
		}
		if verifyRoutingImage(f, release, priorVersion) == nil {
			t.Fatal("accepted another release version")
		}
		wrong, e := os.Open(filepath.Join(root, nextVersion, "sol-channel.bin"))
		if e != nil {
			t.Fatal(e)
		}
		defer wrong.Close()
		if verifyRoutingImage(wrong, release, nextVersion) == nil {
			t.Fatal("accepted unrelated bytes")
		}
		if e = verifyRoutingImage(f, release, nextVersion); e != nil {
			t.Fatal(e)
		}
		// Simulate approval in the isolated guest. Use the actual xattr writer.
		e = grantRouting(t.Context(), f, path, func(ctx context.Context, target string) error {
			return exec.CommandContext(ctx, "/usr/bin/setfattr", "-n", "security.capability", "-v", "0x"+routingCapability, target).Run()
		})
		if e != nil {
			t.Fatal(e)
		}
		if attr, err := routingXattr(bin); err != nil || attr != routingCapability {
			t.Fatal("missing explicit grant")
		}
		t.Log("signed upgrade required new consent and obtained only CAP_NET_ADMIN")
	}
	// Simulate a failed post-restart health check. Recovery must also work
	// when the candidate daemon is gone and cannot answer an admin request.
	if err = exec.CommandContext(t.Context(), bin, "stop", "--dir", host).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err = Running(host); err == nil {
		t.Fatal("candidate did not shut down")
	}
	if err = replaceSol(bin, bin+".previous", next, host); !errors.Is(err, channels.ErrTampered) {
		t.Fatalf("mismatched recovery artifact: %v", err)
	}
	if err = replaceSol(bin, bin+".previous", old, host); err != nil {
		t.Fatal(err)
	}
	healthy(priorVersion, pid)
}

// TestRejectedRestartImage verifies recovery when the OS cannot start the worker.
// The synthetic artifact exercises only the swap primitive, after signature verification.
func TestRejectedRestartImage(t *testing.T) {
	dir := t.TempDir()
	bin, blob := filepath.Join(dir, "sol"), filepath.Join(dir, "next")
	if err := os.WriteFile(bin, []byte("original"), 0700); err != nil {
		t.Fatal(err)
	}
	bad := []byte("not an executable")
	if err := os.WriteFile(blob, bad, 0600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(bad)
	artifact := identity.Artifact{SHA256: hash[:], Size: uint64(len(bad))}
	err := replaceSol(bin, blob, artifact, dir)
	var failed *os.PathError
	if !errors.As(err, &failed) || failed.Op != "fork/exec" {
		t.Fatalf("expected worker startup failure, got %v", err)
	}
	if data, err := os.ReadFile(bin); err != nil || string(data) != "original" {
		t.Fatal("original executable was not restored")
	}
}

func guestNetwork() bool {
	a, e := os.Readlink("/proc/1/ns/net")
	b, f := os.Readlink("/proc/self/ns/net")
	return e == nil && f == nil && a != b && os.Geteuid() == 0
}

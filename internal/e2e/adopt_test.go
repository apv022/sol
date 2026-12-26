package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/sol/internal/channels"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
	"github.com/apv022/sol/internal/identity"
)

// TestDirectAdoption uses two unmodified Linux Gitbox packages. All signing
// authority is disposable, local to this synthetic channel.
func TestDirectAdoption(t *testing.T) {
	old, next, cli := os.Getenv("SOL_GITBOX_TAR"), os.Getenv("SOL_GITBOX_ADOPT"), os.Getenv("SOL_ADOPT_CLI")
	if old == "" || next == "" || cli == "" {
		t.Skip("requires Gitbox 0.3.0 and 0.4.0 archives and Sol CLI")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	pub := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Publisher", Device: "Build"}, nil)
	home := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Owner", Device: "Desktop"}, nil)
	dev, err := sold.Connect(pub.Dir())
	must(err)
	f, err := os.Open(old)
	must(err)
	defer f.Close()
	root, err := channels.Unpack(f, filepath.Join(t.TempDir(), "direct"))
	must(err)
	repo := t.TempDir()
	run := func(program string, args ...string) string {
		t.Helper()
		c := exec.Command(program, args...)
		c.Dir = repo
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", program, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("git", "init", "-b", "main")
	must(os.WriteFile(filepath.Join(repo, "README.md"), []byte("synthetic"), 0600))
	run("git", "add", ".")
	run("git", "-c", "user.name=Test", "-c", "user.email=repo@example.invalid", "commit", "-m", "Disposable commit")
	tip := run("git", "rev-parse", "HEAD")
	data := filepath.Join(home.Dir(), "appdata", "git")
	run(filepath.Join(root, "ritbox"), "admin", "-data", data, "import", "-name", "orchard", "-source", repo)
	run(cli, "app", "install", "--dir", home.Dir(), root)
	check := func(v string) {
		t.Helper()
		if version(home, "git") != v || run("git", "--git-dir", filepath.Join(data, "repos", "orchard.git"), "rev-parse", "refs/heads/main") != tip {
			t.Fatal("version or data mismatch", v)
		}
		eventually(t, "repository list "+v, func() bool {
			raw, err := act(home, "git.list", map[string]string{})
			return err == nil && strings.Contains(string(raw), "orchard")
		})
	}
	check("0.3.0")
	key, err := channels.NewKey("review")
	must(err)
	blob, err := os.ReadFile(next)
	must(err)
	sum := sha256.Sum256(blob)
	must(dev.Upload(ctx, "/admin/v1/channels/blobs", bytes.NewReader(blob), nil))
	r := identity.Release{App: "git", Version: "0.4.0", Seq: 1, Time: uint64(time.Now().Unix()), Notes: "Sol-No-Data-Change-From: 0.3.0", Artifacts: []identity.Artifact{{Platform: sold.ThisPlatform, Kind: identity.KindSolApp, SHA256: sum[:], Size: uint64(len(blob))}}}
	must(r.Sign(key.Private()))
	must(dev.Do(ctx, "POST", "/admin/v1/channels/hosted", map[string]any{"name": "review", "record": r.Marshal()}, nil))
	var link string
	eventually(t, "publisher", func() bool {
		if h := pub.Hosted(); len(h) == 1 {
			link = h[0].Link
		}
		return link != ""
	})
	_, err = act(home, "sol.apps.follow", map[string]string{"link": link})
	must(err)
	var offer sold.AvailableApp
	eventually(t, "offer", func() bool { offer, _ = available(home, "git"); return offer.Seq == 1 })
	base := []string{"app", "adopt", "--dir", home.Dir(), "git", "0.3.0", offer.Channel}
	var preview struct {
		Offer  string
		Paired bool `json:"paired_ui"`
	}
	must(json.Unmarshal([]byte(run(cli, base...)), &preview))
	if len(preview.Offer) != 64 || !preview.Paired {
		t.Fatal("missing review")
	}
	check("0.3.0")
	for _, params := range [][]string{{preview.Offer, "local"}, {strings.Repeat("0", 64), "paired-ui"}} {
		if exec.Command(cli, append(base, params...)...).Run() == nil {
			t.Fatal("wrong access or stale offer accepted")
		}
	}
	check("0.3.0")
	run(cli, append(base, preview.Offer, "paired-ui")...)
	check("0.4.0")
	if exec.Command(cli, append(base, preview.Offer, "paired-ui")...).Run() == nil {
		t.Fatal("replayed adoption")
	}
	if out := run(cli, "update", "--dir", home.Dir(), "--app", "git", "--check"); !strings.Contains(out, "up to date") {
		t.Fatal(out)
	}
	_, err = act(home, "sol.apps.rollback", map[string]string{"id": "git"})
	must(err)
	check("0.3.0")
}

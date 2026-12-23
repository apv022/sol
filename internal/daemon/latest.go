package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/identity"
)

// Each executable has its own publisher. These are public channel fingerprints,
// independent of the download service and of the Android signing certificates.
var publisher = map[string]string{
	"sol":        "r2fqnx24uc3nfasntfv3cramdehlt5e7dl4ao5uvaeql4wdumz2q",
	"sol-mobile": "c3rwev6cf7gs3jcbmvl7tojol4u6pakwwmozxg246w5pu5v3gbvq",
	"raygent":    "f4mejrgcmxktd4i4bui35wdjwrwnt566ilmsrtk73dxmtkpazyza",
	"raychat":    "bja6x4jgzws63iiuez76niakqnlhqcryyhtb5vbtxkbrw2r3k3tq",
	"solcrypt":   "jomidbuxucdsuiiajcjndfat3zi5fxs6rx3yf6b76dqn62ogt5nq",
	"ares":       "xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa",
}

// androidPackage names the Android package of a pinned app whose package is not the
// default "app.<id>". Ares shipped as io.solarae.ares before that convention, and a package
// name cannot change without reinstalling, so its pinned updates match that package instead.
var androidPackage = map[string]string{
	"ares": "io.solarae.ares",
}

// expectedPackage is the Android package a pinned (manifest-less) update target must have.
func expectedPackage(id string) string {
	if p := androidPackage[id]; p != "" {
		return p
	}
	return "app." + id
}

// A drill build points the update check at an isolated test channel instead of GitHub's Latest
// release, so the whole path (check, offer, download, Android's confirmation) can be practised
// on a phone without publishing anything. Both are set only with -ldflags -X by a drill build
// (android/build.sh, SOL_DRILL_BASE and SOL_DRILL_PINS) and are honoured only when Version is a
// numbered beta: a stable build always uses GitHub and the pins above. updateBase is an https://
// prefix to which "<repo>/sol-channel.bin" is appended; updatePins is "repo=fingerprint,...".
var updateBase, updatePins string

// drill reports whether this build uses a test channel.
func drill() bool {
	return (updateBase != "" || updatePins != "") && strings.Contains(Version, "-beta.")
}

// releaseURL is where repo's current signed channel record is fetched.
func releaseURL(repo string) string {
	if drill() && strings.HasPrefix(updateBase, "https://") && strings.HasSuffix(updateBase, "/") {
		return updateBase + repo + "/sol-channel.bin"
	}
	return "https://github.com/apv022/" + repo + "/releases/latest/download/sol-channel.bin"
}

// pinFor is the publisher fingerprint repo's records must verify against.
func pinFor(repo string) string {
	if drill() {
		for _, kv := range strings.Split(updatePins, ",") {
			if k, v, ok := strings.Cut(strings.TrimSpace(kv), "="); ok && k == repo {
				return v
			}
		}
	}
	return publisher[repo]
}

type releaseSource interface {
	Latest(context.Context, string) (identity.Release, error)
}

type githubLatest struct{ client *http.Client }

func (g githubLatest) Latest(ctx context.Context, repo string) (identity.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", releaseURL(repo), nil)
	if err != nil {
		return identity.Release{}, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := g.client.Do(req)
	if err != nil {
		return identity.Release{}, errors.New("offline or unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return identity.Release{}, fmt.Errorf("release record unavailable (HTTP %d)", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, identity.MaxReleaseSize+1))
	if err != nil || len(b) > identity.MaxReleaseSize {
		return identity.Release{}, errors.New("invalid release record")
	}
	return identity.ParseRelease(b)
}

// Only stable and numbered beta versions can participate. Unknown development
// builds do not sort below production by accident.
var releaseNumber = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-beta\.([1-9][0-9]*))?$`)

func versionOrder(v string) ([4]int64, error) {
	var n [4]int64
	parts := releaseNumber.FindStringSubmatch(v)
	if parts == nil {
		return n, errors.New("unknown build version")
	}
	for i, s := range parts[1:] {
		if s == "" {
			n[i] = 1 << 32
			continue
		}
		x, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return n, errors.New("invalid version")
		}
		n[i] = x
	}
	return n, nil
}

type restartReply struct {
	row  updateRow
	done chan struct{}
}

type updateRow struct {
	ID        string
	Installed string
	Available string
	Status    string
	Offer     string
	APK       string
}

// CheckPublisher verifies the app identity and pinned channel for a release source.
func CheckPublisher(repo string, r identity.Release) error {
	id := repo
	if repo == "sol-mobile" {
		id = "sol"
	}
	pin, err := identity.ParseID(pinFor(repo))
	if err != nil || r.App != id || r.VerifyFrom(pin) != nil {
		return errors.New("untrusted release")
	}
	return nil
}

func selectUpdate(r identity.Release, repo, id, installed, platform string) (identity.Artifact, error) {
	if CheckPublisher(repo, r) != nil || r.App != id {
		return identity.Artifact{}, errors.New("untrusted release")
	}
	return compatibleUpdate(r, installed, platform)
}

func compatibleUpdate(r identity.Release, installed, platform string) (identity.Artifact, error) {
	old, err := versionOrder(installed)
	if err != nil {
		return identity.Artifact{}, err
	}
	next, err := versionOrder(r.Version)
	if err != nil {
		return identity.Artifact{}, err
	}
	for i := range old {
		if next[i] > old[i] {
			break
		}
		if next[i] < old[i] {
			return identity.Artifact{}, errors.New("refusing downgrade")
		}
		if i == 3 {
			return identity.Artifact{}, errors.New("up to date")
		}
	}
	kind := identity.KindSolApp
	if strings.HasPrefix(platform, "android-") {
		kind = identity.KindAPK
	}
	for _, a := range r.Artifacts {
		if a.Platform == platform && a.Kind == kind && a.Size <= channels.MaxArtifactSize && len(a.Mirrors) > 0 {
			return a, nil
		}
	}
	return identity.Artifact{}, errors.New("no compatible asset for " + platform)
}

func (d *Daemon) updateTargets() map[string]string {
	installed := map[string]string{"sol": Version}
	// The shell refreshes this private snapshot before both check and install.
	var packages map[string]struct{ Version, Cert string }
	if AndroidShell() {
		raw, err := os.ReadFile(filepath.Join(d.dir, "android-versions.json"))
		if err == nil && json.Unmarshal(raw, &packages) != nil {
			packages = nil
		}
	}
	for _, a := range d.Apps() {
		m, ok := d.Host.Manifest(a.ID)
		if !ok || a.ID == "sol" || a.ID == "sol-mobile" {
			continue
		}
		if m.Updates != nil {
			if !AndroidShell() || !a.External || m.Updates.Format != identity.KindAPK {
				continue
			}
		} else if pinFor(a.ID) == "" {
			continue
		} // historical, pinned GitHub Latest clients
		if AndroidShell() {
			binding, ok := d.Host.External(a.ID)
			pkg, found := packages[a.Package]
			if !ok || !found || a.Package == "app.sol" || (m.Updates == nil && a.Package != expectedPackage(a.ID)) || binding.Package != a.Package || binding.Cert == "" || binding.Cert != pkg.Cert {
				continue
			}
			installed[a.ID] = pkg.Version
		} else {
			installed[a.ID] = a.Version
		}
	}
	return installed
}

func (d *Daemon) lookupUpdate(ctx context.Context, src releaseSource, id, installed string) (updateRow, identity.Release, identity.Artifact) {
	row := updateRow{ID: id, Installed: installed}
	repo, platform := id, ThisPlatform
	if runtime.GOOS == "android" || os.Getenv("SOL_ANDROID_SHELL") == "1" {
		platform = "android-" + runtime.GOARCH
		if id == "sol" {
			repo = "sol-mobile"
		}
	}
	var r identity.Release
	var a identity.Artifact
	var err error
	pin := pinFor(repo)
	if m, ok := d.Host.Manifest(id); ok && m.Updates != nil {
		pin = m.Updates.Publisher
		if !AndroidShell() || m.Updates.Format != identity.KindAPK {
			row.Status = "unsupported app format"
			return row, r, a
		}
		d.chans.fold()
		key, e := identity.ParseID(pin)
		var found bool
		r, found = d.chans.latest(pin, id)
		if e != nil || !found || r.App != id || r.VerifyFrom(key) != nil {
			row.Status = "no verified offer from the selected channel"
			return row, r, a
		}
		a, err = compatibleUpdate(r, installed, platform)
	} else {
		r, err = src.Latest(ctx, repo)
		if err == nil {
			a, err = selectUpdate(r, repo, id, installed, platform)
		}
	}
	if err != nil {
		row.Status = err.Error()
		return row, r, a
	}
	if b, ok := d.chans.binding(id); ok && (b.Channel != pin || r.Seq <= b.Seq || b.Kind != a.Kind) {
		row.Status = "channel, format or sequence conflict"
		return row, r, a
	}
	digest := sha256.Sum256(r.Marshal())
	row.Available, row.Status, row.Offer = r.Version, "available", hex.EncodeToString(digest[:])
	return row, r, a
}

func (d *Daemon) checkLatest(ctx context.Context, src releaseSource) []updateRow {
	targets := d.updateTargets()
	var rows []updateRow
	var wg sync.WaitGroup
	rows = append(rows, updateRow{ID: "sol"})
	var ids []string
	for id := range targets {
		if id != "sol" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		rows = append(rows, updateRow{ID: id})
	}
	for i := range rows {
		wg.Go(func() { id := rows[i].ID; rows[i], _, _ = d.lookupUpdate(ctx, src, id, targets[id]) })
	}
	wg.Wait()
	return rows
}

func (d *Daemon) installLatest(ctx context.Context, src releaseSource, id, offer string) (any, error) {
	cs := d.chans
	cs.manualMu.Lock()
	defer cs.manualMu.Unlock()
	installed, ok := d.updateTargets()[id]
	if !ok || offer == "" {
		return nil, errors.New("no installed target or offer")
	}
	row, r, a := d.lookupUpdate(ctx, src, id, installed)
	if row.Offer != offer {
		return nil, errors.New("release changed or unavailable, check again")
	}
	if err := cs.blobs.Fetch(ctx, cs.client, a.Mirrors[0], a.Hash(), int64(a.Size)); err != nil {
		return nil, err
	}
	if d.updateTargets()[id] != installed {
		return nil, errors.New("installed version changed")
	}
	if a.Kind == identity.KindAPK {
		// Only this verified response may authorize a package handoff.
		pkg, cert := "app.sol", ""
		if id != "sol" {
			b, ok := d.Host.External(id)
			if !ok || b.Package == "" || b.Cert == "" {
				return nil, errors.New("app disconnected")
			}
			fresh, _, _ := d.lookupUpdate(ctx, src, id, installed)
			if fresh.Offer != offer {
				return nil, errors.New("offer changed")
			}
			pkg, cert = b.Package, b.Cert
		}
		receipt, _ := json.Marshal(map[string]string{"app": id, "package": pkg, "cert": cert, "hash": a.Hash(), "version": r.Version})
		if err := fsutil.WriteFileAtomic(filepath.Join(d.dir, "android-install.json"), receipt, 0600); err != nil {
			return nil, err
		}
		row.APK = a.Hash()
		row.Status = "confirm in Android"
		return row, nil
	}
	if id == "sol" {
		path, err := os.Executable()
		if err != nil {
			return nil, err
		}
		if runtime.GOOS == "linux" && strings.HasPrefix(path, "/opt/sol-network/build-") {
			return nil, errors.New("This installation is managed by systemd. An administrator must run network-install from the verified new Linux release to update Sol and its network service together")
		}
		// The desktop CLI may be updating the same executable without a daemon.
		lock, err := fsutil.LockImage(path)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		done := make(chan struct{})
		d.mu.Lock()
		d.installReply = done
		d.mu.Unlock()
		if err = replaceSol(path, cs.blobs.Path(a.Hash()), a, d.dir); err != nil {
			close(done)
			return nil, err
		}
		row.Status = "restarting"
		return restartReply{row, done}, nil
	}
	if _, err := cs.applyManual(ctx, r, a, installed); err != nil {
		return nil, err
	}
	row.Status = "installed"
	return row, nil
}

// Stage beside the executable so the final rename is atomic. Keep the former
// inode for recovery and run the new entry point outside the old session.
func replaceSol(path, blob string, a identity.Artifact, dir string) error {
	old, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.Open(blob)
	if err != nil {
		return err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sol-next-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), f)
	if err == nil {
		err = tmp.Chmod(old.Mode().Perm())
	}
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if uint64(n) != a.Size || hex.EncodeToString(h.Sum(nil)) != a.Hash() {
		return channels.ErrTampered
	}
	backup := path + ".previous"
	link := tmp.Name() + ".old"
	if err = os.Link(path, link); err != nil {
		return err
	}
	defer os.Remove(link)
	if err = os.Rename(link, backup); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "restart.log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	cmd := exec.Command(path, "restart-worker", "--dir", dir)
	cmd.Stdout, cmd.Stderr = log, log
	detachUpgrade(cmd)
	if err = cmd.Start(); err != nil {
		return errors.Join(err, os.Rename(backup, path))
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

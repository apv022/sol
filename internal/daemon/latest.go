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
var corePublisher = map[string]string{
	"sol":        "r2fqnx24uc3nfasntfv3cramdehlt5e7dl4ao5uvaeql4wdumz2q",
	"sol-mobile": "c3rwev6cf7gs3jcbmvl7tojol4u6pakwwmozxg246w5pu5v3gbvq",
}

// Compatibility only for receipts predating update declarations or Android
// clients without one. New publisher approvals never extend this list.
var legacyPublisher = map[string]string{
	"raygent":  "f4mejrgcmxktd4i4bui35wdjwrwnt566ilmsrtk73dxmtkpazyza",
	"raychat":  "bja6x4jgzws63iiuez76niakqnlhqcryyhtb5vbtxkbrw2r3k3tq",
	"solcrypt": "jomidbuxucdsuiiajcjndfat3zi5fxs6rx3yf6b76dqn62ogt5nq",
	"ares":     "xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa",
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

// androidCert is the SHA-256 of the certificate a pinned app's own APK is signed with. With it
// Sol recognises the app before it is connected, as when Ares only plays from the phone. An app
// that is connected is held to the certificate it connected with instead.
var androidCert = map[string]string{
	"ares": "a1f0d3f7f0a3946b572b34f3fbd7a5adfc14290a2c84b04f44427a7fd6b2e3e3",
}

// pinnedApp is the pinned release that Android package pkg updates from, or "". Android says
// which package an app is; the id it connects under is its own choice, and need not be the
// release's name (Ares connects as "ares-mobile").
func pinnedApp(pkg string) string {
	id := strings.TrimPrefix(pkg, "app.")
	for app, p := range androidPackage {
		if p == pkg {
			id = app
		}
	}
	if id == "sol" || id == "sol-mobile" || legacyPin(id) == "" || expectedPackage(id) != pkg {
		return ""
	}
	return id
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

const githubOrigin = "https://github.com/"

// releaseURL is where repo's current signed channel record is fetched.
func releaseURL(repo string) string {
	if drill() && strings.HasPrefix(updateBase, "https://") && strings.HasSuffix(updateBase, "/") {
		return updateBase + repo + "/sol-channel.bin"
	}
	if strings.Contains(repo, "/") {
		return githubOrigin + repo + "/releases/latest/download/sol-channel.bin"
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
	return corePublisher[repo]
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
	Publisher string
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
	if corePublisher[repo] == "" {
		return errors.New("unknown core publisher")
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

func compatibleVersion(candidate, installed string) error {
	old, err := versionOrder(installed)
	if err != nil {
		return err
	}
	next, err := versionOrder(candidate)
	if err != nil {
		return err
	}
	for i := range old {
		if next[i] > old[i] {
			break
		}
		if next[i] < old[i] {
			return errors.New("refusing downgrade")
		}
		if i == 3 {
			return errors.New("up to date")
		}
	}
	return nil
}

func compatibleUpdate(r identity.Release, installed, platform string) (identity.Artifact, error) {
	if err := compatibleVersion(r.Version, installed); err != nil {
		return identity.Artifact{}, err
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

// updateTarget is an installed app that can be offered an update. Package and Cert are the
// Android app's, as PackageManager gave them, and empty elsewhere.
type updateTarget struct{ Version, Package, Cert string }

// updateTargets returns what can be updated here, by the name of the release it updates from.
func (d *Daemon) updateTargets() map[string]updateTarget {
	if AndroidShell() {
		return d.androidTargets()
	}
	installed := map[string]updateTarget{"sol": {Version: Version}}
	for _, a := range d.Apps() {
		m, ok := d.Host.Manifest(a.ID)
		if !ok || a.ID == "sol" || a.ID == "sol-mobile" {
			continue
		}
		if _, ok := d.Host.Dir(a.ID); !ok {
			continue
		}
		if _, err := d.chans.installedSource(m); err != nil {
			continue
		}
		installed[a.ID] = updateTarget{Version: a.Version}
	}
	return installed
}

// androidTargets is updateTargets under the Android shell: separate APKs, whose version and
// signer come only from the snapshot the shell takes before both check and install.
func (d *Daemon) androidTargets() map[string]updateTarget {
	installed := map[string]updateTarget{"sol": {Version: Version, Package: "app.sol"}}
	var packages map[string]struct{ Version, Cert string }
	raw, err := os.ReadFile(filepath.Join(d.dir, "android-versions.json"))
	if err != nil || json.Unmarshal(raw, &packages) != nil {
		return installed
	}
	connected := map[string]bool{}
	for _, a := range d.Apps() {
		m, ok := d.Host.Manifest(a.ID)
		if !ok || !a.External || a.ID == "sol" || a.ID == "sol-mobile" {
			continue
		}
		connected[a.Package] = true
		id := a.ID
		if m.Updates == nil {
			id = pinnedApp(a.Package)
		} else if m.Updates.Format != identity.KindAPK {
			continue
		}
		binding, ok := d.Host.External(a.ID)
		pkg, found := packages[a.Package]
		if id == "" || !ok || !found || a.Package == "app.sol" || binding.Package != a.Package || binding.Cert == "" || binding.Cert != pkg.Cert {
			continue
		}
		if u := m.Updates; u != nil && u.Package != "" && (u.Package != a.Package || u.Cert != pkg.Cert) {
			continue
		}
		if m.Updates == nil && d.hasOwnChannel(id) {
			continue
		}
		installed[id] = updateTarget{pkg.Version, a.Package, pkg.Cert}
	}
	for id, cert := range androidCert {
		name := expectedPackage(id)
		if pkg, found := packages[name]; found && !connected[name] && pkg.Cert == cert && legacyPin(id) != "" && !d.hasOwnChannel(id) {
			installed[id] = updateTarget{pkg.Version, name, cert}
		}
	}
	return installed
}

// hasOwnChannel reports whether the app registered as id declares its own update channel. That
// id then means this app, never the pinned release of the same name.
func (d *Daemon) hasOwnChannel(id string) bool {
	m, ok := d.Host.Manifest(id)
	return ok && m.Updates != nil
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
	if id == "sol" {
		r, err = src.Latest(ctx, repo)
		if err == nil {
			a, err = selectUpdate(r, repo, id, installed, platform)
		}
	} else if !AndroidShell() {
		b, _ := d.chans.binding(id)
		result, e := d.installedOffer(ctx, src, id, InstalledUpdateRequest{Version: installed, Channel: b.Channel, Mode: "check"}, &r)
		if e != nil {
			row.Status = e.Error()
		} else if result.Status != "available" {
			row.Status = strings.TrimSpace(result.Status + " " + result.Detail)
		} else {
			row.Status = "available"
			row.Publisher = b.Channel
			row.Available = r.Version
			row.Offer = offerID(r)
			a, _ = pickArtifact(r)
		}
		return row, r, a
	} else {
		m, connected := d.Host.Manifest(id)
		repository := ""
		if connected && m.Updates != nil {
			pin = m.Updates.Publisher
			d.chans.fold()
			repository = m.Updates.Repository
			if repository != "" {
				r, err = src.Latest(ctx, repository)
			} else {
				origin, active := d.chans.followedOrigin(pin)
				b, bound := d.chans.binding(id)
				var ok bool
				r, ok = d.chans.latest(pin, id)
				if !ok || !active || (bound && (b.Revoked || b.Declaration != "" && (b.Onion != origin || b.Declaration != declaration(m)))) {
					err = errors.New("no verified offer from the selected channel")
				}
			}
		} else {
			pin = legacyPin(id)
			if pin == "" {
				row.Status = "no approved publisher"
				return row, r, a
			}
			r, err = src.Latest(ctx, id)
		}
		if err == nil {
			err = verifyAppRelease(r, id, pin)
		}
		if err == nil {
			a, err = compatibleUpdate(r, installed, platform)
		}
		if err == nil && repository != "" {
			err = repositoryAsset(repository, r.Version, a)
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
	row.Publisher = pin
	row.Available, row.Status, row.Offer = r.Version, "available", offerID(r)
	return row, r, a
}

func offerID(r identity.Release) string {
	digest := sha256.Sum256(r.Marshal())
	return hex.EncodeToString(digest[:])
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
		wg.Go(func() { id := rows[i].ID; rows[i], _, _ = d.lookupUpdate(ctx, src, id, targets[id].Version) })
	}
	wg.Wait()
	return rows
}

func (d *Daemon) installLatest(ctx context.Context, src releaseSource, id, offer string) (any, error) {
	cs := d.chans
	cs.manualMu.Lock()
	defer cs.manualMu.Unlock()
	target, ok := d.updateTargets()[id]
	installed := target.Version
	if !ok || offer == "" {
		return nil, errors.New("no installed target or offer")
	}
	row, r, a := d.lookupUpdate(ctx, src, id, installed)
	if row.Offer != offer {
		return nil, errors.New("release changed or unavailable, check again")
	}
	if id != "sol" && !AndroidShell() {
		b, _ := cs.binding(id)
		expected := r
		result, err := d.installedOffer(ctx, src, id, InstalledUpdateRequest{Version: installed, Channel: b.Channel, Mode: "apply"}, &expected)
		if err != nil {
			return nil, err
		}
		if result.Status != "updated" {
			return nil, errors.New("offer no longer available")
		}
		row.Status = "installed"
		return row, nil
	}
	if err := cs.blobs.Fetch(ctx, cs.client, a.Mirrors[0], a.Hash(), int64(a.Size)); err != nil {
		return nil, err
	}
	if d.updateTargets()[id] != target {
		return nil, errors.New("installed version changed")
	}
	if a.Kind == identity.KindAPK {
		// Only this verified response may authorize a package handoff.
		pkg, cert := "app.sol", ""
		if id != "sol" {
			if target.Package == "" || target.Cert == "" {
				return nil, errors.New("app disconnected")
			}
			fresh, _, _ := d.lookupUpdate(ctx, src, id, installed)
			if fresh.Offer != offer {
				return nil, errors.New("offer changed")
			}
			pkg, cert = target.Package, target.Cert
		}
		// Serialize the final target check and receipt with disconnect.
		cs.installMu.Lock()
		defer cs.installMu.Unlock()
		if d.updateTargets()[id] != target {
			return nil, errors.New("installed target changed")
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
	return nil, errors.New("wrong core target")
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

// Called under installMu when disconnecting an Android app. A different app
// may have staged a newer request; do not discard that user's confirmation.
func (d *Daemon) clearPendingAPK(id string) error {
	if !AndroidShell() {
		return nil
	}
	ext, ok := d.Host.External(id)
	if !ok || ext.Package == "" {
		return nil
	}
	path := filepath.Join(d.dir, "android-install.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var stage struct{ Package string }
	if json.Unmarshal(raw, &stage) == nil && stage.Package != ext.Package {
		return nil
	}
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

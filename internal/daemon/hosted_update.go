package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// Only Gitbox has a verified no-migration update path. Keep the last job
// on the host across browser disconnects. Never store a client's URL.
type hostedJob struct {
	sync.Mutex
	choice    pairedAppChoice
	requester string
	state     string
	active    bool
}

func (d *Daemon) gitOffer(p session.Peer) (*pairedAppChoice, string) {
	b, ok := d.chans.binding("git")
	m, installed := d.Host.Manifest("git")
	if !ok || !installed || !d.allowPairedUI(p, m) || b.Version != m.Version {
		return nil, "Requires installation from a trusted Gitbox channel"
	}
	check, err := d.updateInstalled(d.ctx, nil, "git", InstalledUpdateRequest{Version: b.Version, Channel: b.Channel, Mode: "check"})
	if err != nil {
		return nil, "Cannot verify release"
	}
	if check.Status != "available" {
		return nil, strings.TrimSpace(check.Status + " " + check.Detail)
	}
	r, ok := d.chans.latest(b.Channel, "git")
	if !ok || r.Version != check.Detail || r.Seq <= b.Seq || r.Seq > 1<<53-1 {
		return nil, "Refresh release"
	}
	line, _, _ := strings.Cut(r.Notes, "\n")
	if line != "Sol-No-Data-Change-From: "+b.Version {
		return nil, "Requires verified backup and reversible migration or signed no-data-change confirmation"
	}
	return &pairedAppChoice{Target: d.DeviceID(), App: "git", Update: true, From: b.Version, To: r.Version, Channel: b.Channel, Seq: r.Seq}, ""
}

func grantChoice(c pairedAppChoice) pairedAppChoice {
	return pairedAppChoice{App: c.App, Channel: c.Channel, Seq: c.Seq, Update: true}
}

func (d *Daemon) describeGit(p session.Peer, a *hostedApp) {
	j := &d.gitJob
	j.Lock()
	choice, state, active := j.choice, j.state, j.active
	j.Unlock()
	if active {
		a.Progress = state + " " + choice.To
		return
	}
	offer, reason := d.gitOffer(p)
	if offer != nil && !d.serviceAdmin(p.Device) {
		v, ok := d.pairedAppGrants.Load(identity.ID(p.Device))
		if !ok || v.(pairedAppGrant).Choice != grantChoice(*offer) || !time.Now().Before(v.(pairedAppGrant).Expires) {
			reason = "Host approval required for " + offer.To
			offer = nil
		}
	}
	if state != "" && (choice.To == a.Version || state != "Healthy" && choice.From == a.Version) {
		reason = state + " " + choice.To + " · " + reason
	}
	a.Offer, a.Progress = offer, reason
}

func (d *Daemon) queueGit(p session.Peer, c pairedAppChoice) (any, error) {
	j := &d.gitJob
	device := identity.ID(p.Device)
	j.Lock()
	defer j.Unlock()
	if d.ctx.Err() != nil {
		return nil, sol.Errorf("unavailable", "host is stopping")
	}
	installed, ok := d.Host.Manifest("git")
	if j.choice == c && j.requester == device && (j.active || j.state == "Healthy" && ok && installed.Version == c.To) {
		return map[string]string{"status": j.state}, nil
	}
	if j.active {
		return nil, sol.Errorf("conflict", "update in progress")
	}
	offer, _ := d.gitOffer(p)
	if offer == nil || *offer != c {
		return nil, sol.Errorf("conflict", "refresh the verified Gitbox release")
	}
	admin := d.serviceAdmin(p.Device)
	if !admin && !d.usePairedAppGrant(device, grantChoice(c), time.Now()) {
		return nil, sol.Errorf("forbidden", "approve this exact release on the host")
	}
	j.choice, j.requester, j.active, j.state = c, device, true, "Queued"
	d.wg.Go(func() { d.runGitUpdate(p, c, admin) })
	return map[string]string{"status": "Queued"}, nil
}

func (d *Daemon) gitProgress(state string, active bool) {
	j := &d.gitJob
	j.Lock()
	j.state, j.active = state, active
	j.Unlock()
	go d.notifyPairedApps()
}

var errRestored = errors.New("restored healthy release")
var errRecovery = errors.New("manual recovery required")

func (d *Daemon) runGitUpdate(p session.Peer, c pairedAppChoice, admin bool) {
	d.gitProgress("Downloading", true)
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Minute)
	defer cancel()
	b, _ := d.chans.binding("git")
	m, _ := d.Host.Manifest("git")
	r, _ := d.chans.latest(c.Channel, "git")
	art, ok := pickArtifact(r)
	guard := func(next *sol.Manifest) error {
		cur, _ := d.Host.Manifest("git")
		offer, _ := d.gitOffer(p)
		if ctx.Err() != nil || offer == nil || *offer != c || cur != m || m == nil || admin && !d.serviceAdmin(p.Device) {
			return errors.New("approval or release changed")
		}
		if next != nil {
			if next.Exec != m.Exec || next.UI != m.UI || next.PairedUI != m.PairedUI || !slices.Equal(next.Scopes, m.Scopes) || !slices.Equal(next.Reads, m.Reads) || !slices.Equal(next.Folders, m.Folders) || !slices.Equal(next.RunsOn, m.RunsOn) {
				return errors.New("review permissions locally")
			}
			d.gitProgress("Restarting", true)
		}
		return nil
	}
	result := "Failed · refresh and retry"
	key, keyErr := identity.ParseID(c.Channel)
	if keyErr == nil && ok && r.App == "git" && r.Seq == c.Seq && r.Version == c.To && r.VerifyFrom(key) == nil && guard(nil) == nil {
		_, err := d.chans.applyChecked(ctx, r, art, &b, "", false, PolicyOff, guard, d.installHealthyGit)
		switch err {
		case nil:
			result = "Healthy"
		case errRestored:
			result = "Failed · restored " + c.From + " · retry"
		case errRecovery:
			result = "Failed · check host recovery before retrying"
		}
	}
	d.gitProgress(result, false)
}

func (d *Daemon) healthyGit(v string) bool {
	ctx, cancel := context.WithTimeout(d.ctx, 8*time.Second)
	defer cancel()
	for {
		if d.API.HealthyUI(ctx, "git", v) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// Called inside installMu after the normal channel verifier and final guard.
// Snapshot executable files only. Migration-bearing releases are ineligible.
func (d *Daemon) installHealthyGit(root string, old appBinding, r identity.Release) error {
	dir, ok := d.Host.Dir("git")
	if !ok || !d.healthyGit(old.Version) {
		return errors.New("current UI unavailable")
	}
	base := filepath.Join(d.chans.dir, "prev")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	snap, err := os.MkdirTemp(base, "git-backup-")
	if err != nil {
		return err
	}
	if err = copyDir(dir, snap); err != nil {
		os.RemoveAll(snap)
		return err
	}
	restore := func(path string) error {
		if _, err := d.Host.Install(path); err != nil || !d.healthyGit(old.Version) || d.chans.putBinding(old) != nil {
			return errRecovery
		}
		if path == snap {
			_ = os.RemoveAll(snap)
		}
		return errRestored
	}
	if _, err = d.Host.Install(root); err != nil || !d.healthyGit(r.Version) {
		return restore(snap)
	}
	dst := filepath.Join(base, "git")
	if os.RemoveAll(dst) != nil || os.Rename(snap, dst) != nil {
		return restore(snap)
	}
	next := old
	next.PrevVersion, next.Version, next.Seq = old.Version, r.Version, r.Seq
	if d.chans.putBinding(next) != nil {
		return restore(dst)
	}
	return nil
}

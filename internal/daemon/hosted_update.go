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

// One job per installed app. The host owns execution across disconnects.
// The channel install lock still serializes on-disk replacements.
type hostedJobs struct {
	sync.Mutex
	byApp map[string]hostedJob
	// Only a local host check populates this cache. Directory reads never
	// cause outbound GitHub requests. Recheck the exact record on apply.
	verified sync.Map // app ID -> repositoryOffer

}

type hostedJob struct {
	choice    pairedAppChoice
	requester string
	state     string
	active    bool
}

type repositoryOffer struct {
	binding appBinding
	release identity.Release
}

func (o repositoryOffer) Latest(_ context.Context, repository string) (identity.Release, error) {
	if repository != o.binding.Repository {
		return identity.Release{}, errors.New("repository changed")
	}
	return o.release, nil
}

func (d *Daemon) hostedOffer(p session.Peer, id string) (*pairedAppChoice, string) {
	b, ok := d.chans.binding(id)
	m, installed := d.Host.Manifest(id)
	if !installed || !d.allowPairedUI(p, m) || !ok || b.App != id || b.Version != m.Version {
		return nil, "Requires installation from a trusted app channel"
	}
	var src releaseSource
	var r identity.Release
	if b.Repository != "" {
		v, found := d.hostedJobs.verified.Load(id)
		if !found || v.(repositoryOffer).binding != b || !d.serviceAdmin(p.Device) {
			return nil, "Check for updates on the host"
		}
		src = v.(repositoryOffer)
	}
	check, err := d.installedOffer(d.ctx, src, id, InstalledUpdateRequest{Version: b.Version, Channel: b.Channel, Mode: "check"}, &r)
	if err != nil {
		return nil, "Cannot verify release"
	}
	if check.Status != "available" {
		return nil, strings.TrimSpace(check.Status + " " + check.Detail)
	}
	if r.Version != check.Detail || r.Seq <= b.Seq || r.Seq > 1<<53-1 {
		return nil, "Refresh release"
	}
	line, _, _ := strings.Cut(r.Notes, "\n")
	if line != "Sol-No-Data-Change-From: "+b.Version {
		return nil, "Requires verified backup and reversible migration or signed no-data-change confirmation"
	}
	digest := ""
	if b.Repository != "" {
		digest = offerID(r)
	}
	return &pairedAppChoice{Digest: digest, Target: d.DeviceID(), App: id, Update: true, From: b.Version, To: r.Version, Channel: b.Channel, Seq: r.Seq}, ""
}

func grantChoice(c pairedAppChoice) pairedAppChoice {
	return pairedAppChoice{App: c.App, Channel: c.Channel, Seq: c.Seq, Update: true}
}

func (d *Daemon) describeHostedUpdate(p session.Peer, a *hostedApp) {
	d.hostedJobs.Lock()
	j := d.hostedJobs.byApp[a.ID]
	d.hostedJobs.Unlock()
	choice, state, active := j.choice, j.state, j.active
	if active {
		a.Progress = state + " " + choice.To
		return
	}
	offer, reason := d.hostedOffer(p, a.ID)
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

func (d *Daemon) queueHostedUpdate(p session.Peer, c pairedAppChoice) (any, error) {
	if !sol.ValidAppID(c.App) || c.App == "sol" || !c.Update || c.Preview || c.Status || c.Target != d.DeviceID() || c.From == "" || c.To == "" || c.Seq == 0 || c.Channel == "" {
		return nil, sol.Errorf("bad_request", "choose an exact hosted app update")
	}
	jobs := &d.hostedJobs
	device := identity.ID(p.Device)
	jobs.Lock()
	defer jobs.Unlock()
	j := jobs.byApp[c.App]
	if d.ctx.Err() != nil {
		return nil, sol.Errorf("unavailable", "host is stopping")
	}
	installed, ok := d.Host.Manifest(c.App)
	if !ok || !d.allowPairedUI(p, installed) {
		return nil, sol.Errorf("forbidden", "hosted app not available")
	}
	if j.choice == c && j.requester == device && (j.active || j.state == "Healthy" && installed.Version == c.To) {
		return map[string]string{"status": j.state}, nil
	}
	if j.active {
		return nil, sol.Errorf("conflict", "update in progress")
	}
	offer, _ := d.hostedOffer(p, c.App)
	if offer == nil || *offer != c {
		return nil, sol.Errorf("conflict", "refresh the verified app release")
	}
	admin := d.serviceAdmin(p.Device)
	if !admin && !d.usePairedAppGrant(device, grantChoice(c), time.Now()) {
		return nil, sol.Errorf("forbidden", "approve this exact release on the host")
	}
	if jobs.byApp == nil {
		jobs.byApp = make(map[string]hostedJob)
	}
	jobs.byApp[c.App] = hostedJob{choice: c, requester: device, active: true, state: "Queued"}
	d.wg.Go(func() { d.runHostedUpdate(p, c, admin) })
	return map[string]string{"status": "Queued"}, nil
}

func (d *Daemon) hostedProgress(id, state string, active bool) {
	jobs := &d.hostedJobs
	jobs.Lock()
	job := jobs.byApp[id]
	job.state, job.active = state, active
	jobs.byApp[id] = job
	jobs.Unlock()
	go d.notifyPairedApps()
}

var errRestored = errors.New("restored healthy release")
var errRecovery = errors.New("manual recovery required")

func (d *Daemon) runHostedUpdate(p session.Peer, c pairedAppChoice, admin bool) {
	d.hostedProgress(c.App, "Downloading", true)
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Minute)
	defer cancel()
	b, _ := d.chans.binding(c.App)
	m, _ := d.Host.Manifest(c.App)
	var r identity.Release
	if b.Repository != "" {
		fresh, err := (githubLatest{d.chans.client}).Latest(ctx, b.Repository)
		if err != nil || offerID(fresh) != c.Digest {
			d.hostedProgress(c.App, "Release changed or unavailable · check on host", false)
			return
		}
		r = fresh
	} else {
		r, _ = d.chans.latest(c.Channel, c.App)
	}
	art, ok := pickArtifact(r)
	guard := func(next *sol.Manifest) error {
		cur, _ := d.Host.Manifest(c.App)
		offer, _ := d.hostedOffer(p, c.App)
		if ctx.Err() != nil || offer == nil || *offer != c || cur != m || m == nil || admin && !d.serviceAdmin(p.Device) {
			return errors.New("approval or release changed")
		}
		if next != nil {
			if !slices.Equal(next.Android, m.Android) || next.Exec != m.Exec || next.UI != m.UI || next.PairedUI != m.PairedUI || !slices.Equal(next.Scopes, m.Scopes) || !slices.Equal(next.Reads, m.Reads) || !slices.Equal(next.Folders, m.Folders) || !slices.Equal(next.RunsOn, m.RunsOn) {
				return errors.New("review permissions locally")
			}
			d.hostedProgress(c.App, "Restarting", true)
		}
		return nil
	}
	result := "Failed · refresh and retry"
	key, keyErr := identity.ParseID(c.Channel)
	if keyErr == nil && ok && r.App == c.App && r.Seq == c.Seq && r.Version == c.To && r.VerifyFrom(key) == nil && guard(nil) == nil {
		_, err := d.chans.applyChecked(ctx, r, art, &b, b.Repository, false, PolicyOff, guard, d.installHealthyApp)
		switch err {
		case nil:
			result = "Healthy"
		case errRestored:
			result = "Failed · restored " + c.From + " · retry"
		case errRecovery:
			result = "Failed · check host recovery before retrying"
		}
	}
	d.hostedProgress(c.App, result, false)
}

func (d *Daemon) healthyHostedUI(id, v string) bool {
	ctx, cancel := context.WithTimeout(d.ctx, 8*time.Second)
	defer cancel()
	for {
		if d.API.HealthyUI(ctx, id, v) {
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
func (d *Daemon) installHealthyApp(root string, old appBinding, r identity.Release) error {
	dir, ok := d.Host.Dir(r.App)
	if !ok || !d.healthyHostedUI(r.App, old.Version) {
		return errors.New("current UI unavailable")
	}
	base := filepath.Join(d.chans.dir, "prev")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	snap, err := os.MkdirTemp(base, r.App+"-backup-")
	if err != nil {
		return err
	}
	if err = copyDir(dir, snap); err != nil {
		os.RemoveAll(snap)
		return err
	}
	restore := func(path string) error {
		if _, err := d.Host.Install(path); err != nil || !d.healthyHostedUI(r.App, old.Version) || (old.Seq != 0 && d.chans.putBinding(old) != nil) {
			return errRecovery
		}
		if path == snap {
			_ = os.RemoveAll(snap)
		}
		return errRestored
	}
	if _, err = d.Host.Install(root); err != nil || !d.healthyHostedUI(r.App, r.Version) {
		return restore(snap)
	}
	dst := filepath.Join(base, r.App)
	if os.RemoveAll(dst) != nil || os.Rename(snap, dst) != nil {
		return restore(snap)
	}
	next := old
	if installed, ok := d.Host.Manifest(r.App); ok {
		next.Declaration = declaration(installed)
	}

	next.PrevVersion, next.Version, next.Seq = old.Version, r.Version, r.Seq
	if d.chans.putBinding(next) != nil {
		return restore(dst)
	}
	return nil
}

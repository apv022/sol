package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
)

// InstalledUpdateRequest identifies a local installation, never a desired
// publisher, remote host, download URL or new installation.
type InstalledUpdateRequest struct{ Version, Channel, Mode string }

// InstalledUpdateResult distinguishes deferred work from successful checks.
type InstalledUpdateResult struct{ Status, Detail string }

func skipInstalled(reason string) (InstalledUpdateResult, error) {
	return InstalledUpdateResult{"skipped", reason}, nil
}

func (d *Daemon) updateInstalled(ctx context.Context, src releaseSource, id string, req InstalledUpdateRequest) (InstalledUpdateResult, error) {
	return d.installedOffer(ctx, src, id, req, nil)
}

// Settings previews and applies the same signed release as the local CLI.
func (d *Daemon) installedOffer(ctx context.Context, src releaseSource, id string, req InstalledUpdateRequest, offer *identity.Release) (InstalledUpdateResult, error) {
	var none InstalledUpdateResult
	if id == "" || id == "sol" || id == "sol-mobile" || req.Mode != "check" && req.Mode != "apply" {
		return none, errors.New("expected an installed app and explicit check or apply")
	}
	m, ok := d.Host.Manifest(id)
	if !ok || m.Version != req.Version {
		return none, errors.New("installation changed or removed")
	}
	if strings.HasPrefix(m.Exec, "builtin:") {
		return skipInstalled("built-in, updates with Sol")
	}
	dir, ok := d.Host.Dir(id)
	if !ok || AndroidShell() {
		return skipInstalled("external or development app, use its own installer")
	}
	if id == "raytube" || id == "raytube-studio" {
		if _, err := os.Lstat(filepath.Join(dir, "studio-config.json")); id == "raytube-studio" || !os.IsNotExist(err) {
			return skipInstalled("managed RayTube Studio, preserve its data path and device allowlist")
		}
	}
	cs := d.chans
	cs.fold()
	b, err := cs.installedSource(m)
	if err != nil {
		return skipInstalled(err.Error())
	}
	if req.Channel != b.Channel {
		return none, errors.New("installation or publisher changed")
	}
	if _, err := cliupdate.Compare(m.Version, m.Version); err != nil {
		return skipInstalled("local or nonstable version, use the original installer")
	}
	var r identity.Release
	if b.Repository == "" {
		r, ok = cs.latest(b.Channel, id)
		if !ok {
			return skipInstalled("no trusted offer from pinned channel")
		}
	} else {
		if src == nil {
			return skipInstalled("requires local update from approved repository")
		}
		r, err = src.Latest(ctx, b.Repository)
		if err != nil {
			return none, err
		}
	}
	if err := verifyAppRelease(r, id, b.Channel); err != nil {
		return none, err
	}
	if offer != nil {
		if req.Mode == "apply" && offerID(*offer) != offerID(r) {
			return none, errors.New("release changed, check again")
		}
		*offer = r
	}
	cmp, err := cliupdate.Compare(r.Version, m.Version)
	if err != nil {
		return skipInstalled("no stable offer")
	}
	if cmp < 0 {
		return skipInstalled("older offer refused")
	}
	if cmp == 0 {
		return InstalledUpdateResult{"up to date", ""}, nil
	}
	if r.Seq <= b.Seq {
		return skipInstalled("release held by installed sequence or rollback")
	}
	art, ok := pickArtifact(r)
	if !ok || art.Size > channels.MaxArtifactSize || (b.Repository != "" && repositoryAsset(b.Repository, r.Version, art) != nil) {
		return skipInstalled("no compatible platform offer")
	}
	if req.Mode == "check" {
		if _, live := src.(githubLatest); live && b.Repository != "" && declaresPairedUI(m) {
			prior, existed := d.hostedJobs.verified.Swap(id, repositoryOffer{b, r})
			if !existed || offerID(prior.(repositoryOffer).release) != offerID(r) {
				go d.notifyPairedApps()
			}
		}
		return InstalledUpdateResult{"available", r.Version}, nil
	}

	guard := func(candidate *sol.Manifest) error {
		if candidate != nil && (!slices.Equal(m.Android, candidate.Android) || !slices.Equal(m.Scopes, candidate.Scopes) || !slices.Equal(m.Reads, candidate.Reads) || !slices.Equal(m.Folders, candidate.Folders)) {
			return errors.New("permissions changed, review this app separately")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if id == "raytube" {
			if _, err := os.Lstat(filepath.Join(dir, "studio-config.json")); !os.IsNotExist(err) {
				return errors.New("managed RayTube settings require its installer")
			}
		}
		cur, ok := d.Host.Manifest(id)
		if !ok || cur != m {
			return errors.New("installation changed or removed")
		}
		now, err := cs.installedSource(m)
		if err != nil || now != b {
			return errors.New("publisher or installed release changed")
		}
		if b.Repository == "" {
			latest, ok := cs.latest(b.Channel, id)
			if !ok || offerID(latest) != offerID(r) {
				return errors.New("channel offer changed")
			}
		}
		return nil
	}
	prior := b
	// The signed, exact-version compatibility marker permits a binary-only
	// rollback. Never infer data compatibility from a successful start.
	var install func(string, appBinding, identity.Release) error
	line, _, _ := strings.Cut(r.Notes, "\n")
	if m.UI != "" && line == "Sol-No-Data-Change-From: "+b.Version {
		install = d.installHealthyApp
	}
	if _, err := cs.applyChecked(ctx, r, art, &prior, b.Repository, false, PolicyOff, guard, install); err != nil {
		return none, err
	}
	return InstalledUpdateResult{"updated", r.Version}, nil
}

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
	var none InstalledUpdateResult
	if id == "" || id == "sol" || req.Mode != "check" && req.Mode != "apply" {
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
	b, bound := cs.binding(id)
	if m.Updates != nil && (!bound || bundleSource(m, b.Channel) != nil) {
		return skipInstalled("install from the declared signed channel")
	}
	if b.Channel != req.Channel || bound && (b.Version != m.Version || b.Kind != identity.KindSolApp) {
		return none, errors.New("installation or publisher changed")
	}
	if _, err := cliupdate.Compare(m.Version, m.Version); err != nil {
		return skipInstalled("local or nonstable version, use the original installer")
	}
	var r identity.Release
	// A followed publisher takes precedence. A manual Settings update also
	// records its pin, without creating a follow. Never switch to another key.
	cs.mu.Lock()
	f := cs.follows[b.Channel]
	followed := f != nil && f.followed
	cs.mu.Unlock()
	if bound && f != nil && !followed {
		return skipInstalled("no trusted offer, pinned channel no longer followed")
	}
	if followed {
		r, ok = cs.latest(b.Channel, id)
		if !ok {
			return skipInstalled("no trusted offer from pinned channel")
		}
		key, err := identity.ParseID(b.Channel)
		if err != nil || r.App != id || r.VerifyFrom(key) != nil {
			return none, errors.New("invalid signed channel offer")
		}
	} else {
		// Only the local updater may use its existing embedded publisher
		// catalog. Hosted updates require a followed, bound Sol channel.
		if src == nil || m.Updates != nil {
			return skipInstalled("no trusted offer from a followed channel")
		}
		if _, supported := d.updateTargets()[id]; !supported || pinFor(id) == "" {
			return skipInstalled("no trusted offer, use a signed channel or the original installer")
		}
		if bound && b.Channel != pinFor(id) {
			return skipInstalled("no trusted offer for pinned publisher")
		}
		var err error
		r, err = src.Latest(ctx, id)
		if err != nil {
			return none, err
		}
		if err = CheckPublisher(id, r); err != nil {
			return none, err
		}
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
	if bound && r.Seq <= b.Seq {
		return skipInstalled("release held by installed sequence or rollback")
	}
	art, ok := pickArtifact(r)
	if !ok || art.Size > channels.MaxArtifactSize || (!followed && len(art.Mirrors) == 0) {
		return skipInstalled("no compatible platform offer")
	}
	if req.Mode == "check" {
		return InstalledUpdateResult{"available", r.Version}, nil
	}

	guard := func(candidate *sol.Manifest) error {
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
		now, exists := cs.binding(id)
		if exists != bound || now != b {
			return errors.New("publisher or installed release changed")
		}
		if followed {
			latest, ok := cs.latest(b.Channel, id)
			if !ok || latest.Seq != r.Seq {
				return errors.New("channel offer changed")
			}
		}
		if candidate != nil && (!slices.Equal(m.Android, candidate.Android) || !slices.Equal(m.Scopes, candidate.Scopes) || !slices.Equal(m.Reads, candidate.Reads) || !slices.Equal(m.Folders, candidate.Folders)) {
			return errors.New("permissions changed, review this app separately")
		}
		return nil
	}
	var prev *appBinding
	manual := m.Version
	if bound {
		prior := b
		prev = &prior
		manual = ""
	}
	if _, err := cs.applyChecked(ctx, r, art, prev, manual, false, PolicyOff, guard, nil); err != nil {
		return none, err
	}
	return InstalledUpdateResult{"updated", r.Version}, nil
}

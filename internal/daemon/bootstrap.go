package daemon

import (
	"context"
	"errors"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
)

// Bootstrap is a local owner's independent trust decision. Never take a URL,
// command or new signing key from an unverified release record.
type Bootstrap struct{ Repository, Publisher, SHA256 string }

func (cs *chanState) bootstrap(ctx context.Context, id string, req Bootstrap) (any, error) {
	if AndroidShell() || !sol.ValidAppID(id) || id == "sol" || id == "sol-mobile" {
		return nil, errors.New("expected a new desktop app")
	}
	source := sol.UpdateSource{Method: "github-channel", Format: identity.KindSolApp, Publisher: req.Publisher, Repository: req.Repository}
	if err := source.ValidateDesktop(); err != nil {
		return nil, err
	}
	if req.SHA256 != "" && !channels.ValidHash(req.SHA256) {
		return nil, errors.New("expected lowercase SHA-256 of the selected artifact")
	}
	guard := func(m *sol.Manifest) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := cs.d.Host.Manifest(id); ok {
			return errors.New("app already installed, use sol update --app")
		}
		if _, bound := cs.binding(id); bound {
			return errors.New("existing app binding")
		}
		if m != nil && (m.Updates == nil || *m.Updates != source) {
			return errors.New("bundle must declare the exact approved repository and publisher")
		}
		cs.fold()
		cs.mu.Lock()
		f := cs.follows[req.Publisher]
		revoked := f != nil && !f.followed
		cs.mu.Unlock()
		if revoked {
			return errors.New("publisher revoked")
		}
		return nil
	}
	if err := guard(nil); err != nil {
		return nil, err
	}
	r, err := (githubLatest{cs.client}).Latest(ctx, req.Repository)
	if err != nil {
		return nil, err
	}
	if err = verifyAppRelease(r, id, req.Publisher); err != nil {
		return nil, err
	}
	if _, err = cliupdate.Compare(r.Version, r.Version); err != nil {
		return nil, errors.New("expected a stable app release")
	}
	art, ok := pickArtifact(r)
	if !ok || art.Size > channels.MaxArtifactSize {
		return nil, noBuild(r)
	}
	if req.SHA256 != "" && req.SHA256 != art.Hash() {
		return nil, errors.New("unexpected release digest")
	}
	return cs.applyChecked(ctx, r, art, nil, req.Repository, false, PolicyOff, guard, nil)
}

package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// Adoption names a direct install and an independently verified publisher.
// Empty Offer requests a preview. Applying must echo the exact release digest
// and explicitly confirm whether access from paired devices is intended.
type Adoption struct {
	From, Publisher, Offer, Access string
}

func (cs *chanState) adopt(ctx context.Context, id string, req Adoption) (any, error) {
	cs.fold()
	old, ok := cs.d.Host.Manifest(id)
	_, local := cs.d.Host.Dir(id)
	_, bound := cs.binding(id)
	if !ok || !local || bound || AndroidShell() || !sol.ValidAppID(id) || id == "sol" || id == "sol-mobile" || old.Version != req.From || old.Updates != nil || old.UI == "" || strings.HasPrefix(old.Exec, "builtin:") {
		return nil, errors.New("expected a direct, unbound desktop UI installation at the specified version")
	}
	if pin := legacyPin(id); pin != "" && pin != req.Publisher {
		return nil, errors.New("legacy publisher mismatch")
	}
	r, ok := cs.latest(req.Publisher, id)
	origin, active := cs.followedOrigin(req.Publisher)
	if !ok || !active || verifyAppRelease(r, id, req.Publisher) != nil || compatibleVersion(r.Version, old.Version) != nil {
		return nil, errors.New("expected a newer release from the followed publisher")
	}
	art, ok := pickArtifact(r)
	line, _, _ := strings.Cut(r.Notes, "\n")
	if !ok || line != "Sol-No-Data-Change-From: "+old.Version {
		return nil, errors.New("requires a compatible release signed for rollback without data changes")
	}
	preview := req.Offer == ""
	if preview && req.Access != "" || !preview && req.Offer != offerID(r) {
		return nil, errors.New("preview this exact release first")
	}
	prior := appBinding{App: id, Version: old.Version, Channel: req.Publisher, Onion: origin, Kind: identity.KindSolApp, Policy: PolicyOff}
	check := func(m *sol.Manifest) error {
		current, ok := cs.d.Host.Manifest(id)
		_, bound := cs.binding(id)
		now, active := cs.followedOrigin(req.Publisher)
		if !ok || current != old || bound || !active || now != origin || ctx.Err() != nil {
			return errors.New("installation or publisher changed")
		}
		if m == nil {
			return nil
		}
		if m.Updates == nil || m.Updates.Method != "sol-channel" || m.Exec != old.Exec || m.UI != old.UI || !slices.Equal(m.Scopes, old.Scopes) || !slices.Equal(m.Android, old.Android) || !slices.Equal(m.Folders, old.Folders) || !slices.Equal(m.Reads, old.Reads) || !slices.Equal(m.RunsOn, old.RunsOn) {
			return errors.New("adoption requires declared channel, unchanged permissions, executable and landing path")
		}
		access := "local"
		if declaresPairedUI(m) {
			access = "paired-ui"
		}
		if !preview && req.Access != access {
			return errors.New("explicitly confirm the reviewed UI access")
		}
		return nil
	}
	result, err := cs.applyReviewed(ctx, r, art, &prior, "", preview, PolicyOff, check, cs.d.installHealthyApp, old)
	if err != nil {
		return nil, err
	}
	if preview {
		out := result.(map[string]any)
		out["offer"] = offerID(r)
		out["from"] = old.Version
		out["previous_paired_ui"] = old.PairedUI
		return out, nil
	}
	return map[string]any{"id": id, "version": r.Version, "publisher": req.Publisher, "policy": PolicyOff}, nil
}

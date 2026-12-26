package daemon

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

func legacyPin(id string) string {
	if legacyPublisher[id] == "" {
		return ""
	}
	if drill() {
		if p := pinFor(id); p != "" {
			return p
		}
	}
	return legacyPublisher[id]
}

func verifyAppRelease(r identity.Release, id, publisher string) error {
	key, e := identity.ParseID(publisher)
	if id == "sol" || id == "sol-mobile" || e != nil || r.App != id || r.VerifyFrom(key) != nil {
		return errors.New("untrusted app release")
	}
	return nil
}

// A signed mirror is a delivery address, never a new source. GitHub's
// release endpoint redirects to its dedicated asset CDN.
func mirrorRedirect(r *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 5 || r.URL.Scheme != "https" || r.URL.User != nil {
		return errors.New("unsafe release redirect")
	}
	old := via[0].URL
	if old.Host == "github.com" {
		if r.URL.Host == "release-assets.githubusercontent.com" {
			return nil
		}
		prefix, _, ok := strings.Cut(old.Path, "/releases/")
		if !ok || r.URL.Host != old.Host || !strings.HasPrefix(r.URL.Path, prefix+"/releases/download/") || strings.Contains(r.URL.Path, "..") || r.URL.RawPath != "" {
			return errors.New("release redirect changed repository")
		}
	} else if r.URL.Host != old.Host {
		return errors.New("release redirect changed origin")
	}
	return nil
}

func repositoryAsset(repo, version string, a identity.Artifact) error {
	if len(a.Mirrors) == 1 {
		u, e := url.Parse(a.Mirrors[0])
		if e == nil && u.RawPath == "" && u.RawQuery == "" && u.Fragment == "" && u.User == nil {
			prefix := githubOrigin + repo + "/releases/download/v" + version + "/"
			if file, ok := strings.CutPrefix(a.Mirrors[0], prefix); ok && file != "" && !strings.ContainsAny(file, "/%\\?#") && file != "." && file != ".." {
				return nil
			}
		}
	}
	return errors.New("artifact outside approved release origin")
}

func declaration(m *sol.Manifest) string {
	if m.Updates == nil {
		return "none"
	}
	u := m.Updates
	value := u.Method + ":" + u.Format + ":" + u.Publisher + ":" + u.Repository
	if u.Package != "" {
		value += ":" + u.Package + ":" + u.Cert
	}
	return value
}

func (cs *chanState) followedOrigin(pin string) (string, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	f := cs.follows[pin]
	if f == nil || !f.followed {
		return "", false
	}
	return f.onion, true
}

// Upgrade old receipts once, before the channel loop starts. The old
// issuer is mandatory. Follow history (including revocation) wins over
// the compatibility catalog. Unknown or ambiguous receipts stay inert.
func (cs *chanState) migrateSources() {
	cs.fold()
	cs.installMu.Lock()
	defer cs.installMu.Unlock()
	cs.mu.Lock()
	var pending []appBinding
	for _, b := range cs.apps {
		if b.Declaration == "" && b.Kind == identity.KindSolApp && b.Seq > 0 {
			pending = append(pending, *b)
		}
	}
	cs.mu.Unlock()
	for _, b := range pending {
		m, ok := cs.d.Host.Manifest(b.App)
		if !ok || m.Version != b.Version || b.Channel == "" || b.Repository != "" || bundleSource(m, b.Channel) != nil {
			continue
		}
		cs.mu.Lock()
		f := cs.follows[b.Channel]
		if f != nil {
			b.Onion = f.onion
		}
		cs.mu.Unlock()
		if f == nil {
			if m.Updates != nil || legacyPin(b.App) != b.Channel {
				continue
			}
			b.Repository = "apv022/" + b.App
			b.Policy = PolicyOff
		}
		b.Declaration = declaration(m)
		if err := cs.putBinding(b); err != nil {
			cs.d.log.Warn("could not migrate update source", "app", b.App, "err", err)
		}
	}
}

func (cs *chanState) installedSource(m *sol.Manifest) (appBinding, error) {
	b, ok := cs.binding(m.ID)
	bad := errors.New("no trusted offer, use a signed channel or the original installer")
	if !ok || b.App != m.ID || b.Version != m.Version || b.Kind != identity.KindSolApp || b.Revoked || m.ID == "sol" || m.ID == "sol-mobile" {
		return b, bad
	}
	if b.Declaration != declaration(m) {
		return b, errors.New("installed update declaration changed")
	}
	onion, followed := cs.followedOrigin(b.Channel)
	if b.Repository != "" {
		if !matchesRepository(m, b.Repository, b.Channel) {
			return b, bad
		}
		cs.mu.Lock()
		f := cs.follows[b.Channel]
		revoked := f != nil && !f.followed
		cs.mu.Unlock()
		if revoked {
			return b, bad
		}
	} else if !followed || bundleSource(m, b.Channel) != nil || b.Onion != onion {
		return b, bad
	}
	return b, nil
}

func matchesRepository(m *sol.Manifest, repo, pin string) bool {
	if pin == "" || repo == "" {
		return false
	}
	if u := m.Updates; u != nil {
		return u.Method == "github-channel" && u.Format == identity.KindSolApp && u.Repository == repo && u.Publisher == pin
	}
	return repo == "apv022/"+m.ID && pin == legacyPin(m.ID)
}

// Explicit local CLI consent, never callable by a paired client or app.
type SourceApproval struct {
	Version, Repository, Publisher string
	Revoke                         bool
}

func (cs *chanState) approveSource(id string, a SourceApproval) error {
	cs.installMu.Lock()
	defer cs.installMu.Unlock()
	m, ok := cs.d.Host.Manifest(id)
	_, local := cs.d.Host.Dir(id)
	if !ok || !local || AndroidShell() || id == "sol" || id == "sol-mobile" || m.Version != a.Version {
		return errors.New("expected exact installed desktop app")
	}
	b, bound := cs.binding(id)
	if a.Revoke {
		if !bound {
			return errors.New("no update source")
		}
		b.Revoked = true
		b.Policy = PolicyOff
		return cs.putBinding(b)
	}
	if a.Repository == "sol-channel" {
		onion, active := cs.followedOrigin(a.Publisher)
		if !bound || !active || b.Repository != "" || b.Onion != onion || b.Version != a.Version || b.Channel != a.Publisher || b.Kind != identity.KindSolApp || b.Declaration != declaration(m) || bundleSource(m, b.Channel) != nil {
			return errors.New("expected the original followed channel")
		}
		b.Revoked = false
		return cs.putBinding(b)
	}
	if !matchesRepository(m, a.Repository, a.Publisher) {
		return errors.New("source must match declared repository and publisher or original legacy pin")
	}
	if bound && (b.Channel != a.Publisher || b.Version != a.Version || b.Repository != a.Repository || b.Declaration != declaration(m)) {
		return errors.New("remove and reinstall before changing source")
	}
	if !bound {
		b = appBinding{App: id, Version: m.Version, Kind: identity.KindSolApp, Channel: a.Publisher, Repository: a.Repository, Declaration: declaration(m), Policy: PolicyOff}
	}
	b.Revoked = false
	return cs.putBinding(b)
}

func (cs *chanState) channelActive(b appBinding) bool {
	if b.Revoked || b.Repository != "" {
		return false
	}
	m, ok := cs.d.Host.Manifest(b.App)
	if !ok {
		return false
	}
	if b.Kind == identity.KindAPK {
		origin, active := cs.followedOrigin(b.Channel)
		return active && (b.Declaration == "" || b.Declaration == declaration(m) && b.Onion == origin) &&
			(m.Updates == nil || m.Updates.Method == "sol-channel" && m.Updates.Publisher == b.Channel)
	}
	actual, err := cs.installedSource(m)
	return err == nil && actual == b
}

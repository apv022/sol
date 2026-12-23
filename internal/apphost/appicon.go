package apphost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/jpeg" // app icons may be JPEG
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/apv022/sol/internal/appapi"
)

// An app's own icon, for the sidebars and the grid (design/UI.md "App icons"). It is the image
// file app.json names, or else the icon the app's own page declares (<link rel="icon">), which
// most web apps have even when their manifest names none. Bundled apps have neither here: the
// kit draws their glyph.

const (
	// maxIconBytes bounds an icon: a launcher PNG is well under this.
	maxIconBytes = 512 << 10
	// iconRetry is how long a failed look at an app's page is remembered, so that a page
	// drawn often does not ask an app without an icon each time.
	iconRetry = time.Minute
	// iconTimeout bounds asking an app for its page and icon, and iconStart how long of that an
	// app that is only just starting is waited for.
	iconTimeout = 8 * time.Second
	iconStart   = 3 * time.Second
)

// IconPath is the path under which an app origin serves other apps' icons (AppIcon).
const IconPath = "/_sol/app-icons/"

// ErrNoIcon means the app answered and has no icon to show.
var ErrNoIcon = errors.New("the app has no icon")

// IconImage is an app's icon as an image a browser can show.
type IconImage struct {
	Type string `json:"type"` // image/svg+xml, image/png, image/jpeg or image/webp
	Body []byte `json:"body"`
}

type cachedIcon struct {
	version string
	icon    IconImage
	until   time.Time // set for a miss: ask again after this
}

var svgRoot = regexp.MustCompile(`(?s)^\s*(<\?xml[^>]*>\s*)?(<!--.*?-->\s*|<!DOCTYPE[^>]*>\s*)*<svg[\s>]`)

// CheckIcon returns b as an icon when it really is an image of a kind browsers show in <img>.
// The type comes from the bytes, never from a name or a header.
func CheckIcon(b []byte) (IconImage, bool) {
	if len(b) == 0 || len(b) > maxIconBytes {
		return IconImage{}, false
	}
	if svgRoot.Match(b) {
		return IconImage{Type: "image/svg+xml", Body: b}, true
	}
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/jpeg":
		c, _, err := image.DecodeConfig(bytes.NewReader(b))
		return IconImage{Type: t, Body: b}, err == nil && c.Width <= 2048 && c.Height <= 2048
	case "image/webp":
		return IconImage{Type: t, Body: b}, true
	}
	return IconImage{}, false
}

// ServeIcon writes an icon. An SVG opened by itself is a document that could run scripts on the
// origin serving it, so the response's own policy lets it do nothing but draw.
func ServeIcon(w http.ResponseWriter, ic IconImage) {
	h := w.Header()
	h.Set("Content-Type", ic.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	h.Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(ic.Body)
}

// IconURL is where prefix serves app id's icon; the version makes a new release a new URL.
func IconURL(prefix, id, version string) string {
	return prefix + url.PathEscape(id) + "?v=" + url.QueryEscape(version)
}

// OwnIconURL is the icon entry of an installed app for a UI whose icons are at prefix. A bundled
// app and an app naming a kit glyph keep what their manifest says.
func (h *Host) OwnIconURL(prefix, id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.apps[id]
	if a == nil {
		return ""
	}
	return ownIconURL(prefix, a)
}

func ownIconURL(prefix string, a *app) string {
	if isExternal(a.m.Exec) {
		// Only the launcher icon the Android shell read, never what the app claims.
		if _, err := os.Stat(filepath.Join(a.dir, ExternalIconFile)); err != nil {
			return ""
		}
		return IconURL(prefix, a.m.ID, a.m.Version)
	}
	if strings.HasPrefix(a.m.Exec, "builtin:") || a.m.Icon != "" && !strings.ContainsAny(a.m.Icon, "./\\") {
		return a.m.Icon
	}
	return IconURL(prefix, a.m.ID, a.m.Version)
}

// AppIcon returns installed app id's own icon. ok is false for a bundled app, and for one that
// has no icon or is not running to be asked. port is the UI's: an app may answer only at the
// address a browser would use.
func (h *Host) AppIcon(ctx context.Context, id, port string) (ic IconImage, ok bool) {
	h.mu.Lock()
	a := h.apps[id]
	if a == nil || strings.HasPrefix(a.m.Exec, "builtin:") {
		h.mu.Unlock()
		return IconImage{}, false
	}
	m, dir, up, addr := a.m, a.dir, a.running || a.attached, a.addr
	c, seen := h.icons[id]
	h.mu.Unlock()
	if isExternal(m.Exec) {
		p, _, found := h.ExternalIcon(id)
		if !found {
			return IconImage{}, false
		}
		return readIcon(p)
	}
	if m.Icon != "" && filepath.IsLocal(filepath.FromSlash(m.Icon)) {
		if ic, ok := readIcon(filepath.Join(dir, filepath.FromSlash(m.Icon))); ok {
			return ic, true
		}
	}
	if seen && c.version == m.Version && (c.until.IsZero() || time.Now().Before(c.until)) {
		return c.icon, c.until.IsZero()
	}
	if !up || m.UI == "" {
		return IconImage{}, false
	}
	person, device := "", ""
	if h.cfg.Me != nil {
		person, device = h.cfg.Me()
	}
	network, target := "tcp", addr
	if p, ok := strings.CutPrefix(addr, "unix://"); ok {
		network, target = "unix", p
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, target)
	}}
	ic, err := PageIcon(ctx, m.UI, func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme, req.URL.Host = "http", "app"
		req.Host = net.JoinHostPort(id+".localhost", port)
		req.Header.Set("Sol-Person", person)
		req.Header.Set("Sol-Device", device)
		req.Header.Set("Sol-Self", "1")
		return tr.RoundTrip(req)
	})
	if err != nil && !errors.Is(err, ErrNoIcon) {
		return IconImage{}, false
	}
	c = cachedIcon{version: m.Version, icon: ic}
	if err != nil {
		c.until = time.Now().Add(iconRetry)
	}
	h.mu.Lock()
	if h.apps[id] != nil {
		h.icons[id] = c
	}
	h.mu.Unlock()
	return ic, err == nil
}

// readIcon reads an icon file, never through a link out of the app's directory.
func readIcon(p string) (IconImage, bool) {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxIconBytes {
		return IconImage{}, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return IconImage{}, false
	}
	return CheckIcon(b)
}

// PageIcon asks an app for its page at landing and returns the icon that page declares. do sends
// one request to the app, given a path and headers only. Nothing but the app itself is ever asked.
// An app that isn't answering yet is asked again for a moment; ErrNoIcon is the answer of one that is.
func PageIcon(ctx context.Context, landing string, do func(*http.Request) (*http.Response, error)) (IconImage, error) {
	ctx, cancel := context.WithTimeout(ctx, iconTimeout)
	defer cancel()
	page, at, err := fetchFrom(ctx, landing, "text/html", do)
	for start := time.Now(); errors.Is(err, errNotUp) && time.Since(start) < iconStart; {
		select {
		case <-ctx.Done():
			return IconImage{}, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		page, at, err = fetchFrom(ctx, landing, "text/html", do)
	}
	if errors.Is(err, errNotUp) || ctx.Err() != nil {
		return IconImage{}, err
	}
	if err != nil {
		return IconImage{}, ErrNoIcon
	}
	for _, href := range pageIcons(page) {
		p, ok := iconRef(at, href)
		if !ok {
			continue
		}
		b, _, err := fetchFrom(ctx, p, "image/*", do)
		if err != nil {
			continue
		}
		if ic, ok := CheckIcon(b); ok {
			return ic, nil
		}
	}
	return IconImage{}, ErrNoIcon
}

// errNotUp means nothing answered: the app is starting, stopped or out of reach.
var errNotUp = errors.New("the app is not answering")

// fetchFrom gets one path of the app, following a few redirects inside it, and says where it ended.
func fetchFrom(ctx context.Context, p, accept string, do func(*http.Request) (*http.Response, error)) ([]byte, string, error) {
	for range 4 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://app"+p, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Accept", accept)
		resp, err := do(req)
		if err != nil {
			return nil, "", fmt.Errorf("%w: %w", errNotUp, err)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxIconBytes+1))
		resp.Body.Close()
		if err != nil {
			return nil, "", err
		}
		if loc := resp.Header.Get("Location"); resp.StatusCode/100 == 3 && loc != "" {
			next, ok := iconRef(p, loc)
			if !ok {
				return nil, "", errors.New("redirected out of the app")
			}
			p = next
			continue
		}
		switch resp.StatusCode {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return nil, "", fmt.Errorf("%w: %s", errNotUp, resp.Status)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, "", errors.New(resp.Status)
		}
		return b, p, nil
	}
	return nil, "", errors.New("too many redirects")
}

// iconRef resolves a link on the page at from to a path of the same app; ok is false for any
// other place, and for the paths that are Sol's own.
func iconRef(from, href string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	base := &url.URL{Path: from}
	to := base.ResolveReference(u)
	if !appapi.SafeLanding(to.Path) {
		return "", false
	}
	p := to.EscapedPath()
	if to.RawQuery != "" {
		p += "?" + to.RawQuery
	}
	return p, true
}

var (
	linkTag  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	linkAttr = regexp.MustCompile(`(?is)\b(rel|href)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

// pageIcons lists the icons an HTML page declares, best first: drawings scale to any size, then
// the large picture phones use, then the rest in the page's order.
func pageIcons(page []byte) []string {
	var svg, touch, rest []string
	for _, tag := range linkTag.FindAll(page, 32) {
		at := map[string]string{}
		for _, m := range linkAttr.FindAllSubmatch(tag, -1) {
			at[strings.ToLower(string(m[1]))] = html.UnescapeString(string(m[2]) + string(m[3]) + string(m[4]))
		}
		href := at["href"]
		if href == "" {
			continue
		}
		file, _, _ := strings.Cut(href, "?")
		for _, rel := range strings.Fields(strings.ToLower(at["rel"])) {
			switch {
			case rel == "icon" && strings.HasSuffix(strings.ToLower(file), ".svg"):
				svg = append(svg, href)
			case rel == "apple-touch-icon":
				touch = append(touch, href)
			case rel == "icon":
				rest = append(rest, href)
			}
		}
	}
	return append(append(svg, touch...), rest...)
}

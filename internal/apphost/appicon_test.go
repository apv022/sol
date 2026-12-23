package apphost

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

const testSVG = `<?xml version="1.0"?><!-- mark --><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"/>`

func TestCheckIcon(t *testing.T) {
	for name, c := range map[string]struct {
		in   []byte
		want string
	}{
		"svg":        {[]byte(testSVG), "image/svg+xml"},
		"png":        {testPNG(t, 64, 64), "image/png"},
		"html":       {[]byte("<!doctype html><script>1</script><svg></svg>"), ""},
		"svg in xml": {[]byte("<x><svg></svg></x>"), ""},
		"huge png":   {testPNG(t, 2049, 2049), ""},
		"cut png":    {testPNG(t, 64, 64)[:20], ""},
		"too big":    {append([]byte(testSVG), make([]byte, maxIconBytes)...), ""},
		"empty":      {nil, ""},
	} {
		if ic, ok := CheckIcon(c.in); ok != (c.want != "") || ok && ic.Type != c.want {
			t.Errorf("%s: %v %q", name, ok, ic.Type)
		}
	}
}

// The app's page says where its icon is; only the app itself is asked, and only for images.
func TestPageIcon(t *testing.T) {
	var asked []string
	do := func(pages map[string]string) func(*http.Request) (*http.Response, error) {
		asked = nil
		return func(r *http.Request) (*http.Response, error) {
			asked = append(asked, r.URL.RequestURI())
			w := httptest.NewRecorder()
			switch b, ok := pages[r.URL.RequestURI()]; {
			case !ok:
				w.WriteHeader(404)
			case strings.HasPrefix(b, "->"):
				w.Header().Set("Location", b[2:])
				w.WriteHeader(302)
			default:
				_, _ = w.WriteString(b)
			}
			return w.Result(), nil
		}
	}
	link := func(s string) string { return "<html><head>" + s + "</head></html>" }
	for name, c := range map[string]struct {
		pages map[string]string
		ok    bool
	}{
		"plain":           {map[string]string{"/": link(`<link rel="icon" type="image/svg+xml" href="/-/mark.svg">`), "/-/mark.svg": testSVG}, true},
		"relative, query": {map[string]string{"/": "->/app/", "/app/": link(`<LINK href='img/i.svg?a=1&amp;b=2' REL='shortcut icon'>`), "/app/img/i.svg?a=1&b=2": testSVG}, true},
		"svg before png":  {map[string]string{"/": link(`<link rel=icon href=/a.png><link rel=icon href=/b.svg>`), "/b.svg": testSVG}, true},
		"next one":        {map[string]string{"/": link(`<link rel=icon href=/gone.svg><link rel=icon href=/a.png>`), "/a.png": string(testPNG(t, 32, 32))}, true},
		"not an image":    {map[string]string{"/": link(`<link rel=icon href=/i.svg>`), "/i.svg": "<html></html>"}, false},
		"elsewhere":       {map[string]string{"/": link(`<link rel=icon href=https://x.example/i.svg><link rel=icon href=//x.example/i.svg><link rel=icon href=/_sol/v1/whoami>`)}, false},
		"redirected away": {map[string]string{"/": "->http://x.example/"}, false},
		"loop":            {map[string]string{"/": "->/"}, false},
		"none":            {map[string]string{"/": link(`<link rel=stylesheet href=/a.svg>`)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := PageIcon(context.Background(), "/", do(c.pages)); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrNoIcon) {
				t.Fatalf("got %v, asked %v", err, asked)
			}
			for _, a := range asked {
				if strings.Contains(a, "example") || strings.HasPrefix(a, "/_sol") {
					t.Fatalf("asked %v", asked)
				}
			}
		})
	}
}

// An app that is only just starting is waited for, and one that never answers is not taken for
// an app without an icon.
func TestPageIconStarting(t *testing.T) {
	n := 0
	ic, err := PageIcon(context.Background(), "/", func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch n++; {
		case n == 1:
			return nil, errors.New("connection refused")
		case n == 2:
			w.WriteHeader(503)
		case r.URL.Path == "/":
			_, _ = w.WriteString(`<link rel=icon href=/i.svg>`)
		default:
			_, _ = w.WriteString(testSVG)
		}
		return w.Result(), nil
	})
	if err != nil || string(ic.Body) != testSVG {
		t.Fatalf("%v after %d", err, n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := PageIcon(ctx, "/", func(*http.Request) (*http.Response, error) { return nil, errors.New("refused") }); err == nil || errors.Is(err, ErrNoIcon) {
		t.Fatalf("an app that is down: %v", err)
	}
}

func TestAppIcon(t *testing.T) {
	dir := t.TempDir()
	h := &Host{apps: map[string]*app{}, icons: map[string]cachedIcon{}}
	if err := os.WriteFile(filepath.Join(dir, "icon.svg"), []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "out.svg")
	if err := os.WriteFile(outside, []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.svg")); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Host != "page.localhost:7777" || r.Header.Get("Sol-Self") != "1" {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(`<link rel="icon" href="/i.svg">`))
			return
		}
		_, _ = w.Write([]byte(testSVG))
	})}
	go srv.Serve(l)
	defer srv.Close()
	add := func(id, icon, exec, addr string) {
		h.apps[id] = &app{m: &sol.Manifest{ID: id, Name: id, Version: "1", Icon: icon, Exec: exec, UI: "/"}, dir: dir, addr: addr, running: addr != ""}
	}
	add("file", "icon.svg", "run", "")
	add("page", "", "run", l.Addr().String())
	add("glyph", "music", "run", "")
	add("files", "icon.svg", "builtin:files", "")
	add("up", "../icon.svg", "run", "")
	add("linked", "link.svg", "run", "")
	add("stopped", "", "run", "")
	for id, want := range map[string]bool{"file": true, "page": true, "files": false, "up": false, "linked": false, "stopped": false, "nope": false} {
		if _, ok := h.AppIcon(context.Background(), id, "7777"); ok != want {
			t.Errorf("%s: %v", id, ok)
		}
	}
	h.AppIcon(context.Background(), "page", "7777")
	if hits.Load() != 2 {
		t.Errorf("asked the app %d times", hits.Load())
	}
	h.apps["page"].m.Version = "2"
	h.AppIcon(context.Background(), "page", "7777")
	if hits.Load() != 4 {
		t.Errorf("a new version was not asked again: %d", hits.Load())
	}
	for id, want := range map[string]string{"file": "/x/file?v=1", "page": "/x/page?v=2", "glyph": "music", "files": "icon.svg", "nope": ""} {
		if got := h.OwnIconURL("/x/", id); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	w := httptest.NewRecorder()
	ServeIcon(w, IconImage{Type: "image/svg+xml", Body: []byte(testSVG)})
	if p := w.Header().Get("Content-Security-Policy"); !strings.Contains(p, "sandbox") || !strings.Contains(p, "default-src 'none'") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", w.Header())
	}
}

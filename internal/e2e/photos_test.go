package e2e

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/builtins"
	sold "github.com/apv022/sol/internal/daemon"
)

// Exercise the same blob intake and exclusive Files action used by PhotoJob.
func TestPhotosAcrossDevices(t *testing.T) {
	bi := builtins.All()
	desktop := startNode(t, sold.InitOptions{Name: "Alice", Device: "desktop"}, bi)
	g := newGate()
	phone := joinGated(t, desktop, bi, g)
	waitSession(t, desktop, phone)
	eventually(t, "gallery and Files ready", func() bool {
		for _, d := range []*sold.Daemon{desktop, phone} {
			if code, _ := call(t, d, "photos.list", "{}"); code != 200 {
				return false
			}
		}
		return true
	})
	for _, path := range []string{"/", "/sol.js", "/app.js", "/kit/kit.js"} {
		if code, _ := ui(t, desktop, "photos", "GET", path, "", "", nil); code != 200 {
			t.Fatal(path, code)
		}
	}
	var buf bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 120, 90))
	im.Set(12, 12, color.White)
	if err := jpeg.Encode(&buf, im, nil); err != nil {
		t.Fatal(err)
	}
	for index, fixture := range []struct{ path, body string }{
		{"Photos/Android-1/2026/12/19/demo-a.jpg", buf.String()},
		{"Photos/Android-1/2026/12/19/demo-b.jpg", buf.String() + "second"},
		{"Photos/Android-1/2026/12/19/clip.mp4", strings.Repeat("media-fixture", 2<<20)},
	} {
		p, body := fixture.path, fixture.body
		if index == 0 {
			g.set(false)
		}
		code, out := ui(t, phone, "photos", "PUT", "/_sol/v1/blobs", origin(phone, "photos"), body, map[string]string{"Content-Type": "application/octet-stream"})
		var blob struct {
			Hash string
			Size int
		}
		if code != 200 || json.Unmarshal([]byte(out), &blob) != nil || blob.Size != len(body) {
			t.Fatalf("upload %d %.180s", code, out)
		}
		args, _ := json.Marshal(map[string]any{"path": p, "blob": blob.Hash, "exclusive": true})
		if code, out := call(t, phone, "files.write", string(args)); code != 200 {
			t.Fatalf("write %d %s", code, out)
		}
		if code, _ := call(t, phone, "files.write", string(args)); code == 200 {
			t.Fatal("retry overwrote original")
		}
		if index == 0 {
			if _, err := os.Stat(filepath.Join(desktop.Dir(), "SolDrive", p)); !os.IsNotExist(err) {
				t.Fatal("offline original reached desktop")
			}
			g.set(true)
			phone.NetworkChanged("back")
			waitSession(t, desktop, phone)
		}
		eventually(t, "exact original and single timeline row", func() bool {
			b, err := os.ReadFile(filepath.Join(desktop.Dir(), "SolDrive", p))
			if err != nil || string(b) != body {
				return false
			}
			code, out := call(t, desktop, "photos.list", "{}")
			return code == 200 && strings.Count(out, p) == 1
		})
		q := "?path=" + url.QueryEscape(p) + "&v=" + blob.Hash
		if code, got := ui(t, desktop, "photos", "GET", "/original"+q, "", "", map[string]string{"Range": "bytes=5-14"}); code != 206 || got != body[5:15] {
			t.Fatalf("range %d %.100s", code, got)
		}
		if strings.HasSuffix(p, ".jpg") {
			code, got := ui(t, desktop, "photos", "GET", "/thumb"+q, "", "", nil)
			if _, err := jpeg.Decode(strings.NewReader(got)); code != 200 || err != nil {
				t.Fatal("thumbnail", code, err)
			}
		}
	}
}

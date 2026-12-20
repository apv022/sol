package home

import (
	"bytes"
	"image/png"
	"testing"
)

// The transparent launcher sizes must retain the ring, gap and small dot.
func TestSolMark(t *testing.T) {
	for name, n := range map[string]int{"icon-192.png": 192, "icon-512.png": 512} {
		f, err := FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != n || img.Bounds().Dy() != n {
			t.Fatal(name, img.Bounds())
		}
		for x, filled := range map[int]bool{0: true, 12: true, 20: false, 72: false, 82: true, 92: false, 126: false} {
			r, g, b, a := img.At(n/2+x*n/256, n/2).RGBA()
			if filled && (r != 0xe8e8 || g != 0xafaf || b != 0x4343 || a != 0xffff) || !filled && a != 0 {
				t.Fatalf("%s at offset %d: %x %x %x %x", name, x, r, g, b, a)
			}
		}
	}
	for _, name := range []string{"index.html", "setup.html"} {
		page, err := FS.ReadFile(name)
		if err != nil || bytes.Count(page, []byte(`rel="icon"`)) != 1 || !bytes.Contains(page, []byte(`href="/icon.svg"`)) {
			t.Fatal(name, err)
		}
	}
}

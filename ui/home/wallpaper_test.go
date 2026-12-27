package home

import (
	"strings"
	"testing"
)

func TestBundledWallpapers(t *testing.T) {
	css, err := FS.ReadFile("wallpaper.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"solstice", "orbit", "canopy", "courtyard"} {
		file := "art/" + id + ".webp"
		b, err := FS.ReadFile(file)
		if err != nil || len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
			t.Fatalf("%s missing or invalid: %v", file, err)
		}
		if !strings.Contains(string(css), `url("/`+file+`")`) {
			t.Fatalf("%s not referenced locally", file)
		}
	}
}

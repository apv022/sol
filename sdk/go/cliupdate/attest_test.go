package cliupdate

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStrictArchive(t *testing.T) {
	for _, variant := range []string{"valid", "symlink", "duplicate", "unexpected", "mismatch", "missing"} {
		t.Run(variant, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "release.tar.gz")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			z := gzip.NewWriter(f)
			w := tar.NewWriter(z)
			item := func(name, body string, kind byte) {
				t.Helper()
				if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Typeflag: kind}); err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write([]byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			item("app.json", `{"id":"ares","version":"1.2.3","exec":"ares"}`, tar.TypeReg)
			item("icon.svg", "icon", tar.TypeReg)
			if variant != "missing" {
				item("ares", "binary", tar.TypeReg)
			}
			switch variant {
			case "symlink":
				item("other", "", tar.TypeSymlink)
			case "duplicate":
				item("ares", "unexpected", tar.TypeReg)
			case "unexpected":
				item("../outside", "extra", tar.TypeReg)
			}
			for _, close := range []func() error{w.Close, z.Close, f.Close} {
				if err := close(); err != nil {
					t.Fatal(err)
				}
			}
			want := "1.2.3"
			if variant == "mismatch" {
				want = "1.2.4"
			}
			_, err = extract(path, "ares", want)
			if (err == nil) != (variant == "valid") {
				t.Fatalf("archive %s: %v", variant, err)
			}
		})
	}
}

func TestInlineBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	asset := filepath.Join(dir, "asset")
	dest := filepath.Join(dir, "bundle")
	if err := os.WriteFile(asset, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	gh := filepath.Join(dir, "gh")
	script := `#!/bin/sh
[ "$1" = api ] && [ "$2" = repos/apv022/ares/attestations/sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad ] && [ "$3" = --jq ] || exit 1
printf '%s' "$FIXTURE"
`
	if err := os.WriteFile(gh, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := official("ares")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIXTURE", "")
	if s.inlineBundle(t.Context(), asset, dest) == nil {
		t.Fatal("accepted missing evidence")
	}
	t.Setenv("FIXTURE", "{}")
	if err := s.inlineBundle(t.Context(), asset, dest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "{}\n" {
		t.Fatal("unexpected bundle")
	}
}

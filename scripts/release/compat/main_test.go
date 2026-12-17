package main

import (
	"archive/zip"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDesktop(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	target := runtime.GOOS + "-" + runtime.GOARCH
	if target == "windows-amd64" {
		target += ".exe"
	}
	if target == "linux-amd64" || target == "linux-arm64" || target == "darwin-arm64" || target == "darwin-amd64" || target == "windows-amd64.exe" {
		if err := desktop(path, target); err != nil {
			t.Fatal(err)
		}
	}
	for _, other := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64.exe"} {
		if other != target && desktop(path, other) == nil {
			t.Errorf("accepted %s as %s", target, other)
		}
	}
}

func TestPairedAPK(t *testing.T) {
	apk := func(machine elf.Machine, names ...string) string {
		f, err := os.CreateTemp(t.TempDir(), "*.apk")
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		for _, name := range names {
			w, err := z.Create("lib/arm64-v8a/" + name + ".so")
			if err != nil {
				t.Fatal(err)
			}
			var header [64]byte
			copy(header[:], elf.ELFMAG)
			header[4] = byte(elf.ELFCLASS64)
			header[5] = byte(elf.ELFDATA2LSB)
			binary.LittleEndian.PutUint16(header[16:], uint16(elf.ET_DYN))
			binary.LittleEndian.PutUint16(header[18:], uint16(machine))
			binary.LittleEndian.PutUint64(header[24:], 4096)
			if _, err = w.Write(header[:]); err != nil {
				t.Fatal(err)
			}
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		return f.Name()
	}
	good := apk(elf.EM_AARCH64, "libsol", "libtor")
	if err := pairedAPK(good, apk(elf.EM_AARCH64, "libsol", "libtor")); err != nil {
		t.Fatal(err)
	}
	if pairedAPK(good, apk(elf.EM_AARCH64, "libtor", "libsol")) == nil {
		t.Fatal("different APKs accepted")
	}
	for _, bad := range []string{apk(elf.EM_X86_64, "libsol", "libtor"), apk(elf.EM_AARCH64, "libsol"), apk(elf.EM_AARCH64, "libsol", "libtor", "libsol"), filepath.Join(t.TempDir(), "absent")} {
		if pairedAPK(bad, bad) == nil {
			t.Fatal("invalid pair accepted")
		}
	}
}

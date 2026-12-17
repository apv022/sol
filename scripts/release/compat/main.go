// Command compat checks Sol's platform labels and paired APK before staging.
// It supplements releasecheck and apksigner, which authenticate the bytes.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: compat dist")
		os.Exit(2)
	}
	if err := check(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(root string) error {
	for _, target := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64.exe"} {
		if err := desktop(filepath.Join(root, "sol", "sol-"+target), target); err != nil {
			return fmt.Errorf("%s: %w", target, err)
		}
	}
	const apk = "sol-android-arm64.apk"
	return pairedAPK(filepath.Join(root, "sol", apk), filepath.Join(root, "sol-mobile", apk))
}

func desktop(path, target string) error {
	switch target {
	case "linux-amd64", "linux-arm64":
		f, err := elf.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		want := elf.EM_X86_64
		if target == "linux-arm64" {
			want = elf.EM_AARCH64
		}
		if f.Class == elf.ELFCLASS64 && f.Data == elf.ELFDATA2LSB && f.Machine == want && f.Type == elf.ET_EXEC {
			return nil
		}
	case "darwin-amd64", "darwin-arm64":
		f, err := macho.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		want := macho.CpuAmd64
		if target == "darwin-arm64" {
			want = macho.CpuArm64
		}
		if f.Magic == macho.Magic64 && f.Cpu == want && f.Type == macho.TypeExec {
			return nil
		}
	case "windows-amd64.exe":
		f, err := pe.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, ok := f.OptionalHeader.(*pe.OptionalHeader64); ok && f.Machine == pe.IMAGE_FILE_MACHINE_AMD64 && f.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE != 0 && f.Characteristics&pe.IMAGE_FILE_DLL == 0 {
			return nil
		}
	}
	return fmt.Errorf("wrong executable format or architecture")
}

func pairedAPK(a, b string) error {
	var expected [sha256.Size]byte
	for i, path := range []string{a, b} {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		if i == 0 {
			copy(expected[:], h.Sum(nil))
		} else if expected != [sha256.Size]byte(h.Sum(nil)) {
			return fmt.Errorf("Sol and Sol Mobile APKs differ")
		}
	}
	z, err := zip.OpenReader(a)
	if err != nil {
		return err
	}
	defer z.Close()
	need := map[string]bool{"lib/arm64-v8a/libsol.so": true, "lib/arm64-v8a/libtor.so": true}
	for _, entry := range z.File {
		if !strings.HasPrefix(entry.Name, "lib/") || entry.FileInfo().IsDir() {
			continue
		}
		if !need[entry.Name] {
			return fmt.Errorf("unexpected or duplicate native entry %s", entry.Name)
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		var h elf.Header64
		err = binary.Read(r, binary.LittleEndian, &h)
		r.Close()
		if err != nil || string(h.Ident[:4]) != elf.ELFMAG || h.Ident[elf.EI_CLASS] != byte(elf.ELFCLASS64) ||
			h.Ident[elf.EI_DATA] != byte(elf.ELFDATA2LSB) || h.Machine != uint16(elf.EM_AARCH64) ||
			h.Type != uint16(elf.ET_DYN) || h.Entry == 0 {
			return fmt.Errorf("expected Android arm64 ELF in %s", entry.Name)
		}
		delete(need, entry.Name)
	}
	if len(need) != 0 {
		return fmt.Errorf("missing native APK content %v", need)
	}
	return nil
}

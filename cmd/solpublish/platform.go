package main

import (
	"bytes"
	"context"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

func checkPlatform(path, platform string) error {
	system, arch, _ := strings.Cut(platform, "-")
	var got string
	switch system {
	case "linux":
		if f, err := elf.Open(path); err == nil {
			defer f.Close()
			if f.Type == elf.ET_EXEC || f.Type == elf.ET_DYN {
				got = map[elf.Machine]string{elf.EM_386: "386", elf.EM_X86_64: "amd64", elf.EM_AARCH64: "arm64", elf.EM_ARM: "arm", elf.EM_RISCV: "riscv64"}[f.Machine]
			}
		}
	case "windows":
		if f, err := pe.Open(path); err == nil {
			defer f.Close()
			if f.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE != 0 && f.Characteristics&pe.IMAGE_FILE_DLL == 0 {
				got = map[uint16]string{pe.IMAGE_FILE_MACHINE_I386: "386", pe.IMAGE_FILE_MACHINE_AMD64: "amd64", pe.IMAGE_FILE_MACHINE_ARM64: "arm64"}[f.Machine]
			}
		}
	case "darwin":
		if f, err := macho.Open(path); err == nil {
			defer f.Close()
			if f.Type == macho.TypeExec {
				got = map[macho.Cpu]string{macho.CpuAmd64: "amd64", macho.CpuArm64: "arm64"}[f.Cpu]
			}
		}
	}
	if got == "" || arch != got {
		return errors.New("expected matching Linux ELF, Windows PE or macOS Mach-O executable")
	}
	return nil
}

var (
	packageLine = regexp.MustCompile(`^package: name='([^']+)' versionCode='([0-9]+)' versionName='([^']+)'`)
	certLine    = regexp.MustCompile(`(?m)^Signer #[0-9]+ certificate SHA-256 digest: ([a-f0-9]{64})\r?$`)
	apkPackage  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	abiLine     = regexp.MustCompile(`(?m)^native-code: (.*)$`)
)

// Invoke only fixed Android SDK tools under the operator's trusted directory.
// Neither the tool path nor the package to execute comes from the manifest.
func (c options) apk(path, version, abi string, u *sol.UpdateSource) (uint64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, filepath.Join(c.tools, "apksigner"), "verify", "--print-certs", path).Output()
	certs := certLine.FindAllSubmatch(out, -1)
	if err != nil || len(certs) != 1 || string(certs[0][1]) != u.Cert {
		return 0, errors.New("APK signature or single signer certificate check failed")
	}
	tool := filepath.Join(c.tools, "aapt2")
	out, err = exec.CommandContext(ctx, tool, "dump", "badging", path).Output()
	line := packageLine.FindSubmatch(out)
	if err != nil || line == nil || string(line[1]) != u.Package || string(line[3]) != version {
		return 0, errors.New("unexpected APK package or version name")
	}
	if native := abiLine.FindSubmatch(out); native != nil && !bytes.Contains(native[1], []byte("'"+abi+"'")) {
		return 0, errors.New("APK missing expected native ABI")
	}
	code, err := strconv.ParseUint(string(line[2]), 10, 32)
	if err != nil || code == 0 {
		return 0, errors.New("expected a positive Android version code")
	}
	// Do not truncate the high word of an Android longVersionCode.
	xml, err := exec.CommandContext(ctx, tool, "dump", "xmltree", "--file", "AndroidManifest.xml", path).Output()
	if err != nil || bytes.Contains(xml, []byte(":versionCodeMajor(")) {
		return 0, errors.New("unsupported APK manifest or versionCodeMajor")
	}
	return code, nil
}

func (c options) android(path, platform string, prev identity.Release) error {
	abi := map[string]string{"android-amd64": "x86_64", "android-386": "x86", "android-arm64": "arm64-v8a", "android-arm": "armeabi-v7a"}[platform]
	if !filepath.IsAbs(c.tools) || abi == "" || c.first && c.previousAPK != "" {
		return errors.New("expected android-GOARCH and absolute --build-tools")
	}
	m, err := manifestFile(c.androidManifest)
	if err != nil {
		return err
	}
	u := m.Updates
	if m.ID != c.id || m.Version != c.version || u == nil || u.Method != c.source().Method || u.Repository != c.repository || u.Publisher != c.publisher || u.Format != "apk" || !apkPackage.MatchString(u.Package) || m.Exec != "external:android:"+u.Package || m.UI != "" {
		return errors.New("unexpected Android app, package or publisher")
	}
	code, err := c.apk(path, c.version, abi, u)
	if err != nil || c.first {
		return err
	}
	old := filepath.Join(filepath.Dir(path), "previous.apk")
	a, err := snapshot(c.previousAPK, old)
	if err != nil {
		return errors.New("--previous-apk required for Android upgrades")
	}
	for _, b := range prev.Artifacts {
		if b.Platform == platform && b.Kind == identity.KindAPK && a.Size == b.Size && bytes.Equal(a.SHA256, b.SHA256) {
			before, err := c.apk(old, prev.Version, abi, u)
			if err != nil {
				return err
			}
			if code <= before {
				return errors.New("Android version code must advance")
			}
			return nil
		}
	}
	return errors.New("previous APK does not match the previous signed record")
}

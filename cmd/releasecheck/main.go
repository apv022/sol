// Command releasecheck validates a complete staged release against the publisher
// fingerprints shipped with Home. Its inputs are a repository name and directory.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: releasecheck repo version directory")
		os.Exit(2)
	}
	if err := check(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(repo, version, dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "sol-channel.bin"))
	if err != nil {
		return err
	}
	r, err := identity.ParseRelease(data)
	if err != nil {
		return err
	}
	if err = daemon.CheckPublisher(repo, r); err != nil {
		return err
	}
	if r.Version != version {
		return fmt.Errorf("wrong version")
	}
	want := map[string]bool{"android-arm64": true, "checksums": true}
	if repo != "sol-mobile" {
		for _, p := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"} {
			want[p] = true
		}
	}
	for _, a := range r.Artifacts {
		if !want[a.Platform] || len(a.Mirrors) != 1 {
			return fmt.Errorf("unexpected artifact %s", a.Platform)
		}
		if (a.Platform == "android-arm64") != (a.Kind == identity.KindAPK) {
			return fmt.Errorf("wrong kind")
		}
		name := filepath.Base(a.Mirrors[0])
		if a.Mirrors[0] != "https://github.com/apv022/"+repo+"/releases/download/v"+version+"/"+name {
			return fmt.Errorf("wrong download source")
		}
		if a.Platform == "checksums" && name != "SHA256SUMS" {
			return fmt.Errorf("missing signed checksums")
		}
		sum, size, err := digest(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if sum != a.Hash() || size != int64(a.Size) {
			return fmt.Errorf("digest or size mismatch for %s", name)
		}
		delete(want, a.Platform)
	}
	if len(want) != 0 {
		return fmt.Errorf("missing artifacts %v", want)
	}
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return err
	}
	listed := map[string]bool{"SHA256SUMS": true, "sol-channel.bin": true}
	for _, line := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || name != filepath.Base(name) || listed[name] {
			return fmt.Errorf("invalid checksum row")
		}
		got, _, err := digest(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if hash != got {
			return fmt.Errorf("mismatched %s", name)
		}
		listed[name] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !listed[e.Name()] {
			return fmt.Errorf("unlisted file %s", e.Name())
		}
	}
	fmt.Printf("%s %s verified %d assets\n", repo, version, len(entries))
	return nil
}
func digest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

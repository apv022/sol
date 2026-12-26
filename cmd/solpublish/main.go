// Command solpublish prepares and verifies offline Sol channel releases.
// It never publishes, downloads, executes app code or takes a key on argv.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/apv022/sol/internal/apphost"
	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/publish"
	"github.com/apv022/sol/sdk/go/sol"
)

const help = `solpublish prepares a local release. No network or upload.
  init   --app ID --version X.Y.Z --publisher ID --exec FILE [--repository OWNER/REPO] --out app.json
  pack   --dir STAGE --out FILE.tar
  sign   --app ID --version X.Y.Z --publisher ID --artifact PLATFORM=FILE ...
         [--repository OWNER/REPO | --mirror PLATFORM=HTTPS_URL ...]
         (--first | --previous PREVIOUS.bin [--no-data-change-from X.Y.Z]) --key KEYFILE --out sol-channel.bin
  verify (same inputs as sign, omit --key and --out, add --record sol-channel.bin)
Android: init with --package PACKAGE --cert SHA256 instead of --exec.
Sign/verify with --android-manifest FILE --build-tools DIR [--previous-apk FILE].
See design/APP_PUBLISH.md for staging, key isolation, and the release checklist.`

type options struct {
	id, version, publisher, repository  string
	exe, pkg, cert, dir, out            string
	key, record, previous, noDataFrom   string
	androidManifest, tools, previousAPK string
	first                               bool
	files, mirrors                      map[string]string
}

func assignments(dst map[string]string) func(string) error {
	return func(s string) error {
		k, v, ok := strings.Cut(s, "=")
		if !ok || k == "" || v == "" || dst[k] != "" {
			return errors.New("expected one PLATFORM=value per target")
		}
		dst[k] = v
		return nil
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "solpublish:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(help)
		return nil
	}
	op := args[0]
	var c options
	var example bool
	f := flag.NewFlagSet(op, flag.ContinueOnError)
	f.Usage = func() { fmt.Fprintln(f.Output(), help); f.PrintDefaults() }
	if op != "verify" {
		f.StringVar(&c.out, "out", "", "new output file (never overwritten)")
	}
	if op != "pack" {
		f.StringVar(&c.id, "app", "", "expected app ID")
		f.StringVar(&c.version, "version", "", "expected stable version, without v")
		f.StringVar(&c.publisher, "publisher", "", "independently pinned channel fingerprint")
		f.StringVar(&c.repository, "repository", "", "GitHub channel owner/repo")
	}
	switch op {
	case "pack":
		f.StringVar(&c.dir, "dir", "", "reviewed staging directory")
	case "init":
		f.BoolVar(&example, "example", false, "declare the SDK example version action")
		f.StringVar(&c.exe, "exec", "", "path to the packaged executable")
		f.StringVar(&c.pkg, "package", "", "Android package")
		f.StringVar(&c.cert, "cert", "", "Android certificate SHA-256")
	case "sign", "verify":
		if op == "sign" {
			f.StringVar(&c.key, "key", "", "path to a protected channel key")
		} else {
			f.StringVar(&c.record, "record", "", "signed release file")
		}
		f.StringVar(&c.noDataFrom, "no-data-change-from", "", "explicitly attest no data change since this exact verified version")
		f.BoolVar(&c.first, "first", false, "initial release only")
		f.StringVar(&c.previous, "previous", "", "previous trusted signed record")
		f.StringVar(&c.androidManifest, "android-manifest", "", "Android SDK registration manifest")
		f.StringVar(&c.previousAPK, "previous-apk", "", "previous signed APK")
		f.StringVar(&c.tools, "build-tools", "", "absolute Android SDK Build Tools directory")
		c.files = map[string]string{}
		c.mirrors = map[string]string{}
		f.Func("artifact", "GOOS-GOARCH=FILE (repeatable)", assignments(c.files))
		f.Func("mirror", "GOOS-GOARCH=HTTPS_URL (one per artifact)", assignments(c.mirrors))
	default:
		return errors.New(help)
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if op == "pack" {
		if c.dir == "" {
			return errors.New("--dir required")
		}
		return create(c.out, func(w io.Writer) error { return publish.Pack(w, c.dir) })
	}
	pin, err := identity.ParseID(c.publisher)
	if err != nil || identity.ID(pin) != c.publisher || !sol.ValidAppID(c.id) || c.id == "sol" || c.id == "sol-mobile" {
		return errors.New("expected an app ID and a canonical channel fingerprint")
	}
	if _, err := cliupdate.Compare(c.version, c.version); err != nil {
		return err
	}
	if op == "init" {
		m := sol.Manifest{ID: c.id, Name: c.id, Version: c.version, Exec: c.exe, Updates: c.source()}
		if c.pkg != "" || c.cert != "" {
			if c.exe != "" || !apkPackage.MatchString(c.pkg) || c.cert == "" {
				return errors.New("Android requires --package and --cert only")
			}
			m.Exec = "external:android:" + c.pkg
			m.Updates.Format, m.Updates.Package, m.Updates.Cert = "apk", c.pkg, c.cert
		} else if strings.HasPrefix(m.Exec, "external") {
			return errors.New("use --package for Android")
		}
		if example {
			if c.pkg != "" {
				return errors.New("--example requires a desktop executable")
			}
			m.Actions = []sol.ActionSpec{{Name: c.id + ".version", Effect: sol.EffectRead, Input: &sol.Schema{Type: "object"}}}
		}
		if err := validate(&m, ""); err != nil {
			return err
		}
		return create(c.out, func(w io.Writer) error { enc := json.NewEncoder(w); enc.SetIndent("", "  "); return enc.Encode(m) })
	}
	return c.release(op, pin)
}

func (c options) source() *sol.UpdateSource {
	u := &sol.UpdateSource{Method: "sol-channel", Format: "sol-app", Publisher: c.publisher}
	if c.repository != "" {
		u.Method = "github-channel"
		u.Repository = c.repository
	}
	return u
}

func validate(m *sol.Manifest, dir string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	return new(apphost.Host).Validate(m, dir)
}

// Publish only complete outputs, with no overwrite even under parallel builds.
func create(out string, write func(io.Writer) error) error {
	if out == "" {
		return errors.New("--out required")
	}
	f, err := os.CreateTemp(filepath.Dir(out), ".solpublish-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), out)
}

func readRecord(path, app string, pin identity.Ref) (identity.Release, error) {
	f, err := os.Open(path)
	if err != nil {
		return identity.Release{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, identity.MaxReleaseSize+1))
	if err != nil {
		return identity.Release{}, err
	}
	r, err := identity.ParseRelease(b)
	if err != nil || r.App != app || r.VerifyFrom(pin) != nil {
		return identity.Release{}, errors.New("invalid record, app or publisher")
	}
	return r, nil
}

func (c options) release(op string, pin identity.Ref) error {
	if c.first == (c.previous != "") || len(c.files) == 0 || len(c.files) > identity.MaxArtifacts {
		return errors.New("require --artifact and either --first or --previous")
	}
	var prev identity.Release
	var err error
	if !c.first {
		prev, err = readRecord(c.previous, c.id, pin)
		if err != nil {
			return err
		}
		if c.repository != "" {
			for _, a := range prev.Artifacts {
				if len(a.Mirrors) != 1 || !strings.HasPrefix(a.Mirrors[0], githubAssets(c.repository, prev.Version)) || !assetName.MatchString(strings.TrimPrefix(a.Mirrors[0], githubAssets(c.repository, prev.Version))) {
					return errors.New("previous release does not match repository")
				}
			}
		}
		if cmp, err := cliupdate.Compare(c.version, prev.Version); err != nil || cmp <= 0 {
			return errors.New("version must advance")
		}
	}
	notes := ""
	if c.noDataFrom != "" {
		if c.first || c.noDataFrom != prev.Version {
			return errors.New("--no-data-change-from must name the exact verified previous version")
		}
		notes = "Sol-No-Data-Change-From: " + prev.Version
	}
	var r identity.Release
	if op == "verify" {
		r, err = readRecord(c.record, c.id, pin)
		if err != nil {
			return err
		}
		if r.Notes != notes {
			return errors.New("unexpected release notes or data compatibility declaration")
		}
		if r.Version != c.version || r.Seq <= prev.Seq || len(r.Artifacts) != len(c.files) {
			return errors.New("record version, sequence or target count mismatch")
		}
	}
	for platform, mirror := range c.mirrors {
		if c.repository != "" || c.files[platform] == "" || !identity.ValidMirrorURL(mirror) || strings.ContainsAny(mirror, "?#") {
			return errors.New("invalid mirror or unexpected platform")
		}
	}
	var targets []string
	for platform := range c.files {
		targets = append(targets, platform)
	}
	slices.Sort(targets)
	var artifacts []identity.Artifact
	assets := map[string]string{}
	for _, platform := range targets {
		if c.repository != "" {
			name := filepath.Base(c.files[platform])
			if other, ok := assets[name]; ok && other != c.files[platform] {
				return errors.New("different GitHub assets share one filename")
			}
			assets[name] = c.files[platform]
		}
		a, err := c.artifact(platform, prev)
		if err != nil {
			return fmt.Errorf("%s: %w", platform, err)
		}
		if op == "verify" && !slices.ContainsFunc(r.Artifacts, func(b identity.Artifact) bool {
			return b.Platform == a.Platform && b.Kind == a.Kind && b.Size == a.Size && bytes.Equal(a.SHA256, b.SHA256) && slices.Equal(a.Mirrors, b.Mirrors)
		}) {
			return errors.New("artifact identity, digest, size or mirror mismatch")
		}
		artifacts = append(artifacts, a)
	}
	if op == "sign" {
		info, err := os.Lstat(c.key)
		if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return errors.New("expected a private regular --key file (0600)")
		}
		key, err := channels.LoadKey(c.key)
		if err != nil || key.ID() != c.publisher {
			return errors.New("invalid channel key or wrong publisher")
		}
		now := time.Now()
		r = identity.Release{App: c.id, Version: c.version, Notes: notes, Time: uint64(now.Unix()), Seq: identity.NextReleaseSeq(prev.Seq, now), Artifacts: artifacts}
		if r.Seq <= prev.Seq {
			return errors.New("release sequence exhausted")
		}
		if err := r.Sign(key.Private()); err != nil {
			return err
		}
		if err := r.VerifyFrom(pin); err != nil {
			return err
		}
		if err := create(c.out, func(w io.Writer) error { _, err := w.Write(r.Marshal()); return err }); err != nil {
			return err
		}
	}
	fmt.Printf("Verified %s %s, publisher %s, sequence %d\n", r.App, r.Version, c.publisher, r.Seq)
	for _, a := range artifacts {
		fmt.Printf("%s %s %d %s\n", a.Platform, a.Kind, a.Size, a.Hash())
		if c.repository != "" && a.Kind == identity.KindSolApp {
			fmt.Printf("After publication, confirm publisher independently, then on %s:\nsol app bootstrap %s %s %s %s\n", a.Platform, c.id, c.repository, c.publisher, a.Hash())
		}
	}
	return nil
}

func githubAssets(repo, version string) string {
	return "https://github.com/" + repo + "/releases/download/v" + version + "/"
}

var assetName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// Validate a private snapshot, not a filename that may change between hash
// and inspection. Never extract or run a release in the signer's directory.
func snapshot(path, dest string) (identity.Artifact, error) {
	var a identity.Artifact
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > channels.MaxArtifactSize {
		return a, errors.New("expected a regular nonempty artifact up to 512 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return a, err
	}
	defer f.Close()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return a, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, out), io.LimitReader(f, channels.MaxArtifactSize+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil || n != info.Size() {
		return a, errors.New("incomplete artifact")
	}
	a.Size, a.SHA256 = uint64(n), h.Sum(nil)
	return a, nil
}

func (c options) artifact(platform string, prev identity.Release) (identity.Artifact, error) {
	var a identity.Artifact
	dir, err := os.MkdirTemp("", "solpublish-*")
	if err != nil {
		return a, err
	}
	defer os.RemoveAll(dir)
	path := c.files[platform]
	tmp := filepath.Join(dir, "snapshot.apk")
	a, err = snapshot(path, tmp)
	if err != nil {
		return a, err
	}
	a.Platform = platform
	if mirror := c.mirrors[platform]; mirror != "" {
		a.Mirrors = []string{mirror}
	}
	if c.repository != "" {
		name := filepath.Base(path)
		if !assetName.MatchString(name) {
			return a, errors.New("invalid GitHub asset name")
		}
		a.Mirrors = []string{githubAssets(c.repository, c.version) + name}
	}
	if strings.HasPrefix(platform, "android-") {
		a.Kind = identity.KindAPK
		return a, c.android(tmp, platform, prev)
	}
	a.Kind = identity.KindSolApp
	f, err := os.Open(tmp)
	if err != nil {
		return a, err
	}
	defer f.Close()
	root, err := channels.Unpack(f, filepath.Join(dir, "app"))
	if err != nil {
		return a, err
	}
	m, err := manifestFile(filepath.Join(root, "app.json"))
	if err != nil {
		return a, err
	}
	if m.ID != c.id || m.Version != c.version || m.Updates == nil || *m.Updates != *c.source() {
		return a, errors.New("manifest must match expected app, version, source and publisher")
	}
	if err := validate(m, root); err != nil {
		return a, err
	}
	// Require exactly the canonical package to reject ambiguous duplicate,
	// hidden or trailing data, and verify executable permissions were retained.
	h := sha256.New()
	if err := publish.Pack(h, root); err != nil {
		return a, err
	}
	if !bytes.Equal(h.Sum(nil), a.SHA256) {
		return a, errors.New("noncanonical package: rebuild with solpublish pack")
	}
	if err := checkPlatform(filepath.Join(root, m.Exec), platform); err != nil {
		return a, err
	}
	return a, nil
}

func manifestFile(path string) (*sol.Manifest, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, errors.New("expected a regular manifest up to 1 MiB")
	}
	return sol.LoadManifest(path)
}

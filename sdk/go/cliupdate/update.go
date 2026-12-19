// Package cliupdate updates personal CLI installations on explicit local request.
// It never installs an app bundle, restarts a process or contacts a peer.
package cliupdate

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/identity"
)

const origin = "https://github.com/apv022/"

// SolPublisher is the pinned desktop Sol channel fingerprint.
const SolPublisher = "r2fqnx24uc3nfasntfv3cramdehlt5e7dl4ao5uvaeql4wdumz2q"

// RaygentPublisher is the pinned Raygent channel fingerprint.
const RaygentPublisher = "f4mejrgcmxktd4i4bui35wdjwrwnt566ilmsrtk73dxmtkpazyza"
const platform = runtime.GOOS + "-" + runtime.GOARCH

var stable = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Compare rejects development builds, prereleases and ambiguous version numbers.
func Compare(candidate, current string) (int, error) {
	if !stable.MatchString(candidate) || !stable.MatchString(current) {
		return 0, errors.New("requires stable x.y.z releases; use the original build or package manager")
	}
	a, b := strings.Split(candidate, "."), strings.Split(current, ".")
	result := 0
	for i := range a {
		x, e := strconv.ParseUint(a[i], 10, 32)
		y, f := strconv.ParseUint(b[i], 10, 32)
		if e != nil || f != nil {
			return 0, errors.New("invalid release number")
		}
		if result == 0 && x != y {
			result = 1
			if x < y {
				result = -1
			}
		}
	}
	return result, nil
}

type source struct{ repo, pin, workflow string }

func official(name string) (source, error) {
	switch name {
	case "sol":
		return source{repo: name, pin: SolPublisher}, nil
	case "raygent":
		return source{repo: name, pin: RaygentPublisher}, nil
	case "ares":
		return source{repo: name, workflow: "android-release.yml"}, nil
	case "raytube":
		if runtime.GOOS == "linux" {
			return source{repo: "Raytube", workflow: "desktop-release.yml"}, nil
		}
	}
	return source{}, errors.New("unsupported CLI or platform")
}

var client = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) > 8 {
		return errors.New("unsafe download redirect")
	}
	return nil
}}

func download(ctx context.Context, url string, limit int64, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cache-Control", "no-cache")
	res, err := client.Do(req)
	if err != nil {
		return errors.New("cannot reach release service")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("release download: HTTP %d", res.StatusCode)
	}
	n, err := io.Copy(w, io.LimitReader(res.Body, limit+1))
	if err != nil || n > limit || n == 0 {
		return errors.New("invalid or incomplete release download")
	}
	return nil
}

type offer struct {
	version  string
	artifact identity.Artifact
}

func (s source) latest(ctx context.Context) (offer, error) {
	if s.workflow != "" {
		return s.attestedLatest(ctx)
	}
	var buf strings.Builder
	if err := download(ctx, origin+s.repo+"/releases/latest/download/sol-channel.bin", identity.MaxReleaseSize, &buf); err != nil {
		return offer{}, err
	}
	r, err := identity.ParseRelease([]byte(buf.String()))
	key, e := identity.ParseID(s.pin)
	if err != nil || e != nil || r.App != s.repo || r.VerifyFrom(key) != nil {
		return offer{}, errors.New("invalid release or publisher signature")
	}
	file := s.repo + "-" + platform
	kind := platform
	if s.repo == "raygent" {
		kind = "checksums"
		file = "SHA256SUMS"
	}
	for _, a := range r.Artifacts {
		if a.Kind == identity.KindSolApp && a.Platform == kind && a.Size > 0 && a.Size <= channels.MaxArtifactSize && len(a.Mirrors) == 1 && a.Mirrors[0] == origin+s.repo+"/releases/download/v"+r.Version+"/"+file {
			return offer{r.Version, a}, nil
		}
	}
	return offer{}, fmt.Errorf("no signed artifact for %s", platform)
}

func (s source) fetch(ctx context.Context, o offer, dir string) (string, error) {
	if s.workflow != "" {
		return s.attestedBinary(ctx, o.version, dir)
	}
	b, err := channels.OpenBlobs(dir)
	if err != nil {
		return "", err
	}
	a := o.artifact
	if s.repo == "raygent" && a.Size > 1<<20 {
		return "", errors.New("oversized checksums")
	}
	if err = b.Fetch(ctx, client, a.Mirrors[0], a.Hash(), int64(a.Size)); err != nil {
		return "", err
	}
	if s.repo == "sol" {
		return b.Path(a.Hash()), nil
	}
	// The raw CLI is distinct from the voice-equipped Sol app archive.
	data, err := os.ReadFile(b.Path(a.Hash()))
	if err != nil {
		return "", err
	}
	name := "raygent-" + platform
	hash := ""
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			if hash != "" || !channels.ValidHash(fields[0]) {
				return "", errors.New("ambiguous signed checksum")
			}
			hash = fields[0]
		}
	}
	if hash == "" {
		return "", errors.New("no signed checksum for " + name)
	}
	if err = save(ctx, origin+s.repo+"/releases/download/v"+o.version+"/"+name, b.Path(hash), channels.MaxArtifactSize); err != nil {
		return "", err
	}
	info, err := os.Stat(b.Path(hash))
	if err != nil {
		return "", err
	}
	if !b.Verify(hash, info.Size()) {
		return "", channels.ErrTampered
	}
	return b.Path(hash), nil
}

func validate(ctx context.Context, path, name, version string) error {
	b, err := buildinfo.ReadFile(path)
	if err != nil || b.Path != "github.com/apv022/"+name+"/cmd/"+name {
		return errors.New("wrong CLI binary")
	}
	settings := map[string]string{}
	for _, kv := range b.Settings {
		settings[kv.Key] = kv.Value
	}
	if settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH {
		return errors.New("wrong binary platform")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := []string{"version"}
	want := name + " " + version
	if name == "ares" || name == "raytube" {
		args = append(args, "--json")
		want = fmt.Sprintf(`{"version":"%s"}`, version)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"HOME=" + filepath.Dir(path), "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != want {
		return errors.New("candidate version check failed")
	}
	return nil
}

// Run updates only the executable invoked, keeping its predecessor beside it.
func Run(ctx context.Context, name, current string, args []string, out io.Writer) error {
	check := len(args) == 1 && args[0] == "--check"
	if len(args) > 0 && !check {
		return fmt.Errorf("usage: %s update [--check]", name)
	}
	s, err := official(name)
	if err != nil {
		return err
	}
	if _, err = Compare(current, current); err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".local", "bin")
	if name == "sol" || name == "raygent" {
		if alt := os.Getenv(strings.ToUpper(name) + "_BIN_DIR"); alt != "" {
			dir = alt
		}
	}
	if !filepath.IsAbs(dir) || path != filepath.Join(dir, name) || os.Getenv("SOL_APP_TOKEN") != "" || os.Getenv("SOL_API") != "" {
		return errors.New("only personal installer binaries can update here; use Sol for managed apps or the original package manager")
	}
	if _, err := os.Lstat(filepath.Join(dir, "app.json")); !os.IsNotExist(err) {
		return errors.New("refusing to replace a managed app executable")
	}
	lock, err := lockImage(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	o, err := s.latest(ctx)
	if err != nil {
		return err
	}
	cmp, err := Compare(o.version, current)
	if err != nil {
		return err
	}
	if cmp < 0 {
		return fmt.Errorf("refusing downgrade from %s to %s", current, o.version)
	}
	if cmp == 0 {
		fmt.Fprintf(out, "%s %s is up to date\n", name, current)
		return nil
	}
	work, err := os.MkdirTemp(dir, "."+name+"-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	next, err := s.fetch(ctx, o, work)
	if err != nil {
		return err
	}
	if err = os.Chmod(next, 0700); err != nil {
		return err
	}
	if err = validate(ctx, next, name, o.version); err != nil {
		return err
	}
	if check {
		fmt.Fprintf(out, "%s %s available (installed %s), verified without replacing\n", name, o.version, current)
		return nil
	}
	if err = replace(ctx, lock, path, next); err != nil {
		return err
	}
	fmt.Fprintf(out, "Updated %s %s to %s. Previous binary: %s.previous\n", name, current, o.version, path)
	if name == "sol" {
		fmt.Fprintln(out, "Run sol restart when ready. Sol SSH may disconnect. On Linux reauthorize System routing in Devices if required.")
	} else {
		fmt.Fprintln(out, "Restart running CLI sessions. The Sol-managed app is separate and unchanged.")
	}
	return nil
}

package cliupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/apv022/sol/internal/channels"
)

func (s source) gh(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("gh %s failed; check network, GitHub CLI authentication and attestation support", args[0])
	}
	return strings.TrimSpace(string(data)), nil
}

func (s source) attestedLatest(ctx context.Context) (offer, error) {
	tag, err := s.gh(ctx, "release", "view", "--repo", "apv022/"+s.repo, "--json", "isDraft,isPrerelease,tagName", "--jq", "select(.isDraft == false and .isPrerelease == false).tagName")
	if err != nil {
		return offer{}, err
	}
	if !strings.HasPrefix(tag, "v") {
		return offer{}, errors.New("missing stable tag")
	}
	return offer{version: tag[1:]}, nil
}

// inlineBundle uses the digest-indexed GitHub API instead of relying on
// temporary blob-storage links. This only supplies evidence. The caller
// still verifies the artifact, workflow identity and tagged source commit.
func (s source) inlineBundle(ctx context.Context, path, dest string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	endpoint := fmt.Sprintf("repos/apv022/%s/attestations/sha256:%x", s.repo, h.Sum(nil))
	data, err := s.gh(ctx, "api", endpoint, "--jq", ".attestations[].bundle | select(. != null)")
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > 8<<20 {
		return errors.New("missing or oversized GitHub attestation bundle")
	}
	return os.WriteFile(dest, []byte(data+"\n"), 0600)
}

func save(ctx context.Context, url, path string, limit int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = download(ctx, url, limit, f)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// Follow the official installers' workflow identities. Pin the release commit
// as well, and never execute the archive or unpack its paths.
func (s source) attestedBinary(ctx context.Context, v, dir string) (string, error) {
	name := strings.ToLower(s.repo)
	repo := "apv022/" + s.repo
	tag := "v" + v
	commit, err := s.gh(ctx, "api", "repos/"+repo+"/commits/"+tag, "--jq", ".sha")
	if err != nil {
		return "", err
	}
	if !regexp.MustCompile("^[a-f0-9]{40}$").MatchString(commit) {
		return "", errors.New("invalid release commit")
	}
	base := origin + s.repo + "/releases/download/" + tag + "/"
	asset := name + "-" + platform + ".tar.gz"
	path := filepath.Join(dir, asset)
	if err = save(ctx, base+asset, path, channels.MaxArtifactSize); err != nil {
		return "", err
	}
	args := []string{"attestation", "verify", path, "--repo", repo, "--deny-self-hosted-runners", "--source-digest", commit, "--cert-identity", "https://github.com/" + repo + "/.github/workflows/" + s.workflow + "@refs/heads/master"}
	if name == "raytube" {
		bundle := filepath.Join(dir, "raytube-linux.sigstore.json")
		if err = save(ctx, base+filepath.Base(bundle), bundle, 8<<20); err != nil {
			return "", err
		}
		args = append(args, "--bundle", bundle)
	} else {
		bundle := filepath.Join(dir, "ares.sigstore.json")
		if err = s.inlineBundle(ctx, path, bundle); err != nil {
			return "", err
		}
		args = append(args, "--bundle", bundle)
	}
	if _, err = s.gh(ctx, args...); err != nil {
		return "", fmt.Errorf("official build attestation not verified: %w", err)
	}
	return extract(path, name, v)
}

func extract(path, name, v string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer z.Close()
	tr := tar.NewReader(z)
	binary := filepath.Join(filepath.Dir(path), name)
	want := map[string]int64{name: channels.MaxArtifactSize, "app.json": 1 << 20, "icon.svg": 1 << 20}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > want[h.Name] {
			return "", errors.New("unexpected archive entry")
		}
		delete(want, h.Name)
		switch h.Name {
		case name:
			out, err := os.OpenFile(binary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return "", err
			}
			_, err = io.Copy(out, tr)
			if e := out.Close(); err == nil {
				err = e
			}
			if err != nil {
				return "", err
			}
		case "app.json":
			data, err := io.ReadAll(tr)
			var m struct{ ID, Version, Exec string }
			if err != nil || json.Unmarshal(data, &m) != nil || m.ID != name || m.Exec != name || m.Version != v {
				return "", errors.New("wrong app manifest")
			}
		}
	}
	if len(want) != 0 {
		return "", errors.New("incomplete app archive")
	}
	return binary, nil
}

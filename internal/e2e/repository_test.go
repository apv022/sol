package e2e

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/internal/channels"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/faultnet"
	"github.com/apv022/sol/internal/identity"
)

type repositoryMirror func(*http.Request) (*http.Response, error)

func (f repositoryMirror) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// An owner checks on the host, then reviews and applies on a different
// device. Reading the directory must never contact the public repository.
func TestHostedRepositoryUpdate(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	must(err)
	t.Setenv("CHANNEL_TEST_BINARY", exe)
	key, err := channels.NewKey("fixture")
	must(err)
	const repo = "independent/sundial"
	const base = "https://github.com/" + repo + "/releases/"
	var latest atomic.Int32
	var gets atomic.Int32
	assets := map[string][]byte{}
	for i, v := range []string{"1.0.0", "2.0.0"} {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, f := range []tarFile{
			{"app.json", fmt.Sprintf(`{"id":"sundial","name":"Sundial","version":%q,"exec":"run","ui":"/","paired_ui":true,"updates":{"method":"github-channel","format":"sol-app","repository":%q,"publisher":%q},"scopes":[]}`, v, repo, key.ID())},
			{"run", "#!/bin/sh\nexec \"$CHANNEL_TEST_BINARY\" -test.run '^TestChannelDemoProcess$'\n"},
			{"VERSION", v},
		} {
			must(tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0755, Size: int64(len(f.body))}))
			_, err := io.WriteString(tw, f.body)
			must(err)
		}
		must(tw.Close())
		path := base + "download/v" + v + "/sundial.tar"
		assets[path] = buf.Bytes()
		sum := sha256.Sum256(buf.Bytes())
		r := identity.Release{App: "sundial", Version: v, Seq: uint64(i + 1), Time: uint64(time.Now().Unix()), Notes: "Sol-No-Data-Change-From: 1.0.0", Artifacts: []identity.Artifact{{Platform: sold.ThisPlatform, Kind: identity.KindSolApp, SHA256: sum[:], Size: uint64(buf.Len()), Mirrors: []string{path}}}}
		must(r.Sign(key.Private()))
		assets[fmt.Sprint(i)] = r.Marshal()
	}
	mirror := &http.Client{Transport: repositoryMirror(func(req *http.Request) (*http.Response, error) {
		gets.Add(1)
		url := req.URL.String()
		if url == base+"latest/download/sol-channel.bin" {
			url = fmt.Sprint(latest.Load())
		}
		data, ok := assets[url]
		if !ok {
			return nil, fmt.Errorf("unknown asset")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
	})}
	p := faultnet.NewFakeTor(t.TempDir()).Provider()
	owner := startChanNode(t, p, http.DefaultClient, sold.InitOptions{Name: "Tester", Device: "Tablet"}, nil)
	host := startChanNode(t, p, mirror, sold.InitOptions{Join: true, Device: "Station"}, owner)
	waitSession(t, owner, host)
	waitSession(t, host, owner)
	c, err := sold.Connect(host.Dir())
	must(err)
	must(c.Do(t.Context(), "POST", "/admin/v1/updates/bootstrap/sundial", sold.Bootstrap{Repository: repo, Publisher: key.ID()}, nil))
	latest.Store(1)
	type entry struct {
		ID, Progress string
		Offer        *struct{ Digest string }
	}
	read := func() entry {
		raw, err := act(owner, "sol.apps.hosted", map[string]string{"device": host.DeviceID()})
		must(err)
		var rows []entry
		must(json.Unmarshal(raw, &rows))
		for _, a := range rows {
			if a.ID == "sundial" {
				return a
			}
		}
		return entry{}
	}
	n := gets.Load()
	if row := read(); row.ID == "" || row.Offer != nil || gets.Load() != n {
		t.Fatal("discovery fetched or invented a release", row)
	}
	var out sold.InstalledUpdateResult
	must(c.Do(t.Context(), "POST", "/admin/v1/updates/installed/sundial", sold.InstalledUpdateRequest{Version: "1.0.0", Channel: key.ID(), Mode: "check"}, &out))
	row := read()
	if row.Offer == nil || len(row.Offer.Digest) != 64 {
		t.Fatal(row.Progress, out)
	}
	args := map[string]string{"device": host.DeviceID(), "id": "sundial", "from": "1.0.0", "to": "2.0.0", "channel": key.ID(), "seq": "2", "digest": strings.Repeat("0", 64)}
	if _, err := act(owner, "sol.apps.update-hosted", args); err == nil {
		t.Fatal("wrong offer")
	}
	args["digest"] = row.Offer.Digest
	_, err = act(owner, "sol.apps.update-hosted", args)
	must(err)
	eventually(t, "host update", func() bool { return strings.Contains(read().Progress, "Healthy") })
	if version(host, "sundial") != "2.0.0" || version(owner, "sundial") != "" {
		t.Fatal("wrong update target")
	}
}

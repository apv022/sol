package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/builtins"
	sold "github.com/apv022/sol/internal/daemon"
)

// Exercise the setup endpoint before either pairing or launching Files.
func TestFilesJoinChoice(t *testing.T) {
	for _, mode := range []string{"open", "keep"} {
		t.Run(mode, func(t *testing.T) {
			bi := builtins.All()
			g := newGate()
			src := startGated(t, sold.InitOptions{Name: "Test", Device: "source"}, bi, g)
			eventually(t, "source ready", func() bool { c, _ := call(t, src, "files.status", "{}"); return c == 200 })
			write := func(path string) {
				historyCall(t, src, "files.write", fmt.Sprintf(`{"path":%q,"text":%q}`, path, path))
			}
			write("first.txt")
			write("second.txt")
			write("Notes/local.md")
			link, err := src.Invite(true)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			drive := filepath.Join(dir, "drive")
			cfg := sold.Config{UI: "127.0.0.1:0", Files: drive, Transports: []sold.TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}
			if err := sold.PrepareSetup(dir, cfg, bi); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := sold.RunSetup(t.Context(), sold.SetupOptions{Dir: dir, Token: "test", Device: "computer", Builtins: bi})
				done <- err
			}()
			var url string
			eventually(t, "setup listening", func() bool {
				data, err := os.ReadFile(sold.SetupURLFile(dir))
				url = strings.Split(string(data), "/?")[0]
				return err == nil
			})
			post := func(mode string) int {
				b, _ := json.Marshal(map[string]string{"link": link, "filesMode": mode})
				req, err := http.NewRequestWithContext(t.Context(), "POST", url+"/setup/v1/join", bytes.NewReader(b))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set(sold.SetupHeader, "test")
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				return res.StatusCode
			}
			if post("") != 400 || post("other") != 400 || sold.Initialised(dir) {
				t.Fatal("invalid mode initialized device")
			}
			if status := post(mode); status != 200 {
				t.Fatal(status)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if c, err := sold.LoadConfig(dir); err != nil || c.FilesMode != mode {
				t.Fatal("choice missing before daemon start")
			}
			start := func() *sold.Daemon {
				d, err := sold.Start(sold.Options{Dir: dir, Builtins: bi, InProcessApps: true, Log: slog.New(slog.DiscardHandler), SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil }})
				if err != nil {
					t.Fatal(err)
				}
				return d
			}
			dst := start()
			defer func() { dst.Close() }()
			if _, _, err := dst.Pair(t.Context(), link); err != nil {
				t.Fatal(err)
			}
			listing := func(name string) bool {
				c, b := call(t, dst, "files.list", `{"path":"/"}`)
				return c == 200 && strings.Contains(b, name)
			}
			local := func(p string) bool { b, e := os.ReadFile(filepath.Join(drive, p)); return e == nil && string(b) == p }
			has := func(p string) bool {
				h := historyCall(t, dst, "files.read", fmt.Sprintf(`{"path":%q}`, p))["blob"].(string)
				return dst.Blobs.Has(strings.TrimPrefix(h, "sha256:"))
			}
			eventually(t, "both names and offline Notes", func() bool { return listing("first.txt") && listing("second.txt") && local("Notes/local.md") })
			if mode == "keep" {
				eventually(t, "kept both", func() bool { return local("first.txt") && local("second.txt") })
			} else if has("first.txt") || has("second.txt") {
				t.Fatal("downloaded before open")
			}
			open := func(path string) (int, string) { return ui(t, dst, "files", "GET", "/raw?path="+path, "", "", nil) }
			if c, b := open("first.txt"); c != 200 || b != "first.txt" {
				t.Fatal(c, b)
			}
			if mode == "open" && has("second.txt") {
				t.Fatal("opening one fetched another")
			}
			if err := dst.Close(); err != nil {
				t.Fatal(err)
			}
			dst = start()
			write("third.txt")
			eventually(t, "listing after restart", func() bool { return listing("third.txt") })
			if mode == "keep" {
				eventually(t, "keeps after restart", func() bool { return local("third.txt") })
			} else if has("third.txt") || has("second.txt") {
				t.Fatal("restart fetched unopened files")
			}
			g.set(false)
			if !listing("second.txt") {
				t.Fatal("lost listing offline")
			}
			if c, b := open("first.txt"); c != 200 || b != "first.txt" {
				t.Fatal("cached open offline", c, b)
			}
			if c, _ := open("second.txt"); (c == 200) != (mode == "keep") {
				t.Fatalf("offline second file returned %d", c)
			}
		})
	}
}

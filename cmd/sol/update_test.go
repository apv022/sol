package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/sdk/go/cliupdate"
)

func TestLocalAppUpdate(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer local" {
			t.Error("not local admin")
		}
		switch r.URL.Path {
		case "/admin/v1/updates/check":
			w.Write([]byte(`[{"ID":"sol","Status":"available","Offer":"other"},{"ID":"raygent","Installed":"0.3.1","Available":"0.3.2","Offer":"signed","Status":"available"}]`))
		case "/admin/v1/updates/install":
			var args map[string]string
			if json.NewDecoder(r.Body).Decode(&args) != nil || len(args) != 2 || args["id"] != "raygent" || args["offer"] != "signed" {
				t.Error("wrong offer")
			}
			calls.Add(1)
			w.Write([]byte(`{"Status":"installed"}`))
		default:
			t.Error("unexpected route")
		}
	}))
	defer server.Close()
	put := func(file, value string) {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("api.url", server.URL)
	put("admin.token", "local")
	args := []string{"update", "--app", "raygent", "--dir", dir}
	if run(append(args, "--check")) != nil || calls.Load() != 0 {
		t.Fatal("check wrote state")
	}
	if run(args) != nil || calls.Load() != 1 {
		t.Fatal("install missing")
	}
	put("api.url", "http://192.0.2.1:5555")
	if _, err := daemon.ConnectLocal(dir); err == nil {
		t.Fatal("remote accepted")
	}
	for _, id := range []string{"sol", "files", "unknown"} {
		if run([]string{"update", "--app", id, "--dir", dir}) == nil {
			t.Fatal(id)
		}
	}
}

func TestRejectUnknownCLIFlags(t *testing.T) {
	if run([]string{"update", "--peer", "test"}) == nil {
		t.Fatal("accepted peer")
	}
	if cliupdate.Run(t.Context(), "sol", "dev", nil, os.Stdout) == nil {
		t.Fatal("source build accepted")
	}
}

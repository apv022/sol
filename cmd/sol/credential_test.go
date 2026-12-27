package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/cli"
)

func TestPrivateRelayCredential(t *testing.T) {
	t.Setenv("SOL_AGENT_KEY", "")
	t.Setenv("SOL_APP_TOKEN", "")
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	run := func(code int, args ...string) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if got := credentialCmd(args, &stdout, &stderr); got != code {
			t.Fatalf("exit %d want %d", got, code)
		}
	}
	run(cli.ExitUsage)
	run(cli.ExitUsage, "--output", root, "--as-agent", "agent")
	for _, key := range []string{"SOL_AGENT_KEY", "SOL_APP_TOKEN"} {
		t.Setenv(key, "present")
		run(cli.ExitUsage, "--output", filepath.Join(root, "denied"))
		t.Setenv(key, "")
	}
	if _, err := os.Stat(filepath.Join(root, "denied")); !os.IsNotExist(err) {
		t.Fatal("unauthorized output")
	}
	var previous string
	for _, format := range []string{"text", "json"} {
		dir := filepath.Join(root, format)
		file := filepath.Join(dir, "access")
		args := []string{"--output", dir}
		if format == "json" {
			args = append(args, "--json")
		}
		run(cli.ExitOK, args...)
		for p, mode := range map[string]os.FileMode{dir: 0700, file: 0600} {
			st, err := os.Lstat(p)
			if err != nil || st.Mode().Perm() != mode {
				t.Fatal("private permission mismatch")
			}
		}
		data, err := os.ReadFile(file)
		if err != nil || len(data) != 64 || bytes.Contains(stdout.Bytes(), data) || stderr.Len() != 0 {
			t.Fatal("missing or disclosed credential")
		}
		if _, err := hex.DecodeString(string(data)); err != nil {
			t.Fatal("invalid token encoding")
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		if digest == previous {
			t.Fatal("reused token")
		}
		previous = digest
		if format == "json" {
			var receipt map[string]string
			if json.Unmarshal(stdout.Bytes(), &receipt) != nil || len(receipt) != 2 || receipt["access_hash"] != digest || receipt["token_file"] != file {
				t.Fatal("invalid machine receipt")
			}
		} else if !strings.Contains(stdout.String(), "--access-hash "+digest) || !strings.Contains(stdout.String(), file) {
			t.Fatal("invalid text receipt")
		}
		run(cli.ExitError, args...)
		again, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(data, again) || stdout.Len() != 0 || bytes.Contains(stderr.Bytes(), data) {
			t.Fatal("existing credential changed or disclosed")
		}
	}
	empty := filepath.Join(root, "empty")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(empty, 0700); err != nil {
		t.Fatal(err)
	}
	run(cli.ExitError, "--output", empty)
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	run(cli.ExitError, "--output", link)
	if _, err := os.Stat(filepath.Join(empty, "access")); !os.IsNotExist(err) {
		t.Fatal("wrote through existing directory")
	}
}

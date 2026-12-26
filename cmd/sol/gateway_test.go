package main

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/cli"
	"github.com/apv022/sol/internal/daemon"
)

func TestGatewayCmd(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SOL_DIR", dir)
	t.Setenv("SOL_AGENT_KEY", "")
	if err := daemon.Init(dir, daemon.InitOptions{Name: "A", Device: "host", Config: daemon.Config{UI: "127.0.0.1:0", Files: filepath.Join(dir, "SolDrive"), Transports: []daemon.TransportConfig{{Name: "clearnet", Listen: "127.0.0.1:0"}}}}); err != nil {
		t.Fatal(err)
	}
	d, err := daemon.Start(daemon.Options{Dir: dir, InProcessApps: true, APIOverTCP: true, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, test := range []struct {
		args string
		code int
	}{
		{"--help", cli.ExitOK},
		{"set --help", cli.ExitOK},
		{"status --json", cli.ExitOK},
		{"status --person remote", cli.ExitUsage},
		{"status --as-agent reader", cli.ExitUsage},
		{"set --role edge --url http://example.test", cli.ExitUsage},
		{"set --role edge --dry-run", cli.ExitUsage},
		{"remove --dry-run", cli.ExitUsage},
		{"remove-all", cli.ExitUsage},
	} {
		if got := gatewayCmd(strings.Fields(test.args)); got != test.code {
			t.Fatalf("%s: got exit %d want %d", test.args, got, test.code)
		}
	}
	c, err := daemon.ConnectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if code := cli.Do(t.Context(), c, []string{"sol.gateway.set", "--help"}, nil, &b, &b); code != 0 {
		t.Fatal(b.String())
	}
	if strings.Contains(b.String(), "--person") {
		t.Fatalf("advertised a remote target for a local command: %s", b.String())
	}
	for _, arg := range []string{"--role origin|edge", "--domain", "--confirm", "--peer", "--device", "--prefix", "--mode read|full", "--listen", "--service", "--dry-run", "--json"} {
		if !strings.Contains(b.String(), arg) {
			t.Fatalf("missing %q from generated help: %s", arg, b.String())
		}
	}
}

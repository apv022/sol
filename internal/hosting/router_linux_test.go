package hosting

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) (string, string) {
	t.Helper()
	tool := os.Getenv(name)
	if tool == "" {
		t.Skip("set " + name + " to run the offline router test")
	}
	dir, err := os.MkdirTemp("/tmp", "host-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return tool, dir
}

func TestOfflineTor(t *testing.T) {
	tor, dir := fixture(t, "SOL_TEST_TOR")
	const id = "htest"
	keydir := filepath.Join(dir, "router-keys", id)
	if e := os.MkdirAll(keydir, 0700); e != nil {
		t.Fatal(e)
	}
	address := ""
	for range 2 {
		p, e := Plan(dir, id, "onion", address)
		if e != nil {
			t.Fatal(e)
		}
		_, conf, ok := strings.Cut(p.Instructions, "directory):\n")
		if !ok {
			t.Fatal("missing torrc")
		}
		path := filepath.Join(dir, "torrc")
		if e := os.WriteFile(path, []byte("DisableNetwork 1\nSocksPort 0\nDataDirectory "+dir+"/state\n"+conf+"\n"), 0600); e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		if b, err := exec.CommandContext(ctx, tor, "-f", path, "--verify-config").CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", err, b)
		}
		var logs bytes.Buffer
		cmd := exec.CommandContext(ctx, tor, "-f", path)
		cmd.Stdout = &logs
		cmd.Stderr = &logs
		if e := cmd.Start(); e != nil {
			t.Fatal(e)
		}
		var current string
		for ctx.Err() == nil {
			b, _ := os.ReadFile(filepath.Join(keydir, "hostname"))
			current = strings.TrimSpace(string(b))
			if current != "" {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		// The key files can appear before Tor installs its signal handlers.
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		if current == "" || !validAddress("onion", current) || address != "" && current != address || ctx.Err() != nil || cmd.ProcessState.ExitCode() != -1 {
			t.Fatalf("identity check: %v %s", err, &logs)
		}
		address = current
		if e := os.Remove(filepath.Join(keydir, "hostname")); e != nil {
			t.Fatal(e)
		} // force restart to re-derive the public name
	}
}

func TestOfflineI2PBridge(t *testing.T) {
	tool, dir := fixture(t, "SOL_TEST_SOCAT")
	p, e := Plan(dir, "htest", "i2p", i2p)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Dir(p.Socket), 0700); e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("unix", p.Socket)
	if e != nil {
		t.Fatal(e)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Host+r.URL.Path) })}
	defer server.Close()
	go server.Serve(ln)
	_, tail, _ := strings.Cut(p.Instructions, "\nsocat ")
	line, _, _ := strings.Cut(tail, "\n")
	_, tail, _ = strings.Cut(tail, "\nhost = ")
	host, tail, _ := strings.Cut(tail, "\nport = ")
	port, _, _ := strings.Cut(tail, "\n")
	if !net.ParseIP(host).IsLoopback() || port == "" {
		t.Fatal(host, port)
	}
	endpoint := net.JoinHostPort(host, port)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, strings.Fields(line)...)
	cmd.Stderr = os.Stderr
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	dial := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}
	tr := &http.Transport{DialContext: dial.DialContext, DisableKeepAlives: true}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+endpoint+"/sample", nil)
	req.Host = i2p
	for ctx.Err() == nil {
		res, err := tr.RoundTrip(req.Clone(ctx))
		if err != nil {
			time.Sleep(30 * time.Millisecond)
			continue
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(b) != i2p+"/sample" {
			t.Fatal("host or path changed")
		}
		if err := exec.CommandContext(ctx, tool, strings.Fields(line)...).Run(); err == nil || ctx.Err() != nil {
			t.Fatal("bridge did not refuse occupied port")
		}
		return
	}
	t.Fatal("no bridge response")
}

//go:build linux && !android

package main

import (
	"bytes"
	"github.com/apv022/sol/internal/daemon"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func TestAnchorPreview(t *testing.T) {
	if anchorVersion("older-build") == nil || anchorVersion("") == nil || anchorVersion(daemon.Version) != nil {
		t.Fatal("version gate")
	}
	for _, s := range []string{"", "\n", "Y\n", "apply\n", "APPLY"} {
		if anchorConsent(strings.NewReader(s), io.Discard) {
			t.Fatalf("accepted %q", s)
		}
	}
	if !anchorConsent(strings.NewReader("APPLY\n"), io.Discard) {
		t.Fatal("consent")
	}
	c := anchorChecks{tun: true, ip: true, nft: true, v4: "0", v6: "1"}
	if _, err := c.plan(io.Discard); err == nil {
		t.Fatal("missing role")
	}
	c.role = true
	var buf bytes.Buffer
	if ok, err := c.plan(&buf); !ok || err != nil || !strings.Contains(buf.String(), "net.ipv4.ip_forward=1") || strings.Contains(buf.String(), "net.ipv6.conf.all.forwarding=1") {
		t.Fatal(buf.String(), err)
	}
	c.v4 = "1"
	c.capable = true
	if ok, err := c.plan(io.Discard); ok || err != nil {
		t.Fatal("unnecessary change")
	}
	c.nft = false
	if _, err := c.plan(io.Discard); err == nil {
		t.Fatal("missing nft")
	}
}

func TestAnchorSessionRollback(t *testing.T) {
	script := "__name__='test'\n" + anchorHelper + `
state = dict(zip(flags, ["0","0"]))
read = state.__getitem__
write = state.__setitem__
def running():
    assert list(state.values()) == ["1","1"]
    return 0
assert supervise(["0","0"],running)==0
assert list(state.values())==["0","0"]
def deny(k,v):
    if k == flags[1]: raise PermissionError()
    state[k]=v
write=deny
try: supervise(["0","0"],running)
except PermissionError: pass
else: raise AssertionError("ignored permission failure")
assert list(state.values())==["0","0"]
state[flags[1]]="1"
try: supervise(["0","0"],running)
except RuntimeError: pass
else: raise AssertionError("accepted stale preview")
write=state.__setitem__
def crash(): raise OSError("launch failed")
try: supervise(["0","1"],crash)
except OSError: pass
else: raise AssertionError("ignored crash")
assert list(state.values())==["0","1"]
`
	if out, err := exec.Command("python3", "-I", "-S", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
}

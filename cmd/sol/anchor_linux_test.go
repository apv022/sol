//go:build linux && !android

package main

import (
	"bytes"
	"github.com/apv022/sol/internal/daemon"
	"io"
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
	if _, err := c.plan(io.Discard); err == nil {
		t.Fatal("missing network service")
	}
	c.capable = true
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

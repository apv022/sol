package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/daemon"
)

// --transport is repeatable and comma-separated; none means the daemon's defaults; --listen
// applies to every listening transport; unknown names are refused.
func TestTransportConfigs(t *testing.T) {
	if tcs, err := transportConfigs(nil, ""); err != nil || tcs != nil {
		t.Fatalf("no flags: %+v %v", tcs, err)
	}
	tcs, err := transportConfigs([]string{"wg,direct", "tor", "wg"}, "0.0.0.0:7700")
	if err != nil || len(tcs) != 3 {
		t.Fatalf("%+v %v", tcs, err)
	}
	for _, tc := range tcs {
		want := "0.0.0.0:7700"
		if tc.Name == "tor" {
			want = ""
		}
		if tc.Listen != want {
			t.Fatalf("%s listens on %q", tc.Name, tc.Listen)
		}
	}
	tcs, err = transportConfigs([]string{"direct"}, "")
	if err != nil || len(tcs) != 1 || !strings.HasPrefix(tcs[0].Listen, "0.0.0.0:") {
		t.Fatalf("direct alone: %+v %v", tcs, err)
	}
	if _, err := transportConfigs([]string{"carrier-pigeon"}, ""); err == nil {
		t.Fatal("an unknown transport was accepted")
	}
}

func TestAdvertiseDirect(t *testing.T) {
	const public = "203.0.113.50:7744"
	const listen = "0.0.0.0:7700"
	for _, addr := range []string{
		"", "0.1.2.3:443", "240.0.0.1:443", "vm.example:443",
		"203.0.113.50", "203.0.113.50:0", "203.0.113.50:65536", "203.0.113.50:00443", "203.0.113.50:+443",
		"127.0.0.1:443", "169.254.169.254:80", "224.0.0.1:443", "255.255.255.255:443", "0.0.0.0:443",
		"[::1]:443", "[::]:443", "[ff02::1]:443", "[2001:db8::1%eth0]:443", "[::ffff:203.0.113.50]:7744",
	} {
		if _, err := transportConfigs([]string{"direct"}, listen, addr); err == nil {
			t.Errorf("advertised invalid candidate %q", addr)
		}
	}
	if _, err := transportConfigs([]string{"direct"}, listen, public, public); err == nil {
		t.Fatal("multiple overrides")
	}
	for _, names := range [][]string{nil, {"wg,tor"}, {""}} {
		if _, err := transportConfigs(names, listen, public); err == nil {
			t.Errorf("implicit direct selection %q", names)
		}
	}
	if _, err := transportConfigs([]string{"direct"}, listen, "[2001:0DB8::1]:7744"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := run([]string{"init", "--name", "gateway", "--dir", dir, "--transport", "wg,direct", "--listen", listen, "--advertise-direct", public, "--files", filepath.Join(dir, "files")}); err != nil {
		t.Fatal(err)
	}
	config, err := daemon.LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	tc := config.Transports
	if len(tc) != 2 || tc[0].Name != "wg" || len(tc[0].Advertise) != 0 || tc[1].Name != "direct" || tc[1].Listen != listen || !slices.Equal(tc[1].Advertise, []string{public}) {
		t.Fatalf("changed transport binding %+v", tc)
	}
}

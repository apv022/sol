package daemon

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSolnetDirectory: off by default, opt-in persists across a restart, the address and name
// are stable and inside the person's /48, and resolve finds a device by name, address or ID.
func TestSolnetDirectory(t *testing.T) {
	d := testDaemon(t)
	on := true
	if st := d.solnetStatus(); st.Enabled || len(st.Devices) != 0 || st.Routing != "off" {
		t.Fatalf("default status = %+v, want off and not routing", st)
	}
	if _, err := d.resolveSolnet("anything"); err == nil {
		t.Fatal("resolve worked with Solnet off")
	}
	if res, err := d.setSolnet(&on, nil, nil, true); err != nil || d.solnetStatus().Enabled {
		t.Fatalf("dry run changed state: %v %v", res, err)
	}
	if _, err := d.setSolnet(&on, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	st := d.solnetStatus()
	if !st.Enabled || len(st.Devices) != 1 || st.Routing != "user" || st.Address != st.Devices[0].Address {
		t.Fatalf("enabled status = %+v", st)
	}
	me := st.Devices[0]
	prefix := netip.MustParsePrefix(st.Prefix)
	addr := netip.MustParseAddr(me.Address)
	if prefix.Bits() != 48 || !prefix.Contains(addr) || addr.As16()[0] != 0xfd || !me.This || !me.Online || !me.Reachable {
		t.Fatalf("device %+v not a ULA in %s", me, st.Prefix)
	}
	if !strings.HasSuffix(me.Host, ".sol") || len(strings.TrimSuffix(me.Host, ".sol")) > 63 {
		t.Fatalf("host %q", me.Host)
	}
	for _, q := range []string{me.Host, strings.ToUpper(me.Host) + ".", me.Address, me.ID} {
		if got, err := d.resolveSolnet(q); err != nil || got.ID != me.ID {
			t.Fatalf("resolve %q = %+v, %v", q, got, err)
		}
	}
	if _, err := d.resolveSolnet("nobody.sol"); err == nil {
		t.Fatal("resolved an unknown name")
	}
	dir := d.Dir()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(dir)
	if err != nil || !cfg.Solnet {
		t.Fatalf("opt-in not persisted: %+v %v", cfg.Solnet, err)
	}
}

func TestSolnetHost(t *testing.T) {
	suffix := []byte{0xab, 0xcd}
	for name, want := range map[string]string{
		"APV's Laptop": "apv-s-laptop-abcd.sol",
		"  phone  ":    "phone-abcd.sol",
		"日本":           "device-abcd.sol",
		"":             "device-abcd.sol",
	} {
		if got := solnetHost(name, suffix); got != want {
			t.Errorf("solnetHost(%q) = %q, want %q", name, got, want)
		}
	}
	if got := solnetHost(strings.Repeat("a", 100), make([]byte, 8)); len(strings.TrimSuffix(got, ".sol")) > 63 {
		t.Errorf("label too long: %q", got)
	}
}

func TestSolnetInvalidServiceMetadata(t *testing.T) {
	for _, rows := range []string{`null`, `[{"name":"bad/path","port":80}]`, `[{"name":"x","port":65536}]`, `[{"name":"x","port":0}]`, `[{"name":"x","port":80},{"name":"x","port":81}]`} {
		if got := parseDirectory([]byte(`{"state":"ready","services":` + rows + `}`)); got.State != "unavailable" || len(got.Services) > 0 {
			t.Fatal(got)
		}
	}
}

func TestSolnetAliasHistory(t *testing.T) {
	dir := t.TempDir()
	a := netip.MustParseAddr("fd01::1")
	b := netip.MustParseAddr("fd01::2")
	const first = "homelab-0000000000000001.sol"
	const second = "homelab-0000000000000002.sol"
	names := map[string]netip.Addr{first: a}
	bindAliases(dir, names)
	if names["homelab.sol"] != a {
		t.Fatal(names)
	}
	names = map[string]netip.Addr{first: a, second: b}
	bindAliases(dir, names)
	if _, ok := names["homelab.sol"]; ok || names[first] != a || names[second] != b {
		t.Fatal(names)
	}
	names = map[string]netip.Addr{"solarae-0000000000000001.sol": a, second: b}
	bindAliases(dir, names)
	if _, ok := names["homelab.sol"]; ok || names["solarae.sol"] != a {
		t.Fatal(names)
	}
}

func TestDirectoryRequestFailure(t *testing.T) {
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"deadline", expired, "timeout"},
		{"canceled", canceled, "unavailable"},
		{"other", context.Background(), "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := directoryRequestFailure(tc.ctx); got.State != tc.want || got.Manage || len(got.Services) != 0 {
				t.Fatalf("got %+v, want %s with no services or permission", got, tc.want)
			}
		})
	}
}

func TestPersistentSiteOwner(t *testing.T) {
	dir := t.TempDir()
	const host = "studio.lab.sol"
	original := siteOwner{Device: "peer", Name: "studio", Port: 8899}
	if !(&Daemon{dir: dir}).reserveSite(host, original) {
		t.Fatal("first reservation")
	}
	d := &Daemon{dir: dir}
	if !d.reserveSite(host, original) {
		t.Fatal("lost reservation")
	}
	for _, other := range []siteOwner{{"new", "studio", 8899}, {"peer", "renamed", 8899}, {"peer", "studio", 9090}, {"peer", "studio", 0}} {
		if d.reserveSite(host, other) {
			t.Fatalf("origin transferred to %+v", other)
		}
	}
	if !d.reserveSite("studio.apps.lab.sol", siteOwner{"peer", "studio", 0}) {
		t.Fatal("app namespace")
	}
	if err := os.WriteFile(filepath.Join(dir, "solnet-sites.json"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if d.reserveSite(host, original) {
		t.Fatal("ignored corrupt ledger")
	}
}

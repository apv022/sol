//go:build linux && !android

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testNetworkPayload(t *testing.T, extra string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	names := append([]string{"VERSION", "sol-netd", "TAILSCALE-LICENSE", "LINUX_NETWORK.md"}, networkUnits...)
	if extra != "" {
		names = append(names, extra)
	}
	for _, n := range names {
		v := []byte("0.3.25\n")
		mode := int64(0644)
		if n == "sol-netd" {
			v = make([]byte, 64)
			copy(v, "\x7fELF\x02\x01")
			binary.LittleEndian.PutUint16(v[18:], 62)
			mode = 0755
		}
		if err := w.WriteHeader(&tar.Header{Name: n, Mode: mode, Size: int64(len(v))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestNetworkInstallPayload(t *testing.T) {
	data := testNetworkPayload(t, "")
	if _, err := networkPayload(data, "0.3.25", "amd64"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		data          []byte
		version, arch string
	}{
		{nil, "0.3.25", "amd64"}, {data, "0.3.24", "amd64"}, {data, "0.3.25", "arm64"},
		{testNetworkPayload(t, "../override"), "0.3.25", "amd64"}, {testNetworkPayload(t, "VERSION"), "0.3.25", "amd64"},
		{data[:len(data)-1], "0.3.25", "amd64"},
	} {
		if _, err := networkPayload(test.data, test.version, test.arch); err == nil {
			t.Fatal("accepted incorrect package")
		}
	}
}
func TestNetworkInstallUnits(t *testing.T) {
	for _, role := range []string{"client", "anchor"} {
		p := installPlan{UID: "1000", Role: role, Dir: "/home/user/.local/share/sol"}
		for _, unit := range networkUnits {
			b, e := os.ReadFile(filepath.Join("../../packaging/systemd", unit))
			if e != nil {
				t.Fatal(e)
			}
			body := string(p.renderUnit(unit, b))
			if strings.Contains(body, "/usr/bin/sol") || strings.Contains(body, "/usr/libexec/sol-netd") || !strings.Contains(p.unit(unit), "@1000.") {
				t.Fatal(body)
			}
			switch unit {
			case "sol-managed@.service":
				for _, s := range []string{"User=%i\n", "NoNewPrivileges=yes\n", "CapabilityBoundingSet=\n", "ExecStart=" + activeInstall + "/sol run --dir " + p.Dir + "\n"} {
					if !strings.Contains(body, s) {
						t.Fatal(body)
					}
				}
			case "sol-netd@.service":
				expect := "resolved-client"
				if role == "anchor" {
					expect = role
				}
				if !strings.Contains(body, "Environment=SOL_ROLE="+expect+"\n") {
					t.Fatal(body)
				}
			}
		}
	}
	for _, uid := range []string{"0", "-1", "01", "%i", "4294967295"} {
		if _, e := newInstallPlan(uid, "client", "/home/a"); e == nil {
			t.Fatal(uid)
		}
	}
	if _, e := ipForwardingEnabledLinux(false, "../../kernel"); e == nil {
		t.Fatal("invalid interface accepted")
	}
}
func TestNetworkDiagnostics(t *testing.T) {
	data := []byte(`{"nftables":[
 {"chain":{"table":"filter","name":"FORWARD","hook":"forward","policy":"drop"}},
 {"rule":{"table":"sol_exit_solx0","chain":"dns_redirect","expr":[{"counter":{"packets":2}},{"redirect":{}}]}},
 {"rule":{"table":"sol_exit_solx0","chain":"transit","expr":[{"match":{"left":{"payload":{"field":"daddr"}}}},{"counter":{"packets":5}},{"accept":null}]}},
 {"rule":{"table":"sol_exit_solx0","chain":"transit","expr":[{"counter":{"packets":24}},{"accept":null}]}},
 {"rule":{"table":"sol_exit_solx0","chain":"nat_post","expr":[{"counter":{"packets":0}},{"masquerade":null}]}},
 {"rule":{"table":"sol_exit_solx1","chain":"nat_post","expr":[{"masquerade":null}]}},
 {"rule":{"table":"other","chain":"transit","expr":[{"counter":{"packets":999}},{"accept":null}]}}
 ]}`)
	var out bytes.Buffer
	if e := explainCounters(&out, data); e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"default drop", "DNS flows 2", "LAN packets 5", "internet packets 24", "masqueraded flows 0", "return packets 0", "later forward filters", "solx1 has incomplete counters"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestNetworkDiagnosticsAfterTeardown(t *testing.T) {
	data := []byte(`{"nftables":[
 {"rule":{"family":"ip","table":"filter","chain":"FORWARD","comment":"sol_owner_0123456789abcdef12345678_sol_exit_solx1"}},
 {"rule":{"family":"ip","table":"filter","chain":"FORWARD","comment":"foreign_sol_exit_solx1"}}
 ]}`)
	var out bytes.Buffer
	if e := explainCounters(&out, data); e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"IPv4 1, IPv6 0", "Check cleanup", "No active Sol Anchor tables", "before teardown"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

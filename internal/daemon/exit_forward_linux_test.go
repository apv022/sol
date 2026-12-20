package daemon

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestForwardCoexistence(t *testing.T) {
	var objects []forwardObject
	err := json.Unmarshal([]byte(`[
 {"chain":{"family":"ip","table":"filter","name":"FORWARD","hook":"forward","policy":"drop"}},
 {"chain":{"family":"ip6","table":"filter","name":"FORWARD","hook":"forward","policy":"drop"}},
 {"chain":{"family":"inet","table":"other","name":"forward","hook":"forward","policy":"accept"}},
 {"rule":{"family":"ip","table":"filter","chain":"FORWARD","comment":"mine","handle":7}},
 {"rule":{"family":"ip","table":"filter","chain":"FORWARD","comment":"other","handle":8}},
 {"rule":{"family":"ip6","table":"filter","chain":"INPUT","comment":"mine","handle":9}}
 ]`), &objects)
	if err != nil {
		t.Fatal(err)
	}
	a := exitSlotAssignment(0)
	out, err := forwardRules(objects, "mine", "solx0", a)
	if err != nil || strings.Count(out, "add rule ") != 4 || strings.Contains(out, "ct state") || strings.Count(out, `iifname "solx0"`) != 2 || strings.Count(out, `oifname "solx0"`) != 2 || !strings.Contains(out, "ip saddr "+a.Client4.Addr().String()) || !strings.Contains(out, "ip6 daddr "+a.Client6.Addr().String()) {
		t.Fatal(out, err)
	}
	if got := forwardDelete(objects, "mine"); got != "delete rule ip filter FORWARD handle 7\n" {
		t.Fatal(got)
	}
	objects[2].Chain.Policy = "drop"
	if out, err := forwardRules(objects, "mine", "solx0", a); err == nil || out != "" {
		t.Fatal("unrecognized firewall accepted")
	}
}

// Run in a disposable guest network namespace with iptables-nft installed.
// Exercise the privileged service dispatcher including lost in-memory slots.
func TestManagedForwardGuest(t *testing.T) {
	if os.Getenv("SOL_EXIT_DISPOSABLE") != "1" {
		t.Skip("isolated guest only")
	}
	run := func(args ...string) string {
		t.Helper()
		out, e := exitRun("", args...)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	if strings.TrimSpace(run("nft", "list", "tables")) != "" {
		t.Fatal("need a fresh network namespace")
	}
	run("ip", "link", "add", "up0", "type", "dummy")
	run("ip", "link", "set", "up0", "up")
	run("ip", "route", "add", "default", "dev", "up0")
	for _, tool := range []string{"iptables-nft", "ip6tables-nft"} {
		run(tool, "-N", "DOCKER-USER")
		run(tool, "-A", "FORWARD", "-j", "DOCKER-USER")
		run(tool, "-P", "FORWARD", "DROP")
	}
	before := run("nft", "list", "ruleset")
	s := networkServer{role: "anchor", anchor: linuxExitAnchor{dir: t.TempDir()}}
	for _, restart := range []bool{false, true} {
		dev, e := s.dispatch(networkRequest{Op: "serve"}, -1, &networkReply{})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.dispatch(networkRequest{Op: "release"}, -1, &networkReply{}); e == nil {
			t.Fatal("released live slot")
		}
		for _, tool := range []string{"iptables-nft", "ip6tables-nft"} {
			run(tool, "-A", "DOCKER-USER", "-i", "docker0", "-j", "RETURN")
			rules := run(tool, "-S", "FORWARD")
			run(tool, "-D", "DOCKER-USER", "-i", "docker0", "-j", "RETURN")
			if !strings.Contains(rules, "-P FORWARD DROP") || !strings.Contains(rules, "-j DOCKER-USER") || !strings.Contains(rules, "-i solx0") || !strings.Contains(rules, "-o solx0") {
				t.Fatal(rules)
			}
		}
		if err := dev.Close(); err != nil {
			t.Fatal(err)
		}
		if restart {
			s = networkServer{role: "anchor", anchor: s.anchor}
		}
		if _, e = s.dispatch(networkRequest{Op: "release"}, -1, &networkReply{}); e != nil {
			t.Fatal(e)
		}
		if after := run("nft", "list", "ruleset"); after != before {
			t.Fatalf("changed host policy: %s", after)
		}
	}
}

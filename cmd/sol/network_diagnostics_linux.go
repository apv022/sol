//go:build linux && !android

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
)

var anchorForwardTag = regexp.MustCompile(`^sol_owner_[0-9a-f]{24}_sol_exit_(solx[0-9]+)$`)
var anchorDevice = regexp.MustCompile(`^solx[0-9]+$`)

// Report aggregate counters only. A later base chain can still veto an
// accepted packet. An accept counter is never proof of successful egress.
func networkDiagnostics() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("administrator access is needed to read firewall counters")
	}
	links, e := net.Interfaces()
	if e != nil {
		return e
	}
	names := []string{""}
	for _, l := range links {
		if anchorDevice.MatchString(l.Name) {
			names = append(names, l.Name)
		}
	}
	for _, name := range names {
		for _, v6 := range []bool{false, true} {
			on, e := ipForwardingEnabledLinux(v6, name)
			if e != nil {
				return e
			}
			scope := name
			if scope == "" {
				scope = "global"
			}
			family := 4
			if v6 {
				family = 6
			}
			fmt.Printf("%s IPv%d forwarding %t\n", scope, family, on)
		}
	}
	data, e := installCommand(nftExecutable(), "-j", "list", "ruleset").Output()
	if e != nil {
		return fmt.Errorf("cannot read nftables. Check nftables JSON support and privileges")
	}
	return explainCounters(os.Stdout, data)
}
func explainCounters(w io.Writer, data []byte) error {
	var rules struct {
		Nftables []struct {
			Chain *struct{ Family, Table, Name, Hook, Policy string }
			Rule  *struct {
				Family, Table, Chain, Comment string
				Expr                          []map[string]json.RawMessage
			}
		}
	}
	if e := json.Unmarshal(data, &rules); e != nil {
		return e
	}
	type counts struct {
		dns, lan, public, nat, replies, drops uint64
		natMeasured                           bool
	}
	totals := map[string]*counts{}
	// A hook can remain after an interrupted release. Do not count it
	// as an active tunnel or infer delivery from its existence.
	hooks := map[string]map[string]int{}
	for _, item := range rules.Nftables {
		if c := item.Chain; c != nil && c.Hook == "forward" && c.Policy == "drop" {
			fmt.Fprintf(w, "Forward chain %q/%q/%q has a default drop policy. Compare counters during an active connection.\n", c.Family, c.Table, c.Name)
		}
		r := item.Rule
		if r != nil && r.Table == "filter" && r.Chain == "FORWARD" && (r.Family == "ip" || r.Family == "ip6") {
			if match := anchorForwardTag.FindStringSubmatch(r.Comment); match != nil {
				name := match[1]
				if hooks[name] == nil {
					hooks[name] = map[string]int{}
				}
				hooks[name][r.Family]++
			}
		}
		if r == nil || !strings.HasPrefix(r.Table, "sol_exit_") {
			continue
		}
		name := strings.TrimPrefix(r.Table, "sol_exit_")
		if !anchorDevice.MatchString(name) {
			continue
		}
		if totals[name] == nil {
			totals[name] = new(counts)
		}
		t := totals[name]
		var n struct{ Packets uint64 }
		var reply, lan, measured bool
		for _, expr := range r.Expr {
			for op, b := range expr {
				switch op {
				case "counter":
					measured = true
					if e := json.Unmarshal(b, &n); e != nil {
						return e
					}
				case "match":
					var m struct {
						Left struct {
							Ct      *struct{ Key string }
							Payload *struct{ Field string }
						}
					}
					if e := json.Unmarshal(b, &m); e != nil {
						return e
					}
					reply = reply || m.Left.Ct != nil && m.Left.Ct.Key == "state"
					lan = lan || m.Left.Payload != nil && m.Left.Payload.Field == "daddr"
				case "drop":
					t.drops += n.Packets
				case "redirect":
					t.dns += n.Packets
				case "masquerade":
					t.natMeasured = measured
					t.nat += n.Packets
				case "accept":
					if r.Chain == "transit" {
						switch {
						case reply:
							t.replies += n.Packets
						case lan:
							t.lan += n.Packets
						default:
							t.public += n.Packets
						}
					}
				}
			}
		}
	}
	for name, h := range hooks {
		fmt.Fprintf(w, "%s tagged host FORWARD rules IPv4 %d, IPv6 %d. Expect two per supported default-drop chain during service.\n", name, h["ip"], h["ip6"])
		if totals[name] == nil {
			fmt.Fprintln(w, "Host rules remain without matching Anchor counters. Check cleanup after disconnect.")
		}
	}
	if len(totals) == 0 {
		fmt.Fprintln(w, "No active Sol Anchor tables. Offering alone creates no tunnel. Sample during an approved connection, before teardown.")
	}
	for name, t := range totals {
		if !t.natMeasured {
			fmt.Fprintf(w, "%s has incomplete counters. Check the running Anchor version and reconnect the client after updating. No NAT diagnosis is available.\n", name)
			continue
		}
		fmt.Fprintf(w, "%s DNS flows %d, allowed LAN packets %d, allowed internet packets %d, masqueraded flows %d, return packets %d, Sol drops %d\n", name, t.dns, t.lan, t.public, t.nat, t.replies, t.drops)
		if t.nat > 0 && t.replies == 0 {
			fmt.Fprintln(w, "Masquerade recorded traffic without return packets. Check the upstream path and reply filtering.")
		}
		if t.public+t.lan > 0 && t.nat == 0 {
			fmt.Fprintln(w, "New traffic passed Sol without reaching its masquerade counter. Inspect later forward filters and earlier NAT rules.")
		}
	}
	return nil
}

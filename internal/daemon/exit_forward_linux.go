package daemon

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/apv022/sol/internal/transport"
)

// An nft accept only terminates its own base chain. Docker commonly leaves
// ip/ip6 filter FORWARD at policy drop. Append after host rules (including
// DOCKER-USER), never before explicit denies. Use only iptables-nft
// representable matches here. Numeric ifindices disappear in iptables-save
// and native ct expressions break iptables-nft. The same transaction installs
// Sol's transit chain enforcing grants, uplinks, spoofing and return state.
type forwardObject struct {
	Chain *struct{ Family, Table, Name, Hook, Policy string }
	Rule  *struct {
		Family, Table, Chain, Comment string
		Handle                        uint64
	}
}

func forwardObjects() ([]forwardObject, error) {
	out, err := exitRun("", "nft", "-j", "-a", "list", "ruleset")
	if err != nil {
		return nil, err
	}
	var rs struct{ Nftables []forwardObject }
	if err := json.Unmarshal([]byte(out), &rs); err != nil || rs.Nftables == nil {
		return nil, fmt.Errorf("cannot inspect nftables forwarding policy")
	}
	return rs.Nftables, nil
}

func forwardRules(objects []forwardObject, tag string, name string, a transport.ExitAssignment) (string, error) {
	var b strings.Builder
	for _, obj := range objects {
		c := obj.Chain
		if c == nil || c.Hook != "forward" || c.Policy != "drop" || c.Family == "bridge" {
			continue
		}
		if (c.Family != "ip" && c.Family != "ip6") || c.Table != "filter" || c.Name != "FORWARD" {
			return "", fmt.Errorf("Anchor forwarding may be blocked by default-drop chain %s %s %s; unsupported host firewall", c.Family, c.Table, c.Name)
		}
		ip := a.Client4.Addr()
		if c.Family == "ip6" {
			ip = a.Client6.Addr()
		}
		fmt.Fprintf(&b, "add rule %[1]s filter FORWARD iifname %[2]q %[1]s saddr %[3]s counter accept comment %[4]q\n", c.Family, name, ip, tag)
		fmt.Fprintf(&b, "add rule %[1]s filter FORWARD oifname %[2]q %[1]s daddr %[3]s counter accept comment %[4]q\n", c.Family, name, ip, tag)
	}
	return b.String(), nil
}

// Only release tagged rules in the two supported chains, atomically with
// their owned transit table, including after a sol-netd restart.
func forwardDelete(objects []forwardObject, tag string) string {
	var b strings.Builder
	for _, obj := range objects {
		r := obj.Rule
		if r != nil && r.Comment == tag && (r.Family == "ip" || r.Family == "ip6") && r.Table == "filter" && r.Chain == "FORWARD" && r.Handle != 0 {
			fmt.Fprintf(&b, "delete rule %s filter FORWARD handle %d\n", r.Family, r.Handle)
		}
	}
	return b.String()
}

func (x linuxExitAnchor) releaseTable(table string) error {
	if owned, err := ownedExitTable(x.dir, table); !owned || err != nil {
		return err
	}
	objects, err := forwardObjects()
	if err != nil {
		return err
	}
	_, err = exitRun(forwardDelete(objects, exitOwner(x.dir)+"_"+table)+"delete table inet "+table+"\n", "nft", "-f", "-")
	return err
}

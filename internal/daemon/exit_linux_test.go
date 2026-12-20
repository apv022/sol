//go:build linux

package daemon

import (
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/transport"
)

// nftCheck validates a ruleset with nft's check mode, which changes nothing, when nft can run.
func nftCheck(t *testing.T, rules string) {
	t.Helper()
	path, err := lookTool("nft")
	if err != nil || os.Geteuid() != 0 {
		t.Log("nft check skipped: needs root and nft")
		return
	}
	cmd := exec.Command(path, "-c", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nft rejects the rules: %v\n%s\n%s", err, out, rules)
	}
}

// TestExitGuardRules: the client guard drops by default and admits only loopback, Sol's marked
// sockets, the exit device, the private /48 on sol0 and link recovery; it parses.
func TestExitGuardRules(t *testing.T) {
	private := netip.MustParsePrefix("fd12:3456:789a::/48")
	r := exitGuardRules(private)
	for _, want := range []string{"policy drop;", `oifname "lo" accept`, "meta mark 0x534f4c31 accept", `oifname "sole0" accept`,
		`oifname "sol0" ip6 daddr fd12:3456:789a::/48 accept`, "counter drop"} {
		if !strings.Contains(r, want) {
			t.Errorf("guard lacks %q", want)
		}
	}
	out := r[strings.Index(r, "chain guard_out"):strings.Index(r, "chain guard_fwd")]
	for _, line := range strings.Split(out, "\n") {
		if l := strings.TrimSpace(line); l == "accept" || strings.HasPrefix(l, "ip daddr") || strings.HasPrefix(l, "oifname != ") {
			t.Errorf("broad accept in guard_out: %q", l)
		}
	}
	nftCheck(t, r)
	a := exitSlotAssignment(0)
	// Capture rules need the table: check them together.
	nftCheck(t, r+exitCaptureRules(private, a))
	c := exitCaptureRules(private, a)
	for _, want := range []string{"dnat ip to 10.90.0.1", "dnat ip6 to fd90::1", "meta mark 0x534f4c31 return", "ip6 daddr fd12:3456:789a::/48 return", "fib saddr type != local drop"} {
		if !strings.Contains(c, want) {
			t.Errorf("capture lacks %q", want)
		}
	}
}

// TestExitAnchorRules: the transit policy blocks private, own and non-global destinations,
// accepts only the uplinks, scopes masquerading, grants home subnets only when assigned; it parses.
func TestExitAnchorRules(t *testing.T) {
	a := exitSlotAssignment(3)
	own4 := []netip.Prefix{netip.MustParsePrefix("192.168.1.10/32"), netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("203.0.113.7/32")}
	own6 := []netip.Prefix{netip.MustParsePrefix("2001:db8:a1::10/128"), netip.MustParsePrefix("2001:db8:a1::/64")}
	dns := map[netip.Addr][2]int{a.Anchor4: {40001, 40002}, a.Anchor6: {40003, 40004}}
	r := exitAnchorRules("solx3", a, []string{"eth0"}, own4, own6, dns)
	for _, want := range []string{
		`iifname "solx3" ip saddr != 10.90.0.14 counter drop`, `iifname "solx3" ip6 saddr != fd90:0:0:3::2 counter drop`,
		"192.168.0.0/16", "10.0.0.0/8", "169.254.0.0/16", "ip6 daddr != 2000::/3 counter drop", "ip daddr @own4 counter drop", "ip6 daddr @own6 counter drop",
		`oifname { "eth0" } counter accept`, `oifname "solx3" ct state established,related counter accept`, `oifname "solx3" counter drop`,
		`iifname "solx3" oifname != "solx3" counter masquerade`, "redirect to :40001", `iifname "solx3" counter drop`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("transit policy lacks %q", want)
		}
	}
	if strings.Contains(r, "10.77.0.0/24") {
		t.Error("home subnet without a grant")
	}
	nftCheck(t, r)
	a.HomeLAN = []netip.Prefix{netip.MustParsePrefix("10.77.0.0/24")}
	r = exitAnchorRules("solx3", a, []string{"eth0", "wlan0"}, own4, own6, dns)
	home := strings.Index(r, `ip daddr { 10.77.0.0/24 } counter accept`)
	if home < 0 || home > strings.Index(r, "10.0.0.0/8") {
		t.Fatalf("home subnet must be accepted before the private block:\n%s", r)
	}
	nftCheck(t, r)
	_ = transport.ExitBypassMark
}

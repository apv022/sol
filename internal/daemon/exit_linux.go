//go:build linux

package daemon

// Linux OS layers for Internet via Anchor. Managed installations delegate these
// operations to sol-netd. The main daemon needs no capabilities.
//
// Client (borrowed patterns, re-implemented; no code copied):
//   - wg-quick: a dedicated routing table with only "default dev sole0", selected by
//     "not fwmark M lookup T", so Sol's own marked sockets keep using the main table;
//     connmark save/restore of M plus src_valid_mark so strict reverse-path filtering accepts
//     the replies of marked connections; and a raw prerouting drop of packets for the tunnel
//     address that did not come from the tunnel.
//   - Tailscale's exit node: the default route is not split with suppress_prefixlength, so
//     routes a network pushes into the main table (DHCP option 121, "TunnelVision") cannot
//     steal traffic; LAN destinations go to the Anchor too (which drops them) unless the
//     owner granted home subnets. Only the private Solnet /48 keeps the main table (sol0).
//   - Mullvad-style kill switch: an nftables output chain with policy drop that admits only
//     loopback, marked Sol sockets, the exit device, the Solnet /48 on sol0, and the link
//     recovery a network change needs (IPv6 neighbour discovery, DHCPv4/DHCPv6). The table
//     outlives the process; routes vanish with the TUN, so a crash leaves traffic blocked.
//   - DNS: every port-53 query that is not loopback, Solnet or Sol's own is DNATed to the
//     Anchor's tunnel resolver. resolv.conf is never edited, so a network change (a new
//     resolv.conf) keeps working and Off has nothing to restore there.
//
// Off deletes exactly what Guard/Open/Switch added (table inet sol_exit, rules 21320/21321,
// table 21327, sole0) and puts back src_valid_mark's previous value.
//
// Anchor: per client a TUN solxN with its own nftables table: anti-spoofing in raw prerouting,
// DNS redirected to the forwarder, input from the tunnel limited to DNS and ping, forwarding
// only to the uplinks (interfaces of the default routes) and never to private, link-local,
// multicast or the Anchor's own addresses and on-link prefixes, no new connection towards the
// client, and masquerading scoped to that TUN. IP forwarding must already be on: Sol does not
// change the host's forwarding sysctls (as Tailscale asks the owner to enable them).

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/transport"
	"golang.zx2c4.com/wireguard/tun"
)

const (
	exitClientIf   = "sole0"
	exitTable      = 21327 // 0x534f
	exitPrefSolnet = 21320
	exitPrefExit   = 21321
	exitNftTable   = "sol_exit"
	exitAnchorIf   = "solx"
	exitRestore    = "exit-restore.json"
	exitValidMark  = "/proc/sys/net/ipv4/conf/all/src_valid_mark"
)

func newExitClientOS(d *Daemon) ExitClientOS {
	if androidShell() {
		if androidExitClient != nil {
			return androidExitClient(d)
		}
		return exitUnavailable("the Android exit client is not built yet")
	}
	if s := managedNetwork(); s != nil {
		return managedClient{s}
	}
	return &linuxExitClient{dir: d.dir}
}

func newExitAnchorOS(d *Daemon) ExitAnchorOS {
	if androidShell() {
		return exitUnavailable("a phone cannot be an exit")
	}
	if s := managedNetwork(); s != nil {
		return managedAnchor{s}
	}
	return &linuxExitAnchor{dir: d.dir}
}

// exitStartPlatform marks Sol's peer sockets from the start when this process may: a socket
// opened before the exit came on must already bypass it.
func exitStartPlatform(c ExitClientOS, _ ExitAnchorOS) {
	if m, ok := c.(managedClient); ok && m.role != "anchor" {
		transport.SetNetworkMarker(m.mark)
		return
	}
	if _, ok := c.(*linuxExitClient); ok && exitCapable() {
		transport.EnableExitBypassMark()
	}
}

// exitCapable reports whether this process holds CAP_NET_ADMIN in its effective set.
func exitCapable() bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "CapEff:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			return err == nil && n&(1<<capNetAdmin) != 0
		}
	}
	return false
}

func exitPlatformReason() string {
	if !exitCapable() {
		return "Sol needs the network administration capability (CAP_NET_ADMIN) to route through an exit"
	}
	for _, t := range []string{"ip", "nft"} {
		if _, err := lookTool(t); err != nil {
			return t + " is not installed"
		}
	}
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		return "the kernel has no TUN device"
	}
	return ""
}

// exitRun runs ip or nft (found in the system directories only) with stdin.
func exitRun(stdin string, args ...string) (string, error) {
	path, err := lookTool(args[0])
	if err != nil {
		return "", err
	}
	cmd := exec.Command(path, args[1:]...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if os.Geteuid() != 0 && hasCapNetAdmin() {
		cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{capNetAdmin}}
	}
	var out, diagnostic bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostic
	err = cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s: %v: %s", strings.Join(args[:min(len(args), 3)], " "), err, strings.TrimSpace(firstLine(diagnostic.String()+out.String())))
	}
	return out.String(), nil
}

// exitUnavailable is the layer of a platform without a verified exit path.
type exitUnavailable string

func (u exitUnavailable) Available() string        { return string(u) }
func (u exitUnavailable) Guard(netip.Prefix) error { return errors.New(string(u)) }
func (u exitUnavailable) Guarded() (bool, error)   { return false, nil }
func (u exitUnavailable) Open(transport.ExitAssignment) (tun.Device, error) {
	return nil, errors.New(string(u))
}
func (u exitUnavailable) Switch(transport.ExitAssignment) error { return errors.New(string(u)) }
func (u exitUnavailable) Health() string                        { return string(u) }
func (u exitUnavailable) Close() error                          { return nil }
func (u exitUnavailable) Unguard() error                        { return nil }
func (u exitUnavailable) CheckHomeLAN([]netip.Prefix) error     { return errors.New(string(u)) }
func (u exitUnavailable) Cleanup() error                        { return nil }
func (u exitUnavailable) Serve(int, transport.ExitAssignment) (tun.Device, func() error, error) {
	return nil, nil, errors.New(string(u))
}

// linuxExitClient is the client layer.
type linuxExitClient struct {
	dir string // the daemon's data directory, for the restore record
}

func (c *linuxExitClient) Available() string {
	if !exitCapable() {
		return "Internet via Anchor is unavailable. NetworkManager can set up private .sol routing, but this installation cannot enforce the exit firewall and peer socket policy. Review sol network-install --role client --uid " + strconv.Itoa(os.Getuid()) + " in the signed Linux build. An administrator must approve setup."
	}
	return exitPlatformReason()
}

// exitGuardRules is the persistent kill switch. Capture chains start empty (Switch fills them).
func exitGuardRules(private netip.Prefix) string {
	m := transport.ExitBypassMark
	return fmt.Sprintf(`table inet %[1]s {
	chain guard_out {
		type filter hook output priority filter - 10; policy drop;
		oifname "lo" accept
		meta mark %#[2]x accept
		oifname "%[3]s" accept
		oifname "%[4]s" ip6 daddr %[5]s accept
		icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } ip6 hoplimit 255 accept
		icmpv6 type { mld-listener-report, mld2-listener-report } ip6 daddr ff02::/16 accept
		udp sport 68 udp dport 67 accept
		ip6 daddr ff02::1:2 udp sport 546 udp dport 547 accept
		counter drop
	}
	chain guard_fwd {
		type filter hook forward priority filter - 10; policy accept;
		oifname "%[3]s" accept
		ip daddr { 10.0.0.0/8, 100.64.0.0/10, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16 } accept
		ip6 daddr { fc00::/7, fe80::/10 } accept
		counter drop
	}
	chain guard_pre {
		type filter hook prerouting priority mangle; policy accept;
		ct mark %#[2]x meta mark set ct mark
	}
	chain guard_post {
		type filter hook postrouting priority mangle; policy accept;
		meta mark %#[2]x ct mark set meta mark
	}
	chain capture_spoof {
		type filter hook prerouting priority raw; policy accept;
	}
	chain capture_dns {
		type nat hook output priority -110; policy accept;
	}
}
`, exitNftTable, m, exitClientIf, solnetIfName, private)
}

// exitCaptureRules fills the capture chains for an assignment.
func exitCaptureRules(private netip.Prefix, a transport.ExitAssignment) string {
	t, m := exitNftTable, transport.ExitBypassMark
	var b strings.Builder
	fmt.Fprintf(&b, "flush chain inet %s capture_spoof\nflush chain inet %s capture_dns\n", t, t)
	fmt.Fprintf(&b, "add rule inet %s capture_spoof iifname != \"%s\" ip daddr %s fib saddr type != local drop\n", t, exitClientIf, a.Client4.Addr())
	fmt.Fprintf(&b, "add rule inet %s capture_spoof iifname != \"%s\" ip6 daddr %s fib saddr type != local drop\n", t, exitClientIf, a.Client6.Addr())
	fmt.Fprintf(&b, "add rule inet %s capture_dns meta mark %#x return\n", t, m)
	fmt.Fprintf(&b, "add rule inet %s capture_dns oifname \"lo\" return\n", t)
	fmt.Fprintf(&b, "add rule inet %s capture_dns ip6 daddr %s return\n", t, private)
	for _, proto := range []string{"udp", "tcp"} {
		fmt.Fprintf(&b, "add rule inet %s capture_dns ip daddr != %s %s dport 53 dnat ip to %s\n", t, a.Anchor4, proto, a.Anchor4)
		fmt.Fprintf(&b, "add rule inet %s capture_dns ip6 daddr != %s %s dport 53 dnat ip6 to %s\n", t, a.Anchor6, proto, a.Anchor6)
	}
	return b.String()
}

// Mark our nftables objects per data directory. Names alone do not establish ownership.
func exitOwner(dir string) string {
	h := sha256.Sum256([]byte(filepath.Clean(dir)))
	return fmt.Sprintf("sol_owner_%x", h[:12])
}
func ownedExitTable(dir, table string) (bool, error) {
	out, err := exitRun("", "nft", "list", "tables")
	if err != nil {
		return false, err
	}
	if !strings.Contains(out, "table inet "+table+"\n") {
		return false, nil
	}
	if _, err := exitRun("", "nft", "list", "chain", "inet", table, exitOwner(dir)); err != nil {
		return false, fmt.Errorf("network table %s is already in use", table)
	}
	return true, nil
}
func exitCreateTable(dir, table, rules string, replace bool) error {
	// Exclusive create makes a competing installation fail atomically.
	prefix := "create table inet " + table + "\n"
	if replace {
		prefix = "delete table inet " + table + "\n" + prefix
	}
	_, err := exitRun(prefix+rules+"add chain inet "+table+" "+exitOwner(dir)+"\n", "nft", "-f", "-")
	return err
}

func (c *linuxExitClient) Guard(private netip.Prefix) error {
	if !private.IsValid() || !private.Addr().Is6() || private.Bits() != 48 {
		return errors.New("invalid private prefix")
	}
	owned, err := ownedExitTable(c.dir, exitNftTable)
	if err != nil {
		return err
	}
	if !owned {
		if _, err := net.InterfaceByName(exitClientIf); err == nil {
			return errors.New("exit interface already in use")
		}
		for _, fam := range []string{"-4", "-6"} {
			for _, pref := range []int{exitPrefSolnet, exitPrefExit} {
				out, e := exitRun("", "ip", fam, "rule", "show", "pref", strconv.Itoa(pref))
				if e != nil || strings.TrimSpace(out) != "" {
					return fmt.Errorf("routing priority %d unavailable", pref)
				}
			}
			out, e := exitRun("", "ip", fam, "route", "show", "table", "all")
			if e != nil || hasWordPair(out, "table", strconv.Itoa(exitTable)) {
				return errors.New("exit route table unavailable")
			}
		}
	}
	return exitCreateTable(c.dir, exitNftTable, exitGuardRules(private), owned)
}

func (c *linuxExitClient) Guarded() (bool, error) {
	owned, err := ownedExitTable(c.dir, exitNftTable)
	if !owned || err != nil {
		return false, err
	}
	_, err = exitRun("", "nft", "list", "chain", "inet", exitNftTable, "guard_out")
	return err == nil, err
}

func (c *linuxExitClient) Open(a transport.ExitAssignment) (tun.Device, error) {
	if !a.Valid() {
		return nil, errors.New("invalid assignment")
	}
	if _, err := net.InterfaceByName(exitClientIf); err == nil {
		return nil, errors.New("exit interface already in use")
	}
	dev, err := tun.CreateTUN(exitClientIf, transport.ExitMTU)
	if err != nil {
		return nil, err
	}
	for _, s := range [][]string{
		{"ip", "addr", "add", a.Client4.String(), "dev", exitClientIf},
		{"ip", "-6", "addr", "add", a.Client6.String(), "dev", exitClientIf, "nodad"},
		{"ip", "link", "set", exitClientIf, "up"},
	} {
		if _, err := exitRun("", s...); err != nil {
			dev.Close()
			return nil, err
		}
	}
	return dev, nil
}

// exitRestoreRecord holds the host settings Switch changed, so Close puts them back after a crash.
type exitRestoreRecord struct {
	SrcValidMark string `json:"src_valid_mark,omitempty"`
}

func (c *linuxExitClient) restorePath() string { return filepath.Join(c.dir, exitRestore) }

func (c *linuxExitClient) Switch(a transport.ExitAssignment) error {
	private, err := c.private()
	if err != nil {
		return err
	}
	c.unroute()
	if _, err := exitRun(exitCaptureRules(private, a), "nft", "-f", "-"); err != nil {
		return err
	}
	// Record before changing: a crash between the two still restores the old value.
	if _, err := os.Stat(c.restorePath()); errors.Is(err, os.ErrNotExist) {
		old, rerr := os.ReadFile(exitValidMark)
		if rerr != nil {
			return rerr
		}
		rec, _ := json.Marshal(exitRestoreRecord{SrcValidMark: strings.TrimSpace(string(old))})
		if err := fsutil.WriteFileAtomic(c.restorePath(), rec, 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(exitValidMark, []byte("1"), 0o644); err != nil {
		return err
	}
	t, m := strconv.Itoa(exitTable), fmt.Sprintf("%#x", transport.ExitBypassMark)
	for _, s := range [][]string{
		{"ip", "-4", "route", "replace", "default", "dev", exitClientIf, "table", t},
		{"ip", "-6", "route", "replace", "default", "dev", exitClientIf, "table", t},
		{"ip", "-6", "rule", "add", "pref", strconv.Itoa(exitPrefSolnet), "to", private.String(), "lookup", "main"},
		{"ip", "-4", "rule", "add", "pref", strconv.Itoa(exitPrefExit), "not", "fwmark", m, "lookup", t},
		{"ip", "-6", "rule", "add", "pref", strconv.Itoa(exitPrefExit), "not", "fwmark", m, "lookup", t},
	} {
		if _, err := exitRun("", s...); err != nil {
			return err
		}
	}
	if broken := c.Health(); broken != "" {
		return errors.New(broken)
	}
	return nil
}

// private reads the Solnet /48 back from the guard, so Switch cannot widen the exemption.
func (c *linuxExitClient) private() (netip.Prefix, error) {
	out, err := exitRun("", "nft", "list", "chain", "inet", exitNftTable, "guard_out")
	if err != nil {
		return netip.Prefix{}, errors.New("the exit guard is not installed")
	}
	for _, f := range strings.Fields(out) {
		if p, err := netip.ParsePrefix(f); err == nil && p.Addr().Is6() && p.Bits() == 48 {
			return p, nil
		}
	}
	return netip.Prefix{}, errors.New("unrecognised exit guard")
}

func (c *linuxExitClient) Health() string {
	if g, _ := c.Guarded(); !g {
		return "the exit guard is missing"
	}
	for _, probe := range []string{"192.0.2.1", "2001:db8::1"} {
		out, err := exitRun("", "ip", "route", "get", probe)
		if err != nil || !hasWordPair(out, "dev", exitClientIf) {
			return "public routes no longer point into the exit (changed outside Sol); traffic is blocked"
		}
	}
	return ""
}

func hasWordPair(s, a, b string) bool {
	f := strings.Fields(s)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == a && f[i+1] == b {
			return true
		}
	}
	return false
}

// unroute deletes our rules and routes. Missing ones are fine.
func (c *linuxExitClient) unroute() {
	if private, err := c.private(); err == nil {
		_, _ = exitRun("", "ip", "-6", "rule", "del", "pref", strconv.Itoa(exitPrefSolnet), "to", private.String(), "lookup", "main")
	}
	t := strconv.Itoa(exitTable)
	for _, fam := range []string{"-4", "-6"} {
		_, _ = exitRun("", "ip", fam, "rule", "del", "pref", strconv.Itoa(exitPrefExit), "not", "fwmark", fmt.Sprintf("%#x", transport.ExitBypassMark), "lookup", t)
		_, _ = exitRun("", "ip", fam, "route", "del", "default", "dev", exitClientIf, "table", t)
	}
}

func (c *linuxExitClient) Close() error {
	var errs []error
	if g, err := c.Guarded(); !g || err != nil {
		return err
	} else {
		if _, err := exitRun(fmt.Sprintf("flush chain inet %[1]s capture_spoof\nflush chain inet %[1]s capture_dns\n", exitNftTable), "nft", "-f", "-"); err != nil {
			errs = append(errs, err)
		}
	}
	c.unroute()
	// Nonpersistent TUN devices disappear when their owning descriptor closes.
	if b, err := os.ReadFile(c.restorePath()); err == nil {
		var rec exitRestoreRecord
		if json.Unmarshal(b, &rec) == nil && rec.SrcValidMark != "" {
			if err := os.WriteFile(exitValidMark, []byte(rec.SrcValidMark), 0o644); err != nil {
				errs = append(errs, err)
			} else {
				_ = os.Remove(c.restorePath())
			}
		}
	}
	for _, fam := range []string{"-4", "-6"} {
		if out, _ := exitRun("", "ip", fam, "rule", "show", "pref", strconv.Itoa(exitPrefExit)); strings.TrimSpace(out) != "" {
			errs = append(errs, errors.New("exit routing rules remain"))
		}
	}
	return errors.Join(errs...)
}

func (c *linuxExitClient) Unguard() error {
	if err := c.Close(); err != nil {
		return err
	}
	if g, err := c.Guarded(); err != nil || !g {
		return err
	}
	_, err := exitRun("", "nft", "delete", "table", "inet", exitNftTable)
	return err
}

// linuxExitAnchor is the Anchor layer.
type linuxExitAnchor struct{ dir string }

func (linuxExitAnchor) Available() string {
	if r := exitPlatformReason(); r != "" {
		return r
	}
	for _, p := range []string{"/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv6/conf/all/forwarding"} {
		b, err := os.ReadFile(p)
		if err != nil || strings.TrimSpace(string(b)) != "1" {
			return "IP forwarding is off; enable it for IPv4 and IPv6 (net.ipv4.ip_forward=1, net.ipv6.conf.all.forwarding=1)"
		}
	}
	return ""
}

func (linuxExitAnchor) CheckHomeLAN(subnets []netip.Prefix) error {
	for _, p := range subnets {
		if p.Overlaps(exitPool4) || p.Overlaps(exitPool6) {
			return fmt.Errorf("%s overlaps the exit's own addresses", p)
		}
		// The owner names a subnet this Anchor reaches directly: on-link or routed by it.
		out, err := exitRun("", "ip", "route", "get", p.Masked().Addr().String())
		if err != nil || hasWordPair(out, "dev", "lo") || strings.HasPrefix(strings.TrimSpace(out), "local ") {
			return fmt.Errorf("this Anchor has no route to %s", p)
		}
	}
	return nil
}

func (x linuxExitAnchor) Cleanup() error {
	out, err := exitRun("", "nft", "list", "tables")
	if err != nil {
		return err
	}
	var errs []error
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == "table" && f[1] == "inet" && strings.HasPrefix(f[2], exitNftTable+"_"+exitAnchorIf) {
			slot, e := strconv.Atoi(strings.TrimPrefix(f[2], exitNftTable+"_"+exitAnchorIf))
			if e != nil || slot < 0 || slot >= exitSlots || f[2] != exitNftTable+"_"+exitAnchorIf+strconv.Itoa(slot) || !transitGone(slot) {
				continue
			}
			if owned, _ := ownedExitTable(x.dir, f[2]); !owned {
				continue
			}
			if err := x.releaseTable(f[2]); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// exitHostAddrs returns this host's addresses and on-link prefixes outside the exit pool.
func exitHostAddrs() (own4, own6 []netip.Prefix) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if strings.HasPrefix(i.Name, exitAnchorIf) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			bits, _ := n.Mask.Size()
			if ip.Is4() {
				own4 = append(own4, netip.PrefixFrom(ip, 32), netip.PrefixFrom(ip, bits).Masked())
			} else if !ip.IsLinkLocalUnicast() {
				own6 = append(own6, netip.PrefixFrom(ip, 128), netip.PrefixFrom(ip, bits).Masked())
			}
		}
	}
	return own4, own6
}

// exitUplinks returns the interfaces of the default routes.
func exitUplinks() []string {
	var out []string
	for _, fam := range []string{"-4", "-6"} {
		r, err := exitRun("", "ip", fam, "route", "show", "default")
		if err != nil {
			continue
		}
		f := strings.Fields(r)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "dev" && !strings.HasPrefix(f[i+1], exitAnchorIf) && f[i+1] != exitClientIf && f[i+1] != solnetIfName && !containsStr(out, f[i+1]) {
				out = append(out, f[i+1])
			}
		}
	}
	return out
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func nftSet(p []netip.Prefix) string {
	if len(p) == 0 {
		return ""
	}
	var s []string
	for _, x := range p {
		s = append(s, x.String())
	}
	return " elements = { " + strings.Join(s, ", ") + " };"
}

// exitAnchorRules is one client's transit policy.
func exitAnchorRules(name string, a transport.ExitAssignment, uplinks []string, own4, own6 []netip.Prefix, dns map[netip.Addr][2]int) string {
	var home4, home6 []netip.Prefix
	for _, p := range a.HomeLAN {
		if p.Addr().Is4() {
			home4 = append(home4, p)
		} else {
			home6 = append(home6, p)
		}
	}
	quoted := make([]string, len(uplinks))
	for i, u := range uplinks {
		quoted[i] = strconv.Quote(u)
	}
	c4, c6, a4, a6 := a.Client4.Addr(), a.Client6.Addr(), a.Anchor4, a.Anchor6
	var b strings.Builder
	t := exitNftTable + "_" + name
	fmt.Fprintf(&b, "table inet %[1]s {\n", t)
	fmt.Fprintf(&b, "\tset own4 { type ipv4_addr; flags interval; auto-merge;%s }\n", nftSet(own4))
	fmt.Fprintf(&b, "\tset own6 { type ipv6_addr; flags interval; auto-merge;%s }\n", nftSet(own6))
	fmt.Fprintf(&b, "\tchain spoof {\n\t\ttype filter hook prerouting priority raw; policy accept;\n")
	fmt.Fprintf(&b, "\t\tiifname %q ip saddr != %s counter drop\n\t\tiifname %q ip6 saddr != %s counter drop\n", name, c4, name, c6)
	fmt.Fprintf(&b, "\t\tiifname != %q ip daddr %s drop\n\t\tiifname != %q ip6 daddr %s drop\n\t}\n", name, c4, name, c6)
	fmt.Fprintf(&b, "\tchain dns_redirect {\n\t\ttype nat hook prerouting priority dstnat; policy accept;\n")
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr %s udp dport 53 counter redirect to :%d\n", name, a4, dns[a4][0])
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr %s tcp dport 53 counter redirect to :%d\n", name, a4, dns[a4][1])
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr %s udp dport 53 counter redirect to :%d\n", name, a6, dns[a6][0])
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr %s tcp dport 53 counter redirect to :%d\n\t}\n", name, a6, dns[a6][1])
	fmt.Fprintf(&b, "\tchain tunnel_in {\n\t\ttype filter hook input priority filter - 10; policy accept;\n")
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr %s udp dport %d accept\n", name, a4, dns[a4][0])
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr %s tcp dport %d accept\n", name, a4, dns[a4][1])
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr %s udp dport %d accept\n", name, a6, dns[a6][0])
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr %s tcp dport %d accept\n", name, a6, dns[a6][1])
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr %s icmp type echo-request accept\n", name, a4)
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr %s icmpv6 type echo-request accept\n", name, a6)
	fmt.Fprintf(&b, "\t\tiifname %q counter drop\n\t}\n", name)
	fmt.Fprintf(&b, "\tchain transit {\n\t\ttype filter hook forward priority filter - 10; policy accept;\n")
	if len(home4) > 0 {
		fmt.Fprintf(&b, "\t\tiifname %q ip daddr {%s } counter accept\n", name, strings.TrimSuffix(strings.TrimPrefix(nftSet(home4), " elements = {"), " };"))
	}
	if len(home6) > 0 {
		fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr {%s } counter accept\n", name, strings.TrimSuffix(strings.TrimPrefix(nftSet(home6), " elements = {"), " };"))
	}
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.168.0.0/16, 198.18.0.0/15, 224.0.0.0/3 } counter drop\n", name)
	fmt.Fprintf(&b, "\t\tiifname %q ip daddr @own4 counter drop\n", name)
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr != 2000::/3 counter drop\n", name)
	fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr @own6 counter drop\n", name)
	fmt.Fprintf(&b, "\t\tiifname %q oifname { %s } counter accept\n", name, strings.Join(quoted, ", "))
	fmt.Fprintf(&b, "\t\tiifname %q counter drop\n", name)
	fmt.Fprintf(&b, "\t\toifname %q ct state established,related counter accept\n", name)
	fmt.Fprintf(&b, "\t\toifname %q counter drop\n\t}\n", name)
	fmt.Fprintf(&b, "\tchain nat_post {\n\t\ttype nat hook postrouting priority srcnat; policy accept;\n")
	fmt.Fprintf(&b, "\t\tiifname %q oifname != %q counter masquerade\n\t}\n}\n", name, name)
	return b.String()
}

func (x linuxExitAnchor) Serve(slot int, a transport.ExitAssignment) (tun.Device, func() error, error) {
	return x.serve(slot, a, true)
}
func (x linuxExitAnchor) serve(slot int, a transport.ExitAssignment, relay bool) (tun.Device, func() error, error) {
	if !a.Valid() || slot < 0 || slot >= exitSlots {
		return nil, nil, errors.New("invalid assignment")
	}
	name := exitAnchorIf + strconv.Itoa(slot)
	own4, own6 := exitHostAddrs()
	for _, p := range append(own4, own6...) {
		if p.Bits() >= 24 && (exitPool4.Overlaps(p) || exitPool6.Overlaps(p)) {
			return nil, nil, fmt.Errorf("the exit address pool %s is already used on this host", p)
		}
	}
	uplinks := exitUplinks()
	if len(uplinks) == 0 {
		return nil, nil, errors.New("this Anchor has no default route")
	}
	if _, err := net.InterfaceByName(name); err == nil {
		return nil, nil, errors.New("Anchor interface already in use")
	}
	dev, err := tun.CreateTUN(name, transport.ExitMTU)
	if err != nil {
		return nil, nil, err
	}
	var dns *exitDNS
	table := exitNftTable + "_" + name
	cleanup := func() error {
		if dns != nil {
			dns.Close()
		}
		return x.releaseTable(table)
	}
	fail := func(err error) (tun.Device, func() error, error) {
		dev.Close()
		_ = cleanup()
		return nil, nil, err
	}
	for _, s := range [][]string{
		{"ip", "addr", "add", netip.PrefixFrom(a.Anchor4, a.Client4.Bits()).String(), "dev", name},
		{"ip", "-6", "addr", "add", netip.PrefixFrom(a.Anchor6, a.Client6.Bits()).String(), "dev", name, "nodad"},
		{"ip", "link", "set", name, "up"},
	} {
		if _, err := exitRun("", s...); err != nil {
			return fail(err)
		}
	}
	ports := map[netip.Addr][2]int{a.Anchor4: {exitDNSPort, exitDNSPort}, a.Anchor6: {exitDNSPort, exitDNSPort}}
	if relay {
		if dns, err = startExitDNS([]netip.Addr{a.Anchor4, a.Anchor6}, systemResolvers("/etc/resolv.conf")); err != nil {
			return fail(err)
		}
		ports = dns.ports
	}
	objects, err := forwardObjects()
	if err != nil {
		return fail(err)
	}
	extra, err := forwardRules(objects, exitOwner(x.dir)+"_"+table, name, a)
	if err != nil {
		return fail(err)
	}
	if err := exitCreateTable(x.dir, table, exitAnchorRules(name, a, uplinks, own4, own6, ports)+extra, false); err != nil {
		return fail(err)
	}
	return dev, cleanup, nil
}

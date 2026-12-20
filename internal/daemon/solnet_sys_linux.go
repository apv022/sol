//go:build linux

package daemon

// Desktop users hand over a temporary TUN from the foreground setup
// command. Legacy installations may already have network capabilities.
// Only root fixtures configure resolved directly, never via desktop polkit.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.zx2c4.com/wireguard/tun"
)

const (
	solnetIfName = "sol0"
	capNetAdmin  = 12 // CAP_NET_ADMIN
)

// linuxRouter installs sol0.
type linuxRouter struct{ d *Daemon }

// newSolnetRouter: the Android app's VPN under its shell, sol0 elsewhere.
func newSolnetRouter(d *Daemon) SolnetRouter {
	if androidShell() {
		return androidRouter{}
	}
	if os.Geteuid() != 0 && !hasCapNetAdmin() {
		s := managedNetwork()
		if s != nil && (s.role == "resolved-client" || s.role == "anchor") {
			return managedPrivate{s}
		}
		return &nmRouter{managed: s != nil}
	}
	return linuxRouter{d: d}
}

// Up creates sol0 with addr/48 (the kernel adds exactly the /48 route for it) and points
// systemd-resolved's ~sol domain at the resolver.
func (r linuxRouter) Up(addr netip.Addr, prefix netip.Prefix, dns netip.Addr) (tun.Device, string, string, error) {
	if !UsesResolvedStub() {
		return nil, "", "", errors.New("This routing mode requires the systemd-resolved stub. Use Services → Open without DNS")
	}
	if f, err := os.Open("/proc/net/ipv6_route"); err == nil {
		err = routeConflict(f, prefix, solnetIfName)
		f.Close()
		if err != nil {
			return nil, "", "", err
		}
	}
	dev, err := tun.CreateTUN(solnetIfName, 1280)
	if err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) || strings.Contains(err.Error(), "operation not permitted") {
			return nil, "", "", errRoutingPermission
		}
		return nil, "", "", fmt.Errorf("could not create the Solnet interface: %v", err)
	}
	name, err := dev.Name()
	if err != nil {
		name = solnetIfName
	}
	steps := [][]string{
		{"ip", "link", "set", "dev", name, "mtu", "1280", "up"},
		{"ip", "-6", "addr", "add", netip.PrefixFrom(addr, prefix.Bits()).String(), "dev", name, "nodad"},
	}
	for _, s := range steps {
		if out, err := privileged(s...); err != nil {
			dev.Close()
			return nil, "", "", fmt.Errorf("could not configure %s: %s: %v %s", name, strings.Join(s, " "), err, strings.TrimSpace(out))
		}
	}
	if os.Geteuid() != 0 {
		return dev, name, "Run the terminal setup command for .sol DNS", nil
	}
	return dev, name, configureSplit(name, dns, privileged), nil
}

func configureSplit(name string, dns netip.Addr, apply func(...string) (string, error)) string {
	resolver := "systemd-resolved"
	for _, s := range [][]string{
		{"resolvectl", "default-route", name, "false"},
		{"resolvectl", "domain", name, "~sol"},
		{"resolvectl", "dns", name, dns.String()},
	} {
		if out, err := apply(s...); err != nil {
			_, _ = apply("resolvectl", "revert", name)
			resolver = "systemd-resolved setup failed (" + strings.TrimSpace(firstLine(out+" "+err.Error())) + "). For a local dnsmasq resolver, add this split DNS rule and restart it: server=/sol/" + dns.String() + ". Keep normal upstream DNS unchanged"
			break
		}
	}
	return resolver
}

// Down reverts sol0's resolver settings (the interface goes when its device closes).
func (r linuxRouter) Down(name string) {
	// Link settings expire with the TUN. Never prompt on shutdown.
	if os.Geteuid() == 0 {
		_, _ = privileged("resolvectl", "revert", name)
	}
}

// privileged runs a helper with CAP_NET_ADMIN raised for it when this process holds it.
func privileged(args ...string) (string, error) {
	path, err := lookTool(args[0])
	if err != nil {
		return "", err
	}
	cmd := exec.Command(path, args[1:]...)
	if os.Geteuid() != 0 && hasCapNetAdmin() {
		cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{capNetAdmin}}
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// lookTool finds ip or resolvectl, also in the sbin directories a user's PATH may lack.
func lookTool(name string) (string, error) {
	// Never pass an ambient network capability to a PATH-selected program.
	for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/bin", "/bin"} {
		p := dir + "/" + name
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not installed", name)
}

// hasCapNetAdmin reports whether CAP_NET_ADMIN is in this process's permitted set.
func hasCapNetAdmin() bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "CapPrm:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			return err == nil && n&(1<<capNetAdmin) != 0
		}
	}
	return false
}

// routeConflict reads /proc/net/ipv6_route and reports a route on another interface for my
// /48 or anything inside it: installing ours would fight it. Broader routes (the default
// route, a VPN's fc00::/7) are fine, since my /48 is more specific.
func routeConflict(r io.Reader, prefix netip.Prefix, mine string) error {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || len(f[0]) != 32 {
			continue
		}
		var a [16]byte
		for i := range a {
			v, err := strconv.ParseUint(f[0][2*i:2*i+2], 16, 8)
			if err != nil {
				continue
			}
			a[i] = byte(v)
		}
		bits, err := strconv.ParseUint(f[1], 16, 8)
		if err != nil || bits < uint64(prefix.Bits()) || f[9] == mine || f[9] == "lo" {
			continue
		}
		if prefix.Contains(netip.AddrFrom16(a)) {
			return fmt.Errorf("my Solnet prefix %s is already routed to %s; system routing stays off", prefix, f[9])
		}
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func siblingBrowserEnabled() bool { return !androidShell() }

//go:build linux && !android

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/apv022/sol/internal/daemon"
)

type anchorChecks struct {
	role, capable, tun, ip, nft bool
	v4, v6                      string
}

func readFlag(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}

func anchorPreflight(st daemon.Status) anchorChecks {
	available := func(name string) bool {
		for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/bin", "/bin"} {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
				return true
			}
		}
		return false
	}
	tun, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err == nil {
		tun.Close()
	}
	check := anchorChecks{role: st.Solnet.Exit.Serve.Anchor, tun: err == nil, ip: available("ip"), nft: available("nft"),
		v4: readFlag("/proc/sys/net/ipv4/ip_forward"), v6: readFlag("/proc/sys/net/ipv6/conf/all/forwarding")}
	check.capable = st.Solnet.Exit.Serve.NetworkService
	return check
}

func (c anchorChecks) plan(out io.Writer) (bool, error) {
	fmt.Fprintf(out, "Signed Anchor role %t · Dedicated network service with CAP_NET_ADMIN %t · TUN %t · ip %t · nft %t\nIPv4 forwarding %s · IPv6 forwarding %s\n", c.role, c.capable, c.tun, c.ip, c.nft, c.v4, c.v6)
	if !c.role {
		return false, errors.New("an administrator must explicitly assign this device the Anchor role first")
	}
	if !c.tun || !c.ip || !c.nft {
		return false, errors.New("provide /dev/net/tun, iproute2 and nftables before setup")
	}
	for _, flag := range []string{c.v4, c.v6} {
		if flag != "0" && flag != "1" {
			return false, errors.New("cannot verify current forwarding settings")
		}
	}
	if c.capable && c.v4 == "1" && c.v6 == "1" {
		fmt.Fprintln(out, "Already configured. Review sol anchor status. If a connected client has no traffic, an administrator can inspect forwarding and NAT with sol network-install --diagnose.")
		return false, nil
	}
	if !c.capable {
		return false, errors.New("review sol network-install --role anchor --uid " + strconv.Itoa(os.Getuid()) + " --forward in the signed Linux build. An administrator must approve setup")
	}
	fmt.Fprintln(out, "Start the temporary sol-forward service. Sol continues to run as your normal user. Its previous offer and grants remain in effect.")
	if c.v4 == "0" {
		fmt.Fprintln(out, "Set net.ipv4.ip_forward=1 temporarily. Linux may reset IPv4 host or router defaults.")
	}
	if c.v6 == "0" {
		fmt.Fprintln(out, "Set net.ipv6.conf.all.forwarding=1 temporarily. This can affect automatic IPv6 routes.")
	}
	fmt.Fprintln(out, "Forwarding affects the whole host. Check your firewall first. No persistent grants, firewall edits by the helper, new offers or device approvals. Stopping the forwarding unit restores changed forwarding flags.")
	return true, nil
}

func anchorConsent(in io.Reader, out io.Writer) bool {
	fmt.Fprint(out, "Type APPLY to continue or press Enter to cancel. ")
	s, err := bufio.NewReader(in).ReadString('\n')
	return err == nil && strings.TrimSpace(s) == "APPLY"
}

func activeUnit(name string) bool {
	return exec.Command("/usr/bin/systemctl", "is-active", "--quiet", name+".service").Run() == nil
}

func anchorSetup(args []string) error {
	f := flag.NewFlagSet("anchor setup", flag.ContinueOnError)
	dir := f.String("dir", daemon.DefaultDir(), "local daemon directory")
	apply := f.Bool("apply", false, "apply a reviewed temporary setup")
	review := f.Bool("review", false, "show the installed systemd units")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 || *review && *apply {
		return errors.New(anchorUsage)
	}
	if *review {
		uid := strconv.Itoa(os.Getuid())
		cmd := exec.Command("/usr/bin/systemctl", "--no-pager", "cat", "sol-netd@"+uid+".service", "sol-managed@"+uid+".service", "sol-forward@"+uid+".service")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	if os.Geteuid() == 0 || os.Getenv("SOL_ANDROID_SHELL") == "1" {
		return errors.New("run Anchor setup as the regular Linux account that runs Sol")
	}
	path, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	st, err := daemon.Running(path)
	if err != nil {
		return fmt.Errorf("start Sol first: %w", err)
	}
	fmt.Printf("Installed Sol %q · Running Sol %q · PID %d · Directory %q\n", daemon.Version, st.Version, st.PID, path)
	if err := anchorVersion(st.Version); err != nil {
		if !*apply || activeUnit("sol-managed@"+strconv.Itoa(os.Getuid())) {
			return err
		}
		fmt.Println(err, "This will interrupt active connections. Restart with the installed build and recheck?")
		if !anchorConsent(os.Stdin, os.Stdout) {
			return errors.New("restart cancelled")
		}
		if err := restartCmd(path); err != nil {
			return err
		}
		st, err = daemon.Running(path)
		if err != nil {
			return err
		}
		if err := anchorVersion(st.Version); err != nil {
			return err
		}
	}
	fmt.Printf("Active network services (read-only) · networkd %t · resolved %t · NetworkManager %t\n", activeUnit("systemd-networkd"), activeUnit("systemd-resolved"), activeUnit("NetworkManager"))
	check := anchorPreflight(st)
	change, err := check.plan(os.Stdout)
	if err != nil || !change {
		return err
	}
	fmt.Printf("Saved offer %t · Authorized devices %d\n", st.Solnet.Exit.Serve.Offer, len(st.Solnet.Exit.Serve.Clients))
	unit := "sol-forward@" + strconv.Itoa(os.Getuid()) + ".service"
	fmt.Printf("Apply with systemctl start %s. Undo with systemctl stop %s.\n", unit, unit)
	if !*apply {
		fmt.Println("Review sol anchor setup --review. To proceed run sol anchor setup --apply with the same directory.")
		return nil
	}
	if st.Solnet.Exit.Mode == "anchor" {
		return errors.New("turn off client exit routing first")
	}
	if !anchorConsent(os.Stdin, os.Stdout) {
		return errors.New("setup cancelled")
	}
	if now, err := daemon.Running(path); err != nil || now.PID != st.PID || anchorPreflight(now) != check {
		return errors.New("daemon or network changed, review setup again")
	}
	cmd := exec.Command("/usr/bin/systemctl", "start", unit)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("forwarding setup failed. Review systemctl status %s: %w", unit, err)
	}
	fmt.Println("Check sol anchor status before offering internet or approving any device.")
	return nil
}

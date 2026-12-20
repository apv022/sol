//go:build linux && !android

package main

import (
	"bufio"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/apv022/sol/internal/daemon"
)

//go:embed anchor_setup.py
var anchorHelper string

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
	for _, line := range strings.Split(readFlag(fmt.Sprintf("/proc/%d/status", st.PID)), "\n") {
		if s, ok := strings.CutPrefix(line, "CapEff:"); ok {
			bits, err := strconv.ParseUint(strings.TrimSpace(s), 16, 64)
			check.capable = err == nil && bits&(1<<12) != 0
		}
	}
	return check
}

func (c anchorChecks) plan(out io.Writer) (bool, error) {
	fmt.Fprintf(out, "Signed Anchor role %t · Effective CAP_NET_ADMIN %t · TUN %t · ip %t · nft %t\nIPv4 forwarding %s · IPv6 forwarding %s\n", c.role, c.capable, c.tun, c.ip, c.nft, c.v4, c.v6)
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
		fmt.Fprintln(out, "Already configured. Review sol anchor status.")
		return false, nil
	}
	fmt.Fprintln(out, "Stop the local daemon. Run this Sol build in the foreground as your user with only CAP_NET_ADMIN for this session. Its previous offer and grants remain in effect.")
	if c.v4 == "0" {
		fmt.Fprintln(out, "Set net.ipv4.ip_forward=1 temporarily. Linux may reset IPv4 host or router defaults.")
	}
	if c.v6 == "0" {
		fmt.Fprintln(out, "Set net.ipv6.conf.all.forwarding=1 temporarily. This can affect automatic IPv6 routes.")
	}
	fmt.Fprintln(out, "Forwarding affects the whole host. Check your firewall first. No persistent grants, firewall edits by the helper, new offers or device approvals. Stopping this session restores changed forwarding flags. Start Sol normally again with sol start.")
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
	review := f.Bool("review", false, "print the privileged helper")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 || *review && *apply {
		return errors.New(anchorUsage)
	}
	if *review {
		fmt.Print(anchorHelper)
		return nil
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
		if !*apply {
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
	if !*apply {
		fmt.Println("Review sol anchor setup --review. To proceed run sol anchor setup --apply with the same directory.")
		return nil
	}
	if st.Solnet.Exit.Mode == "anchor" {
		return errors.New("turn off client exit routing first")
	}
	for _, file := range []string{"/usr/bin/sudo", "/usr/bin/python3", "/usr/bin/setpriv"} {
		if _, err := os.Stat(file); err != nil {
			return err
		}
	}
	// A cgo build cannot safely clear ambient capabilities on every thread.
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_GETPID, 0, 0, 0); e != 0 {
		return errors.New("use a static Sol release for temporary Anchor setup")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	info, err := os.Stat("/proc/self/exe")
	if err != nil {
		return err
	}
	image := info.Sys().(*syscall.Stat_t)
	if !anchorConsent(os.Stdin, os.Stdout) {
		return errors.New("setup cancelled")
	}
	if now, err := daemon.Running(path); err != nil || now.PID != st.PID || anchorPreflight(now) != check {
		return errors.New("daemon or network changed, review setup again")
	}
	if err := stopCmd(path, true); err != nil {
		return err
	}
	cmd := exec.Command("/usr/bin/sudo", "-k", "--", "/usr/bin/python3", "-I", "-S", "-c", anchorHelper, exe, fmt.Sprint(image.Dev), fmt.Sprint(image.Ino), path, check.v4, check.v6)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return errors.Join(fmt.Errorf("temporary Anchor setup ended: %w", err), startCmd(path))
	}
	return nil
}

// The capability is session-only. Clear the ambient set across all threads
// before reading any user configuration or launching apps. The existing
// routing code explicitly grants it only to its fixed system tools.
func anchorWorker(args []string) error {
	if len(args) != 1 || os.Geteuid() == 0 {
		return errors.New("invalid Anchor session")
	}
	const prCapAmbient, clearAll = 47, 4
	if _, _, e := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, prCapAmbient, clearAll, 0, 0, 0, 0); e != 0 {
		return e
	}
	if !workerCaps(readFlag("/proc/self/status")) {
		return errors.New("expected only effective CAP_NET_ADMIN and no ambient privileges")
	}
	if !daemon.Initialised(args[0]) {
		return errors.New("Anchor is not initialized")
	}
	return runDaemon(args[0])
}

func workerCaps(status string) bool {
	verified := 0
	for _, line := range strings.Split(status, "\n") {
		key, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if key != "CapEff" && key != "CapPrm" && key != "CapAmb" {
			continue
		}
		bits, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
		want := uint64(1 << 12)
		if key == "CapAmb" {
			want = 0
		}
		if err != nil || bits != want {
			return false
		}
		verified++
	}
	return verified == 3
}

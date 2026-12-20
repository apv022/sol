//go:build linux && !android

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/packaging"
)

// Only the Linux release builder embeds an architecture-matched package.
// No installer operation reads a payload or a unit from a user directory.
var networkPackage []byte

const installBase = "/opt/sol-network"
const activeInstall = installBase + "/current"
const unitDir = "/etc/systemd/system"

var networkUnits = []string{"sol-netd@.socket", "sol-netd@.service", "sol-managed@.service", "sol-forward@.service"}

type installPlan struct {
	UID, Role, Dir string
	uid, gid       uint32
}

func (p installPlan) unit(name string) string { return strings.Replace(name, "@.", "@"+p.UID+".", 1) }
func networkPayload(data []byte, version, arch string) (map[string][]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("use the matching signed Linux release executable with built-in network setup")
	}
	z, e := gzip.NewReader(bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	defer z.Close()
	r := tar.NewReader(z)
	expected := map[string]bool{"sol-netd": true, "VERSION": true, "TAILSCALE-LICENSE": true, "LINUX_NETWORK.md": true}
	for _, n := range networkUnits {
		expected[n] = true
	}
	out := map[string][]byte{}
	for {
		h, e := r.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		mode := int64(0644)
		if h.Name == "sol-netd" {
			mode = 0755
		}
		if !expected[h.Name] || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > 64<<20 || h.Mode != mode || h.Uid != 0 || h.Gid != 0 {
			return nil, errors.New("invalid network package entry")
		}
		delete(expected, h.Name)
		b, e := io.ReadAll(r)
		if e != nil {
			return nil, e
		}
		out[h.Name] = b
	}
	if _, e = io.Copy(io.Discard, z); e != nil {
		return nil, e
	}
	elf := out["sol-netd"]
	machine := map[string]uint16{"amd64": 62, "arm64": 183}[arch]
	if len(expected) != 0 || string(out["VERSION"]) != version+"\n" || len(elf) < 64 || string(elf[:6]) != "\x7fELF\x02\x01" || machine == 0 || binary.LittleEndian.Uint16(elf[18:20]) != machine {
		return nil, errors.New("network package does not match this Sol version or architecture")
	}
	return out, nil
}

func installCommand(path string, args ...string) *exec.Cmd {
	cmd := exec.Command(path, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "SYSTEMD_PAGER=cat", "HOME=/root"}
	cmd.Dir = "/"
	return cmd
}
func systemctl(args ...string) error {
	cmd := installCommand("/usr/bin/systemctl", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
func trustedInstallDir(name string) error {
	st, e := os.Lstat(name)
	if e != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("need a root-owned directory without group or other writes at %s", name)
	}
	return nil
}
func newInstallPlan(uid, role, dir string) (installPlan, error) {
	var p installPlan
	n, e := strconv.ParseUint(uid, 10, 32)
	if e != nil || n == 0 || n >= 4294967295 || strconv.FormatUint(n, 10) != uid || role != "client" && role != "anchor" {
		return p, errors.New("select --role client or --role anchor and --uid with the regular account's numeric UID")
	}
	u, e := user.LookupId(uid)
	if e != nil {
		return p, e
	}
	g, e := strconv.ParseUint(u.Gid, 10, 32)
	if e != nil || g == 0 {
		return p, errors.New("select a regular account with a non-root primary group")
	}
	if dir == "" {
		dir = filepath.Join(u.HomeDir, ".local/share/sol")
	}
	// No escaping, specifiers, spaces, option strings or shell in generated units.
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" || !regexp.MustCompile(`^/[a-zA-Z0-9_./-]+$`).MatchString(dir) {
		return p, errors.New("use an absolute Sol data directory without spaces or special characters")
	}
	return installPlan{uid, role, dir, uint32(n), uint32(g)}, nil
}
func (p installPlan) renderUnit(name string, b []byte) []byte {
	s := strings.ReplaceAll(string(b), "/usr/libexec/sol-netd", activeInstall+"/sol-netd")
	s = strings.ReplaceAll(s, "ExecStart=/usr/bin/sol run\n", "ExecStart="+activeInstall+"/sol run --dir "+p.Dir+"\n")
	role := "resolved-client"
	if p.Role == "anchor" {
		role = "anchor"
	}
	return []byte(strings.ReplaceAll(s, "Environment=SOL_ROLE=client", "Environment=SOL_ROLE="+role))
}
func (p installPlan) stage(payload map[string][]byte, prior string) (string, error) {
	dir, e := os.MkdirTemp(installBase, "build-")
	if e != nil {
		return "", e
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(dir)
		}
	}()
	put := func(name string, b []byte, mode os.FileMode) error {
		return os.WriteFile(filepath.Join(dir, name), b, mode)
	}
	for name, b := range payload {
		mode := os.FileMode(0644)
		if name == "sol-netd" {
			mode = 0755
		}
		if strings.Contains(name, "@.") {
			b = p.renderUnit(name, b)
			name = p.unit(name)
		}
		if e = put(name, b, mode); e != nil {
			return "", e
		}
	}
	self, e := os.Open("/proc/self/exe")
	if e != nil {
		return "", e
	}
	defer self.Close()
	f, e := os.OpenFile(filepath.Join(dir, "sol"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if e != nil {
		return "", e
	}
	_, err := io.Copy(f, self)
	if e = errors.Join(err, f.Sync(), f.Close()); e != nil {
		return "", e
	}
	meta, _ := json.Marshal(p)
	if e = put("owner", meta, 0600); e != nil {
		return "", e
	}
	if e = put("previous", []byte(prior), 0600); e != nil {
		return "", e
	}
	if e = os.Chmod(dir, 0755); e != nil {
		return "", e
	}
	done = true
	return filepath.Base(dir), nil
}
func (p installPlan) checkBuild(build string) error {
	if !regexp.MustCompile(`^build-[0-9]+$`).MatchString(build) {
		return errors.New("invalid installation record")
	}
	path := filepath.Join(installBase, build)
	if e := trustedInstallDir(path); e != nil {
		return e
	}
	b, e := os.ReadFile(path + "/owner")
	want, _ := json.Marshal(p)
	if e != nil || !bytes.Equal(want, b) {
		return errors.New("installed account, role or directory differs. Review and remove the earlier installation explicitly")
	}
	return nil
}
func setActive(build string) error {
	temp := installBase + "/switch"
	if e := os.Symlink(build, temp); e != nil {
		return e
	}
	defer os.Remove(temp)
	return os.Rename(temp, activeInstall)
}
func (p installPlan) stop() error {
	return systemctl("stop", p.unit("sol-forward@.service"), p.unit("sol-managed@.service"), p.unit("sol-netd@.service"), p.unit("sol-netd@.socket"))
}
func (p installPlan) start(forward bool) error {
	if e := systemctl("daemon-reload"); e != nil {
		return e
	}
	if e := systemctl("start", p.unit("sol-managed@.service")); e != nil {
		return e
	}
	want, e := os.ReadFile(activeInstall + "/VERSION")
	if e != nil {
		return e
	}
	until := time.Now().Add(45 * time.Second)
	for time.Now().Before(until) {
		// Never parse the operator's data or open their node socket as root.
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, activeInstall+"/sol", "status", "--dir", p.Dir, "--json")
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent"}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: p.uid, Gid: p.gid}}
		b, err := cmd.Output()
		cancel()
		var st daemon.Status
		if err == nil && json.Unmarshal(b, &st) == nil && st.Version == strings.TrimSpace(string(want)) {
			pid, e := installCommand("/usr/bin/systemctl", "show", "--property=MainPID", "--value", p.unit("sol-managed@.service")).Output()
			if e != nil || st.PID <= 1 || strconv.Itoa(st.PID) != strings.TrimSpace(string(pid)) {
				return errors.New("another Sol process owns this directory. Stop that instance and its autostart first")
			}
			if p.Role == "client" && st.Solnet.Exit.Available {
				return nil
			}
			if p.Role == "anchor" && st.Solnet.Exit.Serve.NetworkService {
				if forward {
					if !st.Solnet.Exit.Serve.Anchor {
						return errors.New("assign the signed Anchor role to this device before requesting forwarding")
					}
					return systemctl("start", p.unit("sol-forward@.service"))
				}
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return errors.New("could not verify the managed node and network channel. Check the existing data directory, systemd OpenFile support and journalctl for sol-managed and sol-netd")
}
func (p installPlan) unlinkUnits() error {
	var errs []error
	for _, name := range networkUnits {
		n := p.unit(name)
		if dst, e := os.Readlink(unitDir + "/" + n); e == nil && dst == activeInstall+"/"+n {
			errs = append(errs, os.Remove(unitDir+"/"+n))
		}
	}
	return errors.Join(errs...)
}
func (p installPlan) change(payload map[string][]byte, rollback, remove, forward bool) error {
	oldMask := syscall.Umask(0022)
	defer syscall.Umask(oldMask)
	for _, d := range []string{"/etc", "/etc/systemd", unitDir} {
		if e := trustedInstallDir(d); e != nil {
			return e
		}
	}
	for _, d := range []string{"/opt", installBase} {
		if e := os.Mkdir(d, 0755); e != nil && !os.IsExist(e) {
			return e
		}
		if e := trustedInstallDir(d); e != nil {
			return e
		}
	}
	lock, e := os.Open(installBase)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return errors.New("network setup already in progress")
	}
	prior, e := os.Readlink(activeInstall)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if prior != "" {
		if e = p.checkBuild(prior); e != nil {
			return e
		}
	} else if remove || rollback {
		return errors.New("no managed installation")
	} else if _, err := os.Lstat("/run/sol-netd.sock"); !os.IsNotExist(err) {
		return errors.New("another system service owns the Sol network channel. Stop and review it before installing")
	}
	for _, name := range networkUnits {
		n := p.unit(name)
		target, err := os.Readlink(unitDir + "/" + n)
		if prior == "" {
			if !os.IsNotExist(err) {
				return fmt.Errorf("existing unit %s. Stop and retire the manual installation first", n)
			}
			state, err := installCommand("/usr/bin/systemctl", "show", "-p", "LoadState", "--value", n).Output()
			if err != nil || strings.TrimSpace(string(state)) != "not-found" {
				return fmt.Errorf("cannot claim existing or unverified unit %s", n)
			}
		} else if err != nil || target != activeInstall+"/"+n {
			return fmt.Errorf("unit %s was replaced. Refusing to overwrite it", n)
		}
	}
	if err := idleNetwork(); err != nil {
		return err
	}
	if remove && installCommand("/usr/bin/systemctl", "is-enabled", "--quiet", p.unit("sol-managed@.service")).Run() == nil {
		return errors.New("disable boot startup of sol-managed before removing it")
	}
	next := ""
	if rollback {
		prev, e := os.ReadFile(activeInstall + "/previous")
		if e != nil {
			return e
		}
		next = string(prev)
		if e = p.checkBuild(next); e != nil {
			return fmt.Errorf("cannot roll back: %w", e)
		}
	} else if !remove {
		next, e = p.stage(payload, prior)
		if e != nil {
			return e
		}
	}
	wasRunning := prior != "" && activeUnit("sol-managed@"+p.UID)
	wasForward := prior != "" && activeUnit("sol-forward@"+p.UID)
	if prior != "" {
		if e = p.stop(); e != nil {
			if !rollback && !remove {
				_ = os.RemoveAll(installBase + "/" + next)
			}
			if wasRunning {
				return errors.Join(e, p.start(wasForward))
			}
			return e
		}
	}
	if remove {
		if e = p.unlinkUnits(); e != nil {
			return e
		}
		if e = os.Remove(activeInstall); e != nil {
			return e
		}
		if e = systemctl("daemon-reload"); e != nil {
			return e
		}
		for build := prior; build != ""; {
			if e = p.checkBuild(build); e != nil {
				return e
			}
			prev, e := os.ReadFile(installBase + "/" + build + "/previous")
			if e != nil {
				return e
			}
			if e = os.RemoveAll(installBase + "/" + build); e != nil {
				return e
			}
			build = string(prev)
		}
		return nil
	}
	started := false
	apply := func() error {
		if e := setActive(next); e != nil {
			return e
		}
		if prior == "" {
			for _, name := range networkUnits {
				n := p.unit(name)
				if e := os.Symlink(activeInstall+"/"+n, unitDir+"/"+n); e != nil {
					return e
				}
			}
		}
		started = true
		return p.start(forward)
	}
	if e = apply(); e != nil {
		if started {
			// Never unlink a running helper if systemd could not stop it.
			if err := p.stop(); err != nil {
				return errors.Join(e, err, errors.New("could not stop the staged service. Inspect systemctl status before retrying"))
			}
		}
		if prior == "" {
			clean := p.unlinkUnits()
			if target, _ := os.Readlink(activeInstall); target == next {
				clean = errors.Join(clean, os.Remove(activeInstall))
			}
			if clean == nil {
				clean = os.RemoveAll(installBase + "/" + next)
			}
			return errors.Join(e, clean, systemctl("daemon-reload"))
		}
		if err := setActive(prior); err != nil {
			return errors.Join(e, err)
		}
		if !rollback {
			_ = os.RemoveAll(installBase + "/" + next)
		}
		if wasRunning {
			return errors.Join(e, p.start(wasForward))
		}
		return errors.Join(e, systemctl("daemon-reload"))
	}
	if rollback {
		return os.RemoveAll(installBase + "/" + prior)
	}
	return nil
}
func idleNetwork() error {
	ifaces, e := net.Interfaces()
	if e != nil {
		return e
	}
	for _, iface := range ifaces {
		if iface.Name == "sol0" || iface.Name == "sole0" || anchorDevice.MatchString(iface.Name) {
			return errors.New("turn off private routing and exit use, and disconnect Anchor clients before changing the service")
		}
	}
	out, e := installCommand(nftExecutable(), "list", "tables").Output()
	if e != nil {
		return errors.New("cannot inspect nftables. Check nftables support and administrator privileges")
	}
	if bytes.Contains(out, []byte("sol_exit")) {
		return errors.New("an exit guard or Anchor table remains. Use Off and restore connectivity first. Setup will not clear it")
	}
	return nil
}
func nftExecutable() string {
	for _, p := range []string{"/usr/sbin/nft", "/usr/bin/nft"} {
		if _, e := os.Stat(p); e == nil {
			return p
		}
	}
	return ""
}
func networkInstall(args []string) error {
	if len(args) == 1 && args[0] == "--notices" {
		_, err := io.WriteString(os.Stdout, packaging.TailscaleLicense)
		return err
	}
	fs := flag.NewFlagSet("sol network-install", flag.ContinueOnError)
	uid := fs.String("uid", os.Getenv("SUDO_UID"), "numeric UID of the Sol owner")
	role := fs.String("role", "", "client or anchor")
	dir := fs.String("dir", "", "existing Sol data directory for this account")
	forward := fs.Bool("forward", false, "temporarily enable IPv4 and IPv6 forwarding on a signed Anchor for this session")
	apply := fs.Bool("apply", false, "apply this plan as administrator")
	rollback := fs.Bool("rollback", false, "restore the previous installation")
	remove := fs.Bool("remove", false, "remove the selected managed installation")
	diagnose := fs.Bool("diagnose", false, "read Anchor forwarding, NAT and filter evidence")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 0 || *rollback && *remove || *forward && (*remove || *role != "anchor") {
		return errors.New("invalid network-install options")
	}
	if *diagnose {
		if *apply || *forward || *remove || *rollback {
			return errors.New("diagnose is read-only")
		}
		return networkDiagnostics()
	}
	plan, e := newInstallPlan(*uid, *role, *dir)
	if e != nil {
		return e
	}
	op := "install or update"
	if *rollback {
		op = "roll back"
	} else if *remove {
		op = "remove"
	}
	fmt.Printf("Plan to %s %s for UID %s at %s. Data directory %s. Existing offers and grants are preserved.\n", op, plan.Role, plan.UID, installBase, plan.Dir)
	fmt.Printf("System units under %s for UID %s include sol-managed, sol-netd (service and socket), and sol-forward.\n", unitDir, plan.UID)
	if !*remove {
		fmt.Println("Systemd will start Sol without capabilities and run the separate network service. Boot startup is unchanged.")
	}
	if *forward {
		fmt.Println("Enable host-wide IPv4 and IPv6 forwarding until the service stops. Check IPv6 router advertisements and firewall rules first.")
	}
	var files map[string][]byte
	if !*rollback && !*remove {
		files, e = networkPayload(networkPackage, daemon.Version, runtime.GOARCH)
		if e != nil {
			return e
		}
	}
	if !*apply {
		fmt.Println("Use only a verified signed Linux executable. Turn off exit and private routing. Stop any unmanaged Sol and its autostart. Repeat as administrator with --apply.")
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("run the verified Linux executable as administrator for --apply")
	}
	if !*remove {
		out, e := installCommand("/usr/bin/systemctl", "--version").Output()
		f := strings.Fields(string(out))
		if e != nil || len(f) < 2 {
			return errors.New("systemd is required")
		}
		v, _ := strconv.Atoi(f[1])
		if v < 254 {
			return errors.New("systemd 254 or later is needed for OpenFile and preserving the authenticated socket across helper restarts. Use user mode on this host")
		}
		if !daemon.UsesResolvedStub() || !activeUnit("systemd-resolved") {
			return errors.New("this managed path needs the existing systemd-resolved stub. Keep your current DNS and use user mode or review LINUX_NETWORK.md")
		}
		c := anchorPreflight(daemon.Status{})
		if !c.ip || !c.nft || !c.tun {
			return errors.New("provide iproute2, nftables and /dev/net/tun first")
		}
	}
	if e = plan.change(files, *rollback, *remove, *forward); e != nil {
		return e
	}
	if !*remove {
		fmt.Printf("Managed Sol is running. Use %s/sol for this build. Review Devices or sol anchor status.\n", activeInstall)
	}
	return nil
}

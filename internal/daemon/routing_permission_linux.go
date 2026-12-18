//go:build linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// Linux VFS_CAP_REVISION_2, effective bit, CAP_NET_ADMIN (12) permitted.
// No inheritable bits. setfattr follows the kernel's running-image link,
// unlike setcap, so renaming the install path cannot redirect the grant.
const routingCapability = "0100000200100000000000000000000000000000"

func routingBroker() string {
	if androidShell() || os.Geteuid() == 0 || hasCapNetAdmin() {
		return ""
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return "terminal"
	}
	for _, path := range []string{"/usr/bin/pkexec", "/usr/bin/setfattr"} {
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 || st.Mode().Perm()&0111 == 0 {
			return "terminal"
		}
	}
	return "polkit"
}

func verifyRoutingImage(file *os.File, release identity.Release, version string) error {
	if drill() || release.Version != version || CheckPublisher("sol", release) != nil {
		return errors.New("cannot verify this version against the signed Sol release")
	}
	sum := sha256.New()
	size, err := io.Copy(sum, file)
	if err != nil {
		return err
	}
	for _, a := range release.Artifacts {
		if a.Platform == ThisPlatform && a.Kind == identity.KindSolApp && a.Size == uint64(size) && a.Hash() == hex.EncodeToString(sum.Sum(nil)) {
			return nil
		}
	}
	return errors.New("the running executable does not match the signed Linux release")
}

func routingXattr(path string) (string, error) {
	var b [32]byte
	n, err := syscall.Getxattr(path, "security.capability", b[:])
	if errors.Is(err, syscall.ENODATA) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:n]), nil
}

func promptRouting(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/pkexec", "--disable-internal-agent", "/usr/bin/setfattr", "-n", "security.capability", "-v", "0x"+routingCapability, path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("system authorization timed out")
		}
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 126 {
			return errors.New("system authorization canceled")
		}
		return errors.New("system authorization denied or unavailable. Check your desktop’s polkit agent")
	}
	return nil
}

func grantRouting(ctx context.Context, file *os.File, path string, prompt func(context.Context, string) error) error {
	st, err := file.Stat()
	if err != nil {
		return err
	}
	stat := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || st.Mode().Perm()&0022 != 0 || st.Mode().Perm()&0100 == 0 {
		return errors.New("authorization requires a personal, unshared Sol installation")
	}
	if attr, err := routingXattr(path); err != nil || attr != "" {
		return errors.New("cannot replace existing or unreadable file capabilities")
	}
	// File capabilities apply to every user who can execute the file. Make
	// this personal install private before prompting. Restore on no grant.
	if err = file.Chmod(0700); err != nil {
		return err
	}
	promptErr := prompt(ctx, path)
	attr, err := routingXattr(path)
	if err == nil && attr == "" {
		if restore := file.Chmod(st.Mode().Perm()); restore != nil {
			return restore
		}
	}
	if promptErr != nil {
		return promptErr
	}
	if err != nil || attr != routingCapability {
		return errors.New("the system did not grant the requested routing permission")
	}
	return nil
}

func (d *Daemon) authorizeRouting(r *http.Request) (any, error) {
	if !d.routePrompt.CompareAndSwap(false, true) {
		return nil, sol.Errorf("conflict", "authorization already in progress")
	}
	defer d.routePrompt.Store(false)
	if !d.chans.manualMu.TryLock() {
		return nil, sol.Errorf("conflict", "wait for the update to finish")
	}
	defer d.chans.manualMu.Unlock()
	if d.solnetStatus().Authorization != "polkit" {
		return nil, sol.Errorf("forbidden", "system routing authorization is not available")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	rec, err := (githubLatest{d.chans.client}).Latest(ctx, "sol")
	if err != nil {
		return nil, errors.New("cannot verify the signed Sol release. Check your connection")
	}
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = verifyRoutingImage(f, rec, Version); err != nil {
		return nil, err
	}
	if !d.localRoutingRequest(r) || d.solnetStatus().Authorization != "polkit" {
		return nil, sol.Errorf("forbidden", "local authorization expired")
	}
	if err = grantRouting(ctx, f, "/proc/"+strconv.Itoa(os.Getpid())+"/exe", promptRouting); err != nil {
		return nil, err
	}
	if !d.solnetStatus().System {
		return nil, errors.New("system routing was turned off during authorization")
	}
	cmd := exec.Command("/proc/self/exe", "restart-worker", "--dir", d.dir)
	detachUpgrade(cmd)
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("permission granted but Sol could not restart: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return map[string]any{"restarting": true, "pid": os.Getpid()}, nil
}

// The service socket may exist while resolved is inactive. Only offer to
// start the installed service when systemd reports it inactive, never enable it.
func splitAction() string {
	if androidShell() {
		return ""
	}
	if info, err := os.Stat("/run/systemd/resolve/io.systemd.Resolve"); err == nil && info.Mode()&os.ModeSocket != 0 {
		return "apply"
	}
	if _, err := lookTool("resolvectl"); err != nil {
		return "missing"
	}
	if _, err := os.Stat("/usr/lib/systemd/system/systemd-resolved.service"); err != nil {
		return "missing"
	}
	if _, err := os.Stat("/usr/bin/pkexec"); err != nil || os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return "terminal"
	}
	return "start"
}

func (d *Daemon) repairSplit(r *http.Request) (any, error) {
	if !d.routePrompt.CompareAndSwap(false, true) {
		return nil, sol.Errorf("conflict", "authorization already in progress")
	}
	defer d.routePrompt.Store(false)
	st := d.solnetStatus()
	if st.Interface != "sol0" || st.Routing != "system" || (st.DNSAction != "apply" && st.DNSAction != "start") {
		return nil, errors.New("no resolver action available")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if st.DNSAction == "start" {
		out, _ := exec.CommandContext(ctx, "/usr/bin/systemctl", "is-active", "systemd-resolved.service").Output()
		switch string(out) {
		case "inactive\n":
			if r.Header.Get("X-Sol-Start-Resolved") != "yes" {
				return nil, errors.New("confirm starting the local resolver first")
			}
			if err := exec.CommandContext(ctx, "/usr/bin/pkexec", "--disable-internal-agent", "/usr/bin/systemctl", "start", "systemd-resolved.service").Run(); err != nil {
				return nil, errors.New("resolver start canceled or denied")
			}
		case "active\n":
		default:
			return nil, errors.New("could not confirm resolver state")
		}
	}
	// Authorization may have taken long enough to outlive the session.
	if !d.localRoutingRequest(r) {
		return nil, sol.Errorf("forbidden", "local authorization expired")
	}
	d.snMu.Lock()
	sn := d.sn
	if sn == nil || !sn.stack.HostAttached() || solnetDNS(sn.prefix).String() != st.DNS {
		d.snMu.Unlock()
		return nil, errors.New("interface changed, refresh Devices")
	}
	resolver := configureSplit(solnetIfName, solnetDNS(sn.prefix), privileged)
	if resolver == "systemd-resolved" {
		// Verify resolved before asking NSS so an unconfigured link
		// cannot turn the diagnostic into a query to the default DNS.
		check, stop := context.WithTimeout(ctx, 10*time.Second)
		resolver = verifySplit(st.DNS, func(tool string, args ...string) (string, error) {
			path, err := lookTool(tool)
			if err != nil {
				return "", err
			}
			out, err := exec.CommandContext(check, path, args...).Output()
			return string(out), err
		})
		stop()
	}
	sn.setSys(sysState{name: solnetIfName, resolver: resolver})
	d.snMu.Unlock()
	d.emitStatus()
	if resolver != "systemd-resolved" {
		return nil, errors.New(resolver)
	}
	return d.checkPrivateRoute(r)
}

func verifySplit(dns string, run func(string, ...string) (string, error)) string {
	out, err := run("resolvectl", "query", "--interface=sol0", "--type=AAAA", "home.sol.")
	if err != nil || !hasWord(out, dns) {
		return "split DNS applied but resolved did not confirm home.sol on sol0"
	}
	out, err = run("getent", "ahostsv6", "home.sol.")
	if err != nil || len(strings.Fields(out)) == 0 {
		return "resolved answered but the system lookup failed. Check NSS integration or use Open without DNS"
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != dns {
			return "system lookup returned an unexpected home.sol address"
		}
	}
	return "systemd-resolved"
}

func hasWord(output, expected string) bool {
	for _, v := range strings.Fields(output) {
		if v == expected {
			return true
		}
	}
	return false
}

func (d *Daemon) checkPrivateRoute(r *http.Request) (any, error) {
	st := d.solnetStatus()
	if st.Interface != "sol0" || st.Routing != "system" {
		return nil, errors.New("system routing is not active")
	}
	path, err := lookTool("ip")
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(r.Context(), path, "-6", "route", "get", st.DNS).Output()
	if err != nil || !strings.Contains(" "+strings.Join(strings.Fields(string(out)), " ")+" ", " dev sol0 ") {
		return nil, errors.New("the private route through sol0 was not confirmed")
	}
	return st, nil
}

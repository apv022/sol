//go:build linux && !android

package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/apv022/sol/internal/daemon"
)

//go:embed network_setup.py
var networkSetup string

// Only this foreground CLI command invokes sudo. The isolated interpreter
// reads a fixed program from argv, never from an elevated user-writable file.
func networkCmd(args []string) error {
	if len(args) == 1 && args[0] == "--review" {
		fmt.Print(networkSetup)
		return nil
	}
	if len(args) != 1 || args[0] != "--sudo" || os.Geteuid() == 0 || os.Getenv("SOL_ANDROID_SHELL") == "1" {
		return errors.New("run sol network-setup --sudo as your regular desktop user, or --review to inspect the helper")
	}
	if !daemon.UsesResolvedStub() {
		return errors.New("terminal setup only works with an existing systemd-resolved stub. It cannot switch resolvers. Use Devices → Services → Open without DNS, or see LINUX_NETWORK.md for split DNS options")
	}
	socket, err := filepath.Abs(filepath.Join(daemon.DefaultDir(), daemon.NetworkSetupSocket))
	if err != nil {
		return err
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) || info.Mode().Perm()&0077 != 0 {
		return errors.New("no legacy setup request. Use Devices → Services → Open without DNS, or check the active resolver in LINUX_NETWORK.md")
	}
	file, err := os.Stat("/proc/self/exe")
	if err != nil {
		return err
	}
	st := file.Sys().(*syscall.Stat_t)
	if !file.Mode().IsRegular() || file.Mode().Perm()&0022 != 0 || (st.Uid != 0 && st.Uid != uint32(os.Getuid())) {
		return errors.New("use a trusted Sol installation owned by you or root, without group or other write access")
	}
	fmt.Println("One sudo request for temporary sol0, the Sol /48 and .sol DNS only. Starts systemd-resolved if inactive. No file capabilities or startup changes.")
	cmd := setupCommand(socket, st)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func setupCommand(socket string, st *syscall.Stat_t) *exec.Cmd {
	return exec.Command("/usr/bin/sudo", "-k", "--", "/usr/bin/python3", "-I", "-S", "-c", networkSetup, socket, strconv.FormatUint(uint64(st.Dev), 10), strconv.FormatUint(st.Ino, 10))
}

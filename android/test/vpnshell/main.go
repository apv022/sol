//go:build linux

// Command vpnshell plays the Sol Android shell's SolnetVpn in a Linux lab: it creates a TUN the
// way VpnService.Builder.establish() would hand one to the app, lets a setup command configure
// it (addresses, routes, DNS: what Android's netd does for a VPN), and hands its descriptor to
// the node over solnet-vpn.sock with the same one-line JSON message and SCM_RIGHTS as
// SolnetVpn.handOff. It is a test harness for "Go node + emulated shell" runs, never Android
// evidence: Android's own routing, lockdown and consent are not exercised by it.
//
//	vpnshell -sock DIR/solnet-vpn.sock -tun and-vpn0 -setup 'ip addr ...' -json '{"dns":["192.0.2.53"]}' [-hold]
//	vpnshell -follow -sol sol -dir DIR -setup-private '...' -setup-exit '...'   (follow.go)
//
// With -hold it keeps its own copy of the descriptor open until it gets SIGTERM, as the shell
// does in exit mode so that the interface (and the capture) outlives a node crash.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"unsafe"
)

func main() {
	sock := flag.String("sock", "", "the node's solnet-vpn.sock")
	name := flag.String("tun", "and-vpn0", "TUN name")
	setup := flag.String("setup", "", "shell command run after the TUN exists, before the handoff ($TUN is its name)")
	msg := flag.String("json", `{"dns":[]}`, "the handoff line")
	hold := flag.Bool("hold", false, "keep the descriptor open until SIGTERM")
	again := flag.Bool("again", false, "with -hold: hand the same descriptor over again on SIGUSR1 (node restart)")
	uid := flag.Int("uid", -1, "after setup, become this uid (and gid) for the handoff: the node only accepts its own user")
	follows := flag.Bool("follow", false, "follow the node's wish (SolnetVpn's reconcile loop); needs -sol and -dir")
	solBin := flag.String("sol", "sol", "with -follow: the sol binary")
	dir := flag.String("dir", "", "with -follow: the node's data dir")
	setupPrivate := flag.String("setup-private", "", "with -follow: configure a private-mode TUN")
	setupExit := flag.String("setup-exit", "", "with -follow: configure an exit-mode TUN")
	teardown := flag.String("teardown", "", "with -follow: run when the VPN is dropped")
	flag.Parse()
	if *follows {
		follow(&follower{sol: *solBin, dir: *dir, setupPrivate: *setupPrivate, setupExit: *setupExit, teardownCmd: *teardown})
		return
	}
	fd, err := openTUN(*name)
	if err != nil {
		fail(err)
	}
	if *setup != "" {
		cmd := exec.Command("/bin/sh", "-c", *setup)
		cmd.Env = append(os.Environ(), "TUN="+*name)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			fail(fmt.Errorf("setup: %w", err))
		}
	}
	if *uid >= 0 {
		if err := syscall.Setgroups(nil); err != nil {
			fail(err)
		}
		if err := syscall.Setgid(*uid); err != nil {
			fail(err)
		}
		if err := syscall.Setuid(*uid); err != nil {
			fail(err)
		}
	}
	if err := handoff(*sock, fd, *msg); err != nil {
		fail(err)
	}
	if !*hold {
		syscall.Close(fd)
		return
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGUSR1)
	for s := range sig {
		if s == syscall.SIGUSR1 && *again {
			if err := handoff(*sock, fd, *msg); err != nil {
				fmt.Fprintln(os.Stderr, "vpnshell: again:", err)
			}
			continue
		}
		break
	}
	syscall.Close(fd)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "vpnshell:", err)
	os.Exit(1)
}

// openTUN creates a layer-3 TUN without packet info, like an Android VPN interface.
func openTUN(name string) (int, error) {
	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var req [40]byte
	copy(req[:16], name)
	*(*uint16)(unsafe.Pointer(&req[16])) = syscall.IFF_TUN | syscall.IFF_NO_PI
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TUNSETIFF, uintptr(unsafe.Pointer(&req[0]))); e != 0 {
		syscall.Close(fd)
		return -1, e
	}
	return fd, nil
}

// handoff sends one JSON line with fd attached and prints the node's answer line.
func handoff(path string, fd int, msg string) error {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer c.Close()
	if _, _, err := c.WriteMsgUnix([]byte(msg+"\n"), syscall.UnixRights(fd), nil); err != nil {
		return err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return fmt.Errorf("no answer: %w", err)
	}
	fmt.Print(line)
	return nil
}

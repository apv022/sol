//go:build linux

package main

// Follow mode: vpnshell -follow plays SolnetVpn's reconcile loop (android/app/src/app/sol/
// SolnetVpn.java with VpnPolicy.step) against a running node. It follows `sol events --json`,
// and on every solnet_vpn event (and at start, and when the node comes back) reads
// sol.solnet.status and builds, rebuilds, re-hands or drops the TUN to match the node's wish:
// private mode runs -setup-private, exit mode -setup-exit (both get TUN, ADDR, PREFIX, RES,
// LOCAL4 in the environment, as VpnService.Builder gets them). It keeps its own copy of an
// exit-mode descriptor, as the shell does, so the capture outlives a node crash. Each step is
// logged on stdout. Like the rest of vpnshell this is a lab harness, not Android.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

type follower struct {
	sol, dir, setupPrivate, setupExit, teardownCmd string
	established                                    string
	held                                           int // our copy of an exit-mode interface, or -1
	n                                              int
}

type nodeStatus struct {
	Enabled bool   `json:"enabled"`
	Address string `json:"address"`
	Prefix  string `json:"prefix"`
	DNS     string `json:"dns"`
	VPN     *struct {
		Want     string `json:"want"`
		Attached string `json:"attached"`
		Solnet   bool   `json:"solnet"`
		Local4   string `json:"local4"`
	} `json:"vpn"`
}

func logf(format string, a ...any) {
	fmt.Printf("%s vpnshell: %s\n", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, a...))
}

func (f *follower) status() (*nodeStatus, error) {
	out, err := exec.Command(f.sol, "do", "--dir", f.dir, "--json", "sol.solnet.status").Output()
	if err != nil {
		return nil, err
	}
	var st nodeStatus
	if err := json.Unmarshal(out, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// step is VpnPolicy.step.
func step(want, attached, established string, holding, solnet bool) string {
	if want != "private" && want != "exit" {
		if established == "" && !holding {
			return "none"
		}
		return "stop"
	}
	if want != established {
		return "establish"
	}
	if want == attached || !solnet {
		return "none"
	}
	if want == "exit" && holding {
		return "hand-again"
	}
	return "establish"
}

func (f *follower) hello(mode string) string {
	return fmt.Sprintf(`{"v":2,"mode":%q,"dns":[]}`, mode)
}

func (f *follower) reconcile() {
	st, err := f.status()
	if err != nil || st.VPN == nil {
		logf("status unavailable (%v); keeping what I hold", err)
		return
	}
	w := st.VPN
	s := step(w.Want, w.Attached, f.established, f.held >= 0, w.Solnet)
	logf("wish want=%s attached=%s solnet=%v established=%q holding=%v -> %s", w.Want, w.Attached, w.Solnet, f.established, f.held >= 0, s)
	switch s {
	case "stop":
		if f.held >= 0 {
			syscall.Close(f.held)
			f.held = -1
		}
		f.established = ""
		if f.teardownCmd != "" {
			_ = exec.Command("/bin/sh", "-c", f.teardownCmd).Run()
		}
	case "hand-again":
		if err := handoff(f.dir+"/solnet-vpn.sock", f.held, f.hello(w.Want)); err != nil {
			logf("hand again: %v", err)
		}
	case "establish":
		name := fmt.Sprintf("and-vpn%d", f.n%2)
		f.n++
		fd, err := openTUN(name)
		if err != nil {
			logf("open %s: %v", name, err)
			return
		}
		setup := f.setupPrivate
		if w.Want == "exit" {
			setup = f.setupExit
		}
		cmd := exec.Command("/bin/sh", "-c", setup)
		cmd.Env = append(os.Environ(), "TUN="+name, "ADDR="+st.Address, "PREFIX="+st.Prefix, "RES="+st.DNS, "LOCAL4="+w.Local4)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			logf("setup %s: %v", name, err)
			syscall.Close(fd)
			return
		}
		old := f.held
		f.held = -1
		f.established = w.Want
		err = handoff(f.dir+"/solnet-vpn.sock", fd, f.hello(w.Want))
		if w.Want == "exit" {
			f.held = fd // the block holds even if the node refused or dies
		} else {
			syscall.Close(fd)
			if err != nil {
				f.established = ""
			}
		}
		if old >= 0 {
			syscall.Close(old)
		}
		if err != nil {
			logf("handoff %s (%s): %v", name, w.Want, err)
		} else {
			logf("handed %s over in %s mode", name, w.Want)
		}
	}
}

// follow runs until killed.
func follow(f *follower) {
	f.held = -1
	for {
		f.reconcile()
		ev := exec.Command(f.sol, "events", "--dir", f.dir, "--json")
		out, err := ev.StdoutPipe()
		if err == nil {
			err = ev.Start()
		}
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		sc := bufio.NewScanner(out)
		first := true
		for sc.Scan() {
			line := sc.Text()
			if first { // connected: catch up on anything before the stream started
				first = false
				f.reconcile()
			}
			if strings.Contains(line, `"solnet_vpn"`) {
				f.reconcile()
			}
		}
		_ = ev.Wait()
		logf("event stream ended (node gone?); retrying")
		time.Sleep(time.Second)
	}
}

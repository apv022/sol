// Command solwin is Sol.exe, Sol's Windows launcher. Sol does not run natively on Windows:
// this program runs the Linux build of sol inside its own WSL2 distro ("Sol", Alpine
// minirootfs), keeps it running, opens it in the browser, shows its notifications, tells it
// about changes Windows programs make in the synced folder, and installs, updates, starts at
// login and uninstalls it. design/WINDOWS.md is the spec.
//
// Invariants:
//   - Never a console window: the program is built for the GUI subsystem, and every process
//     it starts is hidden (CREATE_NO_WINDOW), so nothing can pop up or come back when closed.
//   - One launcher per user (an unshared lock file); a second Sol.exe only asks the first one
//     to open the browser or to quit, through a request file in a watched folder.
//   - The daemon runs as the distro's unprivileged user, never root, and its data stays
//     inside the distro; the Windows side holds only the binary, logs and the synced folder.
//   - Host lines from the daemon (internal/hostlink) are never logged, and only loopback
//     URLs from them are opened.
//   - The Windows-specific code is in sys_windows.go; everything else runs and is tested on
//     any OS against a fake wsl.exe.
package main

import (
	"fmt"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], newSys()))
}

// run routes one invocation and returns the exit code.
func run(args []string, s sys) int {
	l, err := newLauncher(s)
	if err != nil {
		s.Message("Sol", "Sol could not start: "+err.Error(), false)
		return 1
	}
	defer l.close()
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "", "--background":
		err = l.start(cmd == "")
	case "install":
		err = l.install()
	case "stop":
		err = l.request(reqQuit)
	case "autostart":
		err = l.autostartCmd(args[1:])
	case "uninstall":
		err = l.uninstall()
	case "open":
		err = l.openCmd(args[1:])
	case "-h", "--help", "help":
		s.AttachConsole()
		fmt.Print(usage)
		return 0
	default:
		return l.passthrough(args)
	}
	if err != nil {
		if s.AttachConsole() {
			fmt.Fprintln(os.Stderr, "Sol:", err)
		} else {
			s.Message("Sol", err.Error(), false)
		}
		l.log.Error("failed", "cmd", cmd, "err", err)
		return 1
	}
	return 0
}

const usage = `Sol.exe runs Sol inside WSL2 (design/WINDOWS.md).

  Sol.exe                         install or update if needed, start Sol, open it in the browser
  Sol.exe --background            the same without the browser (the login entry)
  Sol.exe install                 install or update only
  Sol.exe stop                    stop Sol
  Sol.exe autostart on|off|status start Sol when you sign in to Windows
  Sol.exe open [app]              open Sol, or one app, in the browser
  Sol.exe uninstall               remove Sol from this PC (your SolDrive folder is kept)
  Sol.exe <command>               any other sol command, run inside: Sol.exe do files.list --json

In cmd.exe use "start /wait Sol.exe <command>" to wait for the output (Sol.exe is a GUI program).
`

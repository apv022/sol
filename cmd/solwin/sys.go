package main

import (
	"context"
	"errors"
	"os/exec"
)

// errLocked means another launcher holds the lock.
var errLocked = errors.New("another Sol.exe is running")

// sys is everything the launcher needs from Windows; sys_windows.go implements it, and
// sys_other.go gives a plain stand-in so the launcher builds and is tested anywhere.
type sys interface {
	// Command is exec.Command for a hidden process: no console window, ever.
	Command(name string, args ...string) *exec.Cmd
	// Contain makes the started cmd end when this process ends (a job object on Windows).
	Contain(cmd *exec.Cmd)
	// Lock opens path for this process only; errLocked if another process has it.
	Lock(path string) (release func(), err error)
	// Watch reports changed paths (absolute) under dir until ctx ends; "" means "too many
	// changes, look at everything".
	Watch(ctx context.Context, dir string) (<-chan string, error)
	// Message shows a dialog; with yesNo it asks and reports Yes. Unattended runs (CI) log
	// instead and answer No.
	Message(title, text string, yesNo bool) bool
	// OpenURL opens the default browser.
	OpenURL(url string) error
	// Toast shows a desktop notification.
	Toast(title, body string) error
	// Autostart reads the login entry; with on set, writes or removes it first.
	Autostart(on *bool, command string) (enabled bool, err error)
	// Shortcut writes a Start menu shortcut at lnk to target.
	Shortcut(lnk, target string) error
	// AttachConsole connects stdout and stderr to the console Sol.exe was started from, if
	// any, and reports whether there is one.
	AttachConsole() bool
	// LinuxPath is where WSL sees the Windows path p (C:\x → /mnt/c/x).
	LinuxPath(p string) (string, error)
	// Env reads an environment variable (tests change the environment through it).
	Env(key string) string
}

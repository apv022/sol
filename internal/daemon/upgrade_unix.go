//go:build !windows

package daemon

import (
	"os/exec"
	"syscall"
)

func detachUpgrade(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

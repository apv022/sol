//go:build windows

package daemon

import "os/exec"

func detachUpgrade(cmd *exec.Cmd) {}

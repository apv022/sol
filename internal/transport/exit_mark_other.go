//go:build !linux

package transport

import "syscall"

// markSocket does nothing where the OS has no socket marks.
func markSocket(_, _ string, _ syscall.RawConn) error { return nil }

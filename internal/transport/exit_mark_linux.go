//go:build linux

package transport

import (
	"fmt"
	"syscall"
)

// markSocket is a net.Dialer / net.ListenConfig Control function that sets the exit bypass mark.
// A failure is returned, so a socket that would loop into the exit tunnel is never used.
func markSocket(_, _ string, c syscall.RawConn) error {
	m := exitBypassMark()
	if m == 0 {
		return nil
	}
	var serr error
	if err := c.Control(func(fd uintptr) {
		if mark := networkMarker.Load(); mark != nil {
			serr = (*mark)(int(fd))
			return
		}
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, int(m))
	}); err != nil {
		return err
	}
	if serr != nil {
		return fmt.Errorf("mark socket: %w", serr)
	}
	return nil
}

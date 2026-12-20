//go:build linux && !android

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/apv022/sol/internal/fsutil"
)

// Only the operator-started oneshot can change these host-wide flags.
// No channel request can invoke this entry point.
var forwardingFlags = [2]string{"/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv6/conf/all/forwarding"}

func forwardSession(uid uint32, restore bool) error {
	if os.Geteuid() != 0 {
		return os.ErrPermission
	}
	return forwarding(fmt.Sprintf("/run/sol-forward-%d/original", uid), forwardingFlags, restore, os.WriteFile)
}
func forwarding(record string, paths [2]string, restore bool, write func(string, []byte, os.FileMode) error) error {
	snapshot := func() (string, error) {
		var state string
		for _, p := range paths {
			v, e := os.ReadFile(p)
			if e != nil {
				return "", e
			}
			flag := strings.TrimSpace(string(v))
			if flag != "0" && flag != "1" {
				return "", errors.New("invalid forwarding state")
			}
			state += flag
		}
		return state, nil
	}
	state, e := snapshot()
	if e != nil {
		return e
	}
	if restore {
		prior, e := os.ReadFile(record)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if len(prior) != 2 || strings.Trim(string(prior), "01") != "" {
			return errors.New("invalid forwarding record")
		}
		var errs []error
		for i, p := range paths {
			if prior[i] == '0' && state[i] == '1' {
				errs = append(errs, write(p, []byte("0"), 0600))
			}
		}
		if e := errors.Join(errs...); e != nil {
			return e
		}
		return os.Remove(record)
	}
	if _, e := os.Lstat(record); !os.IsNotExist(e) {
		return errors.New("forwarding already managed")
	}
	if e = fsutil.WriteFileAtomic(record, []byte(state), 0600); e != nil {
		return e
	}
	for i, p := range paths {
		if state[i] == '0' {
			if e = write(p, []byte("1"), 0600); e != nil {
				return errors.Join(e, forwarding(record, paths, true, write))
			}
		}
	}
	if v, e := snapshot(); e != nil || v != "11" {
		return errors.Join(errors.New("forwarding did not activate"), e, forwarding(record, paths, true, write))
	}
	return nil
}

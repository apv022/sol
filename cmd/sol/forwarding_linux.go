// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// Adapted from net/netutil/ip_forward.go at 6f3a7a0da92249fbf42880a18bb4649567fda9cb.
// See packaging/TAILSCALE-LICENSE.
//go:build linux && !android

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Check global forwarding and the effective input interface independently.
func ipForwardingEnabledLinux(v6 bool, iface string) (bool, error) {
	k := "net/ipv4/ip_forward"
	if v6 {
		k = "net/ipv6/conf/all/forwarding"
	}
	if iface != "" {
		if strings.ContainsAny(iface, "/\\") || iface == ".." || iface == "." {
			return false, errors.New("invalid interface")
		}
		k = "net/ipv4/conf/" + iface + "/forwarding"
		if v6 {
			k = "net/ipv6/conf/" + iface + "/forwarding"
		}
	}
	// Open k under /proc/sys with os.OpenInRoot so a ".." or symlinked
	// component in the interface name can't read outside /proc/sys. It's
	// openat-based, so it's also TOCTOU-resistant. See https://go.dev/blog/osroot.
	f, err := os.OpenInRoot("/proc/sys", k)
	if err != nil {
		if os.IsNotExist(err) {
			// If IPv6 is disabled, sysctl keys like "net.ipv6.conf.all.forwarding" just don't
			// exist on disk. But first diagnose whether procfs is even mounted before assuming
			// absence means false.
			if fi, err := os.Stat("/proc/sys"); err != nil {
				return false, fmt.Errorf("failed to check sysctl %v; no procfs? %w", k, err)
			} else if !fi.IsDir() {
				return false, fmt.Errorf("failed to check sysctl %v; /proc/sys isn't a directory, is %v", k, fi.Mode())
			}
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	bs, err := io.ReadAll(f)
	if err != nil {
		return false, err
	}

	val, err := strconv.ParseInt(string(bytes.TrimSpace(bs)), 10, 32)
	if err != nil {
		return false, fmt.Errorf("couldn't parse %s: %w", k, err)
	}
	// 0 = disabled, 1 = enabled, 2 = enabled (but uncommon)
	// https://github.com/tailscale/tailscale/issues/8375
	if val < 0 || val > 2 {
		return false, fmt.Errorf("unexpected value %d for %s", val, k)
	}
	on := val == 1 || val == 2
	return on, nil
}

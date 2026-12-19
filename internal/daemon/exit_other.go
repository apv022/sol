//go:build !linux

package daemon

import (
	"errors"
	"net/netip"

	"github.com/apv022/sol/internal/transport"
	"golang.zx2c4.com/wireguard/tun"
)

// Internet via Anchor has a verified OS layer only on Linux so far (exit_linux.go).

func newExitClientOS(*Daemon) ExitClientOS {
	return exitUnavailable("not built for this operating system yet")
}
func newExitAnchorOS(*Daemon) ExitAnchorOS {
	return exitUnavailable("not built for this operating system yet")
}
func exitStartPlatform(ExitClientOS, ExitAnchorOS) {}

// exitUnavailable is the layer of a platform without a verified exit path.
type exitUnavailable string

func (u exitUnavailable) Available() string        { return string(u) }
func (u exitUnavailable) Guard(netip.Prefix) error { return errors.New(string(u)) }
func (u exitUnavailable) Guarded() (bool, error)   { return false, nil }
func (u exitUnavailable) Open(transport.ExitAssignment) (tun.Device, error) {
	return nil, errors.New(string(u))
}
func (u exitUnavailable) Switch(transport.ExitAssignment) error { return errors.New(string(u)) }
func (u exitUnavailable) Health() string                        { return string(u) }
func (u exitUnavailable) Close() error                          { return nil }
func (u exitUnavailable) Unguard() error                        { return nil }
func (u exitUnavailable) CheckHomeLAN([]netip.Prefix) error     { return errors.New(string(u)) }
func (u exitUnavailable) Cleanup() error                        { return nil }
func (u exitUnavailable) Serve(int, transport.ExitAssignment) (tun.Device, func() error, error) {
	return nil, nil, errors.New(string(u))
}

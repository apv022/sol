//go:build !linux

package daemon

import "context"

// solnetVPNSync has nothing to tell: only the Android shell (a linux build) has a VPN.
func (d *Daemon) solnetVPNSync() {}

// solnetVPNStatus is nil off Android.
func (d *Daemon) solnetVPNStatus() *solnetVPN { return nil }

// vpnExitWanted is false: no VPN, no exit capture.
func (d *Daemon) vpnExitWanted() bool { return false }

func platformDNS(context.Context, string, []byte) ([]byte, error) { return nil, errNoUpstream }

package transport

import "sync/atomic"

// ExitBypassMark is the Linux socket mark (SO_MARK) on Sol's own peer-transport sockets. While
// "Internet via Anchor" is active, the client's policy routing sends every unmarked packet
// into the exit tunnel and its kill switch drops whatever is unmarked and not tunnelled, so
// marked sockets are how Sol's control connection to the Anchor (and recovery after a network
// change) stays outside its own tunnel. This is the pattern wg-quick (fwmark 51820) and
// Tailscale (0x80000) use; the value is distinct from both. A mark without matching rules is
// inert, so marking all the time is harmless and keeps sockets opened before exit started
// usable after it starts.
const ExitBypassMark uint32 = 0x534f4c31 // "SOL1"

var bypassMark atomic.Uint32

// EnableExitBypassMark makes every peer socket opened from now on carry ExitBypassMark. It needs
// CAP_NET_ADMIN; the daemon calls it at start only when it holds that capability.
func EnableExitBypassMark() { bypassMark.Store(ExitBypassMark) }

// exitBypassMark is the mark to set, or 0.
func exitBypassMark() uint32 { return bypassMark.Load() }

var networkMarker atomic.Pointer[func(int) error]

// SetNetworkMarker installs the privileged peer-socket operation before
// peer transports start. Any failure prevents use of that socket.
func SetNetworkMarker(mark func(int) error) { networkMarker.Store(&mark); EnableExitBypassMark() }

package daemon

// What the node wants from the Android shell's VPN, and what it has (design/SOLNET.md
// "Android"). The shell owns the VPN (consent, VpnService.Builder, the descriptor); the node owns
// the decision of what it should capture. The node publishes its wish in sol.solnet.status
// ("vpn") and as a "solnet_vpn" event whenever it changes; the shell reconciles: it establishes,
// rebuilds or stops the VPN to match, and hands each new interface over solnet-vpn.sock with the
// mode it built. Nothing polls.
//
//   - want "private": Solnet and System routing are on. Only my /48 and the resolver are routed;
//     IPv4 and every other address stay on the phone's network.
//   - want "exit": Internet via Anchor is on (and the Android exit layer is built in). Everything
//     is routed into the VPN; the node keeps my /48 and the resolver on Solnet and sends the rest
//     only through the Anchor's tunnel, or drops it while there is none (fail closed). The shell
//     keeps its own copy of an exit-mode descriptor, so the capture outlives a node crash.
//   - want "off": neither. The shell stops the VPN, and Android's normal routing and DNS return.
//
// The exit wish is persisted (vpnExitFile) so a restarted node keeps asking for the capture and
// accepts the shell's retained interface again before the exit controller has run.

import (
	"sync"
)

// EvSolnetVPN is the event that carries the node's VPN wish (solnetVPN) when it changes.
const EvSolnetVPN = "solnet_vpn"

// vpnExitFile marks, in the data dir, that the exit capture is wanted (Android).
const vpnExitFile = "solnet-vpn-exit"

// solnetVPN is the "vpn" part of sol.solnet.status on Android and the data of EvSolnetVPN.
type solnetVPN struct {
	// Want is what the VPN should capture: "off", "private" or "exit".
	Want string `json:"want"`
	// Attached is what the shell handed over and the node holds now: "none", "private" or "exit".
	Attached string `json:"attached"`
	// Solnet is whether Solnet is on here: an interface can only be attached while it is, so a
	// shell holding an exit-mode interface hands it over again when this turns true.
	Solnet bool `json:"solnet"`
	// Local4 is the IPv4 address an exit-mode VPN carries (with want "exit"); its IPv6 address is
	// this device's Solnet address (status "address"), its DNS the resolver (status "dns").
	Local4 string `json:"local4,omitempty"`
}

// vpnState is the node's side of the Android VPN. Safe for concurrent use.
type vpnState struct {
	mu       sync.Mutex
	loaded   bool
	listen   bool          // solnet-vpn.sock is accepting handoffs
	exit     bool          // the exit capture is wanted (persisted)
	attached string        // "", "private", "exit"
	dev      any           // the attached interface (a *vpnDevice), so a late Close of an old one changes nothing
	wake     chan struct{} // closed and replaced on every change of attached or exit
	last     solnetVPN     // the wish last emitted
}

// changedLocked wakes everyone waiting for a change. Called with mu held.
func (v *vpnState) changedLocked() {
	if v.wake != nil {
		close(v.wake)
	}
	v.wake = make(chan struct{})
}

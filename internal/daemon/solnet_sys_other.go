//go:build !linux

package daemon

import (
	"net/http"
	"net/netip"

	"github.com/apv022/sol/sdk/go/sol"
	"golang.zx2c4.com/wireguard/tun"
)

// noSystemRouter: system mode is not built on this OS yet (macOS needs a privileged helper or
// a Network Extension, design/SOLNET.md). User mode keeps working.
type noSystemRouter struct{}

func newSolnetRouter(*Daemon) SolnetRouter { return noSystemRouter{} }

// Up is honestly not implemented here.
func (noSystemRouter) Up(netip.Addr, netip.Prefix, netip.Addr) (tun.Device, string, string, error) {
	return nil, "", "", sol.Errorf("not_implemented", "system routing is not built for this OS yet; user mode (the proxy and sol nc) works")
}

// Down has nothing to undo.
func (noSystemRouter) Down(string) {}

func (d *Daemon) startSolnetVPN() {}

func siblingBrowserEnabled() bool { return false }

func routingBroker() string { return "" }
func (*Daemon) authorizeRouting(*http.Request) (any, error) {
	return nil, sol.Errorf("not_implemented", "Linux only")
}

func splitAction() string { return "" }
func (*Daemon) checkPrivateRoute(*http.Request) (any, error) {
	return nil, sol.Errorf("not_implemented", "Linux only")
}
func (*Daemon) repairSplit(*http.Request) (any, error) {
	return nil, sol.Errorf("not_implemented", "Linux only")
}

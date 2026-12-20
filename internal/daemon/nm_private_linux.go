package daemon

import (
	"context"
	_ "embed"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

//go:embed nm_private.py
var nmPrivate string

// One socket owns one unprivileged bus client. The child exits when the
// socket closes, including on a daemon crash. Never adopt an existing sol0.
type nmRouter struct {
	managed bool
	control *net.UnixConn
	done    chan struct{}
	adapter *os.Process
}

func (r *nmRouter) Down(_ string) {
	if r.control != nil {
		r.control.Close()
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			// The D-Bus connection owns the volatile profile. Never leave
			// its client alive after a failed or cancelled activation.
			r.abortAdapter()
		}
		r.adapter = nil
		r.control = nil
	}
}

func (r *nmRouter) abortAdapter() {
	if r.adapter != nil {
		_ = r.adapter.Kill()
		<-r.done
		r.adapter = nil
	}
}

func (r *nmRouter) Up(addr netip.Addr, prefix netip.Prefix, dns netip.Addr) (tun.Device, string, string, error) {
	fail := func(err error) (tun.Device, string, string, error) { r.Down(""); return nil, "", "", err }
	if !addr.Is6() || !addr.IsPrivate() || !prefix.Contains(addr) || prefix.Bits() != 48 || dns != solnetDNS(prefix.Addr().As16()) || r.control != nil {
		return nil, "", "", errors.New("invalid private interface request")
	}
	routes, err := os.Open("/proc/net/ipv6_route")
	if err != nil {
		return fail(err)
	}
	err = routeConflict(routes, prefix, "")
	routes.Close()
	if err != nil {
		return fail(err)
	}
	if _, err := net.InterfaceByName(solnetIfName); err == nil {
		return fail(errors.New("sol0 already exists. Turn off the previous private routing session before enabling NetworkManager"))
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return fail(err)
	}
	in, out := os.NewFile(uintptr(pair[0]), "control"), os.NewFile(uintptr(pair[1]), "adapter")
	defer out.Close()
	control, err := net.FileConn(in)
	in.Close()
	if err != nil {
		return fail(err)
	}
	cmd := exec.Command("/usr/bin/python3", "-I", "-c", nmPrivate, addr.String(), dns.String())
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.ExtraFiles = []*os.File{out}
	if err := cmd.Start(); err != nil {
		control.Close()
		return fail(errors.New("NetworkManager private routing requires Python 3 and GIO"))
	}
	out.Close()
	r.control = control.(*net.UnixConn)
	r.adapter = cmd.Process
	done := make(chan struct{})
	r.done = done
	go func() { _ = cmd.Wait(); close(done) }()
	r.control.SetReadDeadline(time.Now().Add(22 * time.Second))
	return r.receive(addr)
}

func (r *nmRouter) receive(addr netip.Addr) (tun.Device, string, string, error) {
	return r.receivePhase(addr, false)
}

func (r *nmRouter) receivePhase(addr netip.Addr, activating bool) (tun.Device, string, string, error) {
	fail := func(err error) (tun.Device, string, string, error) { r.Down(""); return nil, "", "", err }
	buf, extra := make([]byte, 48), make([]byte, syscall.CmsgSpace(4))
	n, oob, flags, _, err := r.control.ReadMsgUnix(buf, extra)
	// Timeout and a closed bus client carry no descriptor. Never use
	// byte counts from an unsuccessful recvmsg to index its buffers.
	if err != nil {
		// Closing the control fd alone does not stop a process still
		// loading GIO. It could activate sol0 after we returned an error.
		r.abortAdapter()
		return fail(errors.New("NetworkManager activation did not finish. Check the local session and retry private routing"))
	}
	var fds []int
	msgs, _ := syscall.ParseSocketControlMessage(extra[:oob])
	for _, msg := range msgs {
		rights, _ := syscall.ParseUnixRights(&msg)
		fds = append(fds, rights...)
	}
	truncated := flags&(syscall.MSG_CTRUNC|syscall.MSG_TRUNC) != 0
	// A slow interpreter must not leave only a fraction of a second to
	// configure the interface. Grant one activation window after preflight
	// (4s D-Bus request + 8s interface and resolver verification).
	if !activating && !truncated && oob == 0 && string(buf[:n]) == "ready" {
		if err := r.control.SetDeadline(time.Now().Add(12 * time.Second)); err != nil {
			return fail(err)
		}
		if _, err := r.control.Write([]byte("activate")); err != nil {
			return fail(err)
		}
		return r.receivePhase(addr, true)
	}
	reply := string(buf[:n])
	if !activating || truncated || (reply != "1" && reply != "dnsmasq") || len(fds) != 1 {
		for _, fd := range fds {
			syscall.Close(fd)
		}
		switch string(buf[:n]) {
		case "uplink":
			return fail(errors.New("NetworkManager needs an active primary connection with DNS to keep .sol private. Check the uplink and retry private routing"))
		case "permission":
			if r.managed {
				return fail(errors.New("NetworkManager denied the Sol background service. If this computer already uses the systemd-resolved stub, ask its administrator to review the resolved-client role in LINUX_NETWORK.md. Private routing stayed off"))
			}
			return fail(errors.New("NetworkManager denied private routing. Enable it from an active local desktop session with permission to control your own connections"))
		case "plain":
			return fail(errors.New("A file listing ordinary DNS servers cannot route .sol separately. " + privateDNSHelp))
		case "guard":
			return fail(errors.New("NetworkManager dnsmasq needs a dedicated local .sol zone and a fixed loopback resolver. " + privateDNSHelp))
		case "resolver":
			return fail(errors.New("NetworkManager could not verify the active split DNS resolver. " + privateDNSHelp))
		case "conflict":
			return fail(errors.New("another connection already manages .sol DNS"))
		}
		return fail(errors.New("Private routing unavailable. Check NetworkManager, split DNS, Python GIO and TUN access or use Services → Open without DNS"))
	}
	fd := fds[0]
	syscall.CloseOnExec(fd)
	dev, name, err := tun.CreateUnmonitoredTUNFromFD(fd)
	if err != nil {
		syscall.Close(fd)
		return fail(err)
	}
	iface, e := net.InterfaceByName(name)
	if name != solnetIfName || e != nil || iface.MTU != 1280 {
		dev.Close()
		return fail(errors.New("unexpected NetworkManager interface"))
	}
	addrs, e := iface.Addrs()
	if e == nil {
		for _, a := range addrs {
			if a.String() == netip.PrefixFrom(addr, 48).String() {
				resolver := "systemd-resolved"
				if reply == "dnsmasq" {
					resolver = reply
				}
				return trackNMDevice(dev, r.done), name, resolver, nil
			}
		}
	}
	dev.Close()
	return fail(errors.New("NetworkManager did not configure the private address"))
}

const privateDNSHelp = "System routing stayed off. Use Devices → Services → Open without DNS, or ask your administrator about the resolved stub or guarded NetworkManager dnsmasq in LINUX_NETWORK.md. Terminal setup cannot change the resolver."

// Only query a private name once the plugin owns the exact route and the
// TUN is answering. A failed NSS check rolls back this volatile profile.
func (*nmRouter) verifyAttached(ctx context.Context, resolver, dns string) error {
	if resolver == "dnsmasq" && checkLinuxRoute(ctx, dns, true) != resolver {
		return errors.New("The system lookup through NetworkManager dnsmasq failed. " + privateDNSHelp)
	}
	return nil
}

func (*nmRouter) networkManager() {}

// The nonpersistent Go TUN attachment can outlive NM's activation. Break
// the host read loop as soon as the adapter exits, including on scope loss.
type nmDevice struct {
	tun.Device
	once sync.Once
	err  error
}

func (d *nmDevice) Close() error {
	d.once.Do(func() { d.err = d.Device.Close() })
	return d.err
}

func trackNMDevice(dev tun.Device, done <-chan struct{}) tun.Device {
	d := &nmDevice{Device: dev}
	go func() { <-done; _ = d.Close() }()
	return d
}

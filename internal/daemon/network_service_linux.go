package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/apv022/sol/internal/transport"
	"golang.zx2c4.com/wireguard/tun"
)

// The system manager opens both ends. Sol receives one connected fd, never
// a reusable secret or permission to open the root-only listener. The kernel
// attaches the post-drop sender credentials to every packet.
type networkRequest struct {
	Barrier uint64 `json:",omitempty"`
	Op      string
	Slot    int
	Address netip.Addr
	Subnets []netip.Prefix
}
type networkReply struct {
	Barrier       uint64 `json:",omitempty"`
	Resumed       bool   `json:",omitempty"`
	Error, Detail string
	Guarded       bool
}

var errNetworkChannel = errors.New("Sol network service unavailable. Check the system unit and restart the managed Sol session")

func inheritedNetworkFD(name string) *os.File {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" || os.Getenv("LISTEN_FDNAMES") != name {
		return nil
	}
	syscall.CloseOnExec(3)
	return os.NewFile(3, name)
}

func networkPacket(c *net.UnixConn, v any, uid uint32, pid *int32) (int, error) {
	var buf [4096]byte
	extra := make([]byte, syscall.CmsgSpace(syscall.SizeofUcred)+syscall.CmsgSpace(4))
	n, m, flags, _, err := c.ReadMsgUnix(buf[:], extra)
	if err != nil {
		return -1, err
	}
	msgs, err := syscall.ParseSocketControlMessage(extra[:m])
	var cred *syscall.Ucred
	var fds []int
	bad := err != nil || flags&(syscall.MSG_CTRUNC|syscall.MSG_TRUNC) != 0
	for i := range msgs {
		if f, e := syscall.ParseUnixRights(&msgs[i]); e == nil {
			fds = append(fds, f...)
			continue
		}
		if u, e := syscall.ParseUnixCredentials(&msgs[i]); e == nil && cred == nil {
			cred = u
			continue
		}
		bad = true
	}
	if pid != nil {
		if cred == nil || cred.Uid != uid || cred.Pid <= 1 || (*pid != 0 && *pid != cred.Pid) {
			bad = true
		} else {
			*pid = cred.Pid
		}
	}
	dec := json.NewDecoder(bytes.NewReader(buf[:n]))
	dec.DisallowUnknownFields()
	if bad || len(fds) > 1 || dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		for _, fd := range fds {
			syscall.Close(fd)
		}
		return -1, errNetworkChannel
	}
	if len(fds) == 1 {
		return fds[0], nil
	}
	return -1, nil
}

func sendNetworkPacket(c *net.UnixConn, v any, fd int) error {
	b, err := json.Marshal(v)
	if err != nil || len(b) > 4096 {
		return errNetworkChannel
	}
	var rights []byte
	if fd >= 0 {
		rights = syscall.UnixRights(fd)
	}
	_, _, err = c.WriteMsgUnix(b, rights, nil)
	return err
}

type networkLease struct {
	barrier uint64
	mu      sync.Mutex
	conn    *net.UnixConn
	role    string
}

// Never accept policy or device descriptors over a user-created socket.
func rootChannel(c *net.UnixConn) bool {
	raw, e := c.SyscallConn()
	if e != nil {
		return false
	}
	root := false
	if raw.Control(func(fd uintptr) {
		u, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		typ, te := syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_TYPE)
		root = e == nil && u.Uid == 0 && te == nil && typ == syscall.SOCK_SEQPACKET
	}) != nil {
		return false
	}
	return root
}

var managedNetwork = sync.OnceValue(func() *networkLease {
	if os.Geteuid() == 0 || androidShell() {
		return nil
	}
	f := inheritedNetworkFD("sol-network")
	if f == nil {
		return nil
	}
	defer f.Close()
	s := new(networkLease)
	conn, err := net.FileConn(f)
	if err != nil {
		return s
	}
	var ok bool
	if s.conn, ok = conn.(*net.UnixConn); !ok || !rootChannel(s.conn) {
		s.conn = nil
		conn.Close()
		return s
	}
	r, _, _ := s.call(networkRequest{Op: "role"}, -1, "")
	s.role = r.Detail
	return s
})

// systemd keeps the connected SEQPACKET socket alive across a broker
// restart. A request can still be queued, or the dead process may have
// consumed it without replying. On the restart notice send a read-only
// barrier behind it. Only one caller holds mu. The ordered barrier reply
// proves that no reply to a lost request can arrive later.
//
// Never replay a mutation or a socket descriptor. If its outcome is
// uncertain, report that fact and keep the channel usable for cleanup.
func (s *networkLease) exchange(q networkRequest, fd int, result *networkReply) (int, error) {
	c := s.conn
	if err := sendNetworkPacket(c, q, fd); err != nil {
		return -1, err
	}
	var pending uint64
	for {
		var r networkReply
		got, err := networkPacket(c, &r, 0, nil)
		if err != nil {
			return -1, err
		}
		if !r.Resumed && r.Barrier == 0 {
			*result = r
			return got, nil
		}
		if got >= 0 {
			syscall.Close(got)
			return -1, errNetworkChannel
		}
		if r.Resumed {
			if r != (networkReply{Resumed: true}) {
				return -1, errNetworkChannel
			}
			s.barrier++
			pending = s.barrier
			if err := sendNetworkPacket(c, networkRequest{Op: "role", Barrier: pending}, -1); err != nil {
				return -1, err
			}
			continue
		}
		if r.Barrier > s.barrier || r.Error != "" || r.Guarded || r.Detail != s.role {
			return -1, errNetworkChannel
		}
		if r.Barrier != pending {
			continue
		} // a previous call received its original reply
		pending = 0
		switch q.Op {
		case "guarded", "health", "client", "anchor", "capable", "check":
			if fd < 0 {
				if err := sendNetworkPacket(c, q, -1); err != nil {
					return -1, err
				}
				continue
			}
		}
		result.Error = "network service restarted while handling this request. Check network status before retrying"
		return -1, nil
	}
}

func (s *networkLease) call(q networkRequest, fd int, want string) (r networkReply, dev tun.Device, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return r, nil, errNetworkChannel
	}
	c := s.conn
	c.SetDeadline(time.Now().Add(20 * time.Second))
	got, err := s.exchange(q, fd, &r)
	if err != nil || (got >= 0) != (want != "" && r.Error == "") {
		if got >= 0 {
			syscall.Close(got)
		}
		c.Close()
		s.conn = nil
		return r, nil, errNetworkChannel
	}
	if r.Error != "" {
		return r, nil, errors.New(r.Error)
	}
	if got >= 0 {
		var name string
		dev, name, err = tun.CreateUnmonitoredTUNFromFD(got)
		if err != nil || name != want {
			if dev != nil {
				dev.Close()
			}
			return r, nil, errNetworkChannel
		}
	}
	return r, dev, nil
}
func (s *networkLease) run(q networkRequest) error { _, _, err := s.call(q, -1, ""); return err }
func (s *networkLease) reason(op string) string {
	if err := s.run(networkRequest{Op: op}); err != nil {
		return err.Error()
	}
	return ""
}
func (s *networkLease) mark(fd int) error {
	_, _, err := s.call(networkRequest{Op: "mark"}, fd, "")
	return err
}

// managedExitTUN can hold the existing queue across a change of session.
// Keep the old and new file lifetimes independent. Only wrap descriptors
// received from the managed exit service, never a private or Android TUN.
type managedExitTUN struct{ tun.Device }

func (d managedExitTUN) retain() tun.Device {
	raw, err := d.File().SyscallConn()
	if err != nil {
		return nil
	}
	var dup uintptr
	var errno syscall.Errno
	if err = raw.Control(func(fd uintptr) {
		dup, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_DUPFD_CLOEXEC, 0)
	}); err != nil || errno != 0 {
		return nil
	}
	// The duplicate refers to the exact same open TUN, with the same flags.
	t, _, err := tun.CreateUnmonitoredTUNFromFD(int(dup))
	if err != nil {
		return nil
	}
	return managedExitTUN{t}
}

type managedClient struct{ *networkLease }
type managedAnchor struct{ *networkLease }

func (c managedClient) Available() string { return c.reason("client") }
func (c managedClient) Guard(p netip.Prefix) error {
	if p.Bits() != 48 || p != p.Masked() {
		return errNetworkChannel
	}
	return c.run(networkRequest{Op: "guard", Address: p.Addr()})
}
func (c managedClient) Guarded() (bool, error) {
	r, _, err := c.call(networkRequest{Op: "guarded"}, -1, "")
	return r.Guarded, err
}
func assignmentSlot(a transport.ExitAssignment) int {
	if !a.Valid() {
		return -1
	}
	for i := 0; i < exitSlots; i++ {
		b := exitSlotAssignment(i)
		if b.Client4 == a.Client4 && b.Client6 == a.Client6 && b.Anchor4 == a.Anchor4 && b.Anchor6 == a.Anchor6 {
			return i
		}
	}
	return -1
}
func (c managedClient) Open(a transport.ExitAssignment) (tun.Device, error) {
	_, d, e := c.call(networkRequest{Op: "open", Slot: assignmentSlot(a)}, -1, exitClientIf)
	if e != nil {
		return nil, e
	}
	return managedExitTUN{d}, nil
}
func (c managedClient) Switch(a transport.ExitAssignment) error {
	return c.run(networkRequest{Op: "switch", Slot: assignmentSlot(a)})
}
func (c managedClient) Health() string { return c.reason("health") }
func (c managedClient) Close() error   { return c.run(networkRequest{Op: "close"}) }
func (c managedClient) Unguard() error { return c.run(networkRequest{Op: "off"}) }

func (a managedAnchor) Available() string { return a.reason("anchor") }
func (a managedAnchor) Cleanup() error    { return a.run(networkRequest{Op: "cleanup"}) }
func (a managedAnchor) CheckHomeLAN(p []netip.Prefix) error {
	return a.run(networkRequest{Op: "check", Subnets: p})
}
func (a managedAnchor) Serve(i int, b transport.ExitAssignment) (tun.Device, func() error, error) {
	if i < 0 || assignmentSlot(b) != i {
		return nil, nil, errNetworkChannel
	}
	_, dev, e := a.call(networkRequest{Op: "serve", Slot: i, Subnets: b.HomeLAN}, -1, exitAnchorIf+strconv.Itoa(i))
	if e != nil {
		return nil, nil, e
	}
	dns, e := startExitDNS([]netip.Addr{b.Anchor4, b.Anchor6}, systemResolvers("/etc/resolv.conf"))
	release := func() error { return a.run(networkRequest{Op: "release", Slot: i}) }
	if e != nil {
		dev.Close()
		return nil, nil, errors.Join(e, release())
	}
	return managedExitTUN{dev}, func() error { dns.Close(); return release() }, nil
}

// A headless operator may explicitly select resolved. Desktops retain NM.
type managedPrivate struct{ *networkLease }

func (p managedPrivate) Up(addr netip.Addr, prefix netip.Prefix, dns netip.Addr) (tun.Device, string, string, error) {
	if !addr.Is6() || prefix != netip.PrefixFrom(addr, 48).Masked() || dns != solnetDNS(prefix.Addr().As16()) {
		return nil, "", "", errNetworkChannel
	}
	r, d, e := p.call(networkRequest{Op: "private", Address: addr}, -1, solnetIfName)
	return d, solnetIfName, r.Detail, e
}
func (p managedPrivate) Down(string) {} // resolved drops the per-link scope with the device

func checkedPeerSocket(fd int, uid uint32) error {
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Uid != uid || st.Mode&syscall.S_IFMT != syscall.S_IFSOCK {
		return errNetworkChannel
	}
	domain, e := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_DOMAIN)
	if e != nil || domain != syscall.AF_INET && domain != syscall.AF_INET6 {
		return errNetworkChannel
	}
	proto, e := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_PROTOCOL)
	if e != nil || proto != syscall.IPPROTO_TCP && proto != syscall.IPPROTO_UDP {
		return errNetworkChannel
	}
	typ, e := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE)
	if e != nil || proto == syscall.IPPROTO_TCP && typ != syscall.SOCK_STREAM || proto == syscall.IPPROTO_UDP && typ != syscall.SOCK_DGRAM {
		return errNetworkChannel
	}
	if _, e := syscall.Getpeername(fd); !errors.Is(e, syscall.ENOTCONN) {
		return errNetworkChannel
	}
	a, _ := syscall.Getsockname(fd)
	switch v := a.(type) {
	case *syscall.SockaddrInet4:
		if v.Port != 0 {
			return errNetworkChannel
		}
	case *syscall.SockaddrInet6:
		if v.Port != 0 {
			return errNetworkChannel
		}
	default:
		return errNetworkChannel
	}
	m, e := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_MARK)
	if e != nil || m != 0 {
		return errNetworkChannel
	}
	return nil
}

type networkServer struct {
	uid    uint32
	role   string
	client linuxExitClient
	anchor linuxExitAnchor
	opened int
	slots  [exitSlots]func() error
}

func (s *networkServer) dispatch(q networkRequest, fd int, r *networkReply) (tun.Device, error) {
	if (q.Op == "mark") != (fd >= 0) || q.Slot < 0 || q.Slot >= exitSlots || len(q.Subnets) > 64 {
		return nil, errNetworkChannel
	}
	for _, p := range q.Subnets {
		if !privateSubnet(p) || p != p.Masked() || exitPool4.Overlaps(p) || exitPool6.Overlaps(p) {
			return nil, errNetworkChannel
		}
	}
	switch q.Op {
	case "role":
		r.Detail = s.role
		return nil, nil
	case "private":
		if s.role == "client" || !validSolAddress(q.Address) {
			return nil, errNetworkChannel
		}
		if _, e := net.InterfaceByName(solnetIfName); e == nil {
			return nil, errors.New("sol0 already in use")
		}
		prefix := netip.PrefixFrom(q.Address, 48).Masked()
		dev, _, detail, e := (linuxRouter{}).Up(q.Address, prefix, solnetDNS(prefix.Addr().As16()))
		r.Detail = detail
		return dev, e
	}
	if s.role == "anchor" {
		switch q.Op {
		case "capable":
			return nil, networkReason(exitPlatformReason())
		case "anchor":
			return nil, networkReason(s.anchor.Available())
		case "cleanup":
			for _, stop := range s.slots {
				if stop != nil {
					return nil, errNetworkChannel
				}
			}
			return nil, s.anchor.Cleanup()
		case "check":
			return nil, s.anchor.CheckHomeLAN(q.Subnets)
		case "serve":
			if s.slots[q.Slot] != nil {
				return nil, errNetworkChannel
			}
			if err := networkReason(s.anchor.Available()); err != nil {
				return nil, err
			}
			if e := s.anchor.CheckHomeLAN(q.Subnets); e != nil {
				return nil, e
			}
			a := exitSlotAssignment(q.Slot)
			a.HomeLAN = q.Subnets
			d, stop, e := s.anchor.serve(q.Slot, a, false)
			if e == nil {
				s.slots[q.Slot] = stop
			}
			return d, e
		case "release":
			// Following helper recovery a live Sol still owns its original
			// descriptors. Only retire the specific, now closed, owned slot.
			if s.slots[q.Slot] == nil {
				if !transitGone(q.Slot) {
					return nil, errors.New("transit device still active")
				}
				table := exitNftTable + "_" + exitAnchorIf + strconv.Itoa(q.Slot)
				if owned, e := ownedExitTable(s.anchor.dir, table); !owned || e != nil {
					return nil, e
				}
				_, e := exitRun("", "nft", "delete", "table", "inet", table)
				return nil, e
			}
			if stop := s.slots[q.Slot]; stop != nil {
				if !transitGone(q.Slot) {
					return nil, errors.New("transit device still active")
				}
				if err := stop(); err != nil {
					return nil, err
				}
				s.slots[q.Slot] = nil
			}
			return nil, nil
		}
		return nil, errors.New("network service is configured for Anchor forwarding only")
	}
	c := &s.client
	switch q.Op {
	case "client":
		return nil, networkReason(c.Available())
	case "mark":
		if e := checkedPeerSocket(fd, s.uid); e != nil {
			return nil, e
		}
		return nil, syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_MARK, int(transport.ExitBypassMark))
	case "guard":
		if !validSolAddress(q.Address) || netip.PrefixFrom(q.Address, 48).Masked().Addr() != q.Address {
			return nil, errNetworkChannel
		}
		return nil, c.Guard(netip.PrefixFrom(q.Address, 48))
	case "guarded":
		var err error
		r.Guarded, err = c.Guarded()
		return nil, err
	case "open":
		if g, e := c.Guarded(); !g || e != nil || s.opened >= 0 {
			return nil, errNetworkChannel
		}
		d, e := c.Open(exitSlotAssignment(q.Slot))
		if e == nil {
			s.opened = q.Slot
		}
		return d, e
	case "switch":
		if q.Slot != s.opened {
			return nil, errNetworkChannel
		}
		return nil, c.Switch(exitSlotAssignment(q.Slot))
	case "health":
		return nil, networkReason(c.Health())
	case "close":
		s.opened = -1
		return nil, c.Close()
	case "off":
		s.opened = -1
		return nil, c.Unguard()
	}
	return nil, errors.New("network service is configured for client routing only")
}
func validSolAddress(a netip.Addr) bool {
	return a.Is6() && a.Zone() == "" && a.As16()[0] == 0xfd && a.As16()[6] == 0 && a.As16()[7] == 0
}
func networkReason(reason string) error {
	if reason != "" {
		return errors.New(reason)
	}
	return nil
}

// Never remove forwarding restrictions while another process retains
// a live TUN descriptor, even if it lost the control channel.
func transitGone(i int) bool {
	ifs, e := net.Interfaces()
	if e != nil {
		return false
	}
	for _, dev := range ifs {
		if dev.Name == exitAnchorIf+strconv.Itoa(i) {
			return false
		}
	}
	return true
}

// A helper crash must not restart the UI, the TUN owner or any applications.
// Only systemd can preserve this one already-authorized connection. No
// tunnel, peer socket, path or credential is persisted across boots.
func storeChannel(c *net.UnixConn, pid int32, remove bool) error {
	address := os.Getenv("NOTIFY_SOCKET")
	if address == "" {
		return errNetworkChannel
	}
	// Use one unconnected datagram. Go's connected Unix datagram API
	// rejects WriteMsgUnix, including calls with a nil destination.
	bus, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(bus)
	to := &syscall.SockaddrUnix{Name: address}
	name := "FDNAME=sol-peer-" + strconv.Itoa(int(pid))
	if remove {
		return syscall.Sendmsg(bus, []byte("FDSTOREREMOVE=1\n"+name), nil, to, 0)
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var sendErr error
	err = raw.Control(func(fd uintptr) {
		sendErr = syscall.Sendmsg(bus, []byte("FDSTORE=1\n"+name), syscall.UnixRights(int(fd)), to, 0)
	})
	return errors.Join(err, sendErr)
}

func networkFDs(names string, count string) (int, int, int32) {
	if names == "sol-control" && count == "1" {
		return 3, -1, 0
	}
	f := strings.Split(names, ":")
	if count != "2" || len(f) != 2 {
		return -1, -1, 0
	}
	if f[0] == "sol-control" || f[1] == "sol-control" {
		i := 0
		if f[1] == "sol-control" {
			i = 1
		}
		value, ok := strings.CutPrefix(f[1-i], "sol-peer-")
		pid, e := strconv.ParseInt(value, 10, 32)
		if ok && e == nil && pid > 1 && strconv.FormatInt(pid, 10) == value {
			return 3 + i, 4 - i, int32(pid)
		}
	}
	return -1, -1, 0
}

func (s *networkServer) session(c *net.UnixConn, pid int32) {
	defer c.Close()
	if !rootChannel(c) {
		return
	}
	registered := pid > 1
	if registered {
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if sendNetworkPacket(c, networkReply{Resumed: true}, -1) != nil {
			_ = storeChannel(c, pid, true)
			return
		}
	} else {
		c.SetReadDeadline(time.Now().Add(30 * time.Second))
	}
	for {
		var q networkRequest
		fd, e := networkPacket(c, &q, s.uid, &pid)
		if e != nil {
			break
		}
		if q.Barrier != 0 && (!registered || q.Op != "role" || fd >= 0) {
			if fd >= 0 {
				syscall.Close(fd)
			}
			break
		}
		if !registered {
			if q.Op != "role" || fd >= 0 || storeChannel(c, pid, false) != nil {
				if fd >= 0 {
					syscall.Close(fd)
				}
				break
			}
			registered = true
			c.SetReadDeadline(time.Time{})
		}
		r := networkReply{Barrier: q.Barrier}
		d, e := s.dispatch(q, fd, &r)
		if fd >= 0 {
			syscall.Close(fd)
		}
		if e != nil {
			r.Error = e.Error()
		}
		send := -1
		if d != nil {
			send = int(d.File().Fd())
		}
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		e = sendNetworkPacket(c, r, send)
		if d != nil {
			d.Close()
		}
		if e != nil {
			break
		}
	}
	if registered {
		_ = storeChannel(c, pid, true)
	}
	for i, stop := range s.slots {
		if stop != nil {
			if transitGone(i) {
				_ = stop()
			}
			s.slots[i] = nil
		}
	}
	if s.opened >= 0 {
		_ = s.client.Close()
		s.opened = -1
	} // never remove the guard on EOF
}

// ServeNetwork accepts only the root-owned socket supplied by systemd. All
// routing arguments are reconstructed here, never command strings from Sol.
func ServeNetwork(uid uint32, role string) error {
	listener, peer, pid := networkFDs(os.Getenv("LISTEN_FDNAMES"), os.Getenv("LISTEN_FDS"))
	if listener < 0 || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Geteuid() != 0 || uid == 0 || !exitCapable() || role != "client" && role != "resolved-client" && role != "anchor" {
		return errNetworkChannel
	}
	syscall.CloseOnExec(listener)
	f := os.NewFile(uintptr(listener), "sol-control")
	defer f.Close()
	l, e := net.FileListener(f)
	if e != nil {
		return e
	}
	defer l.Close()
	u, ok := l.(*net.UnixListener)
	if !ok {
		return errNetworkChannel
	}
	dir := fmt.Sprintf("/var/lib/sol-netd-%d", uid)
	s := networkServer{uid: uid, role: role, opened: -1, client: linuxExitClient{dir: dir}, anchor: linuxExitAnchor{dir: dir}}
	if peer >= 0 {
		syscall.CloseOnExec(peer)
		f := os.NewFile(uintptr(peer), "sol-peer")
		conn, err := net.FileConn(f)
		f.Close()
		if err != nil {
			return err
		}
		c, ok := conn.(*net.UnixConn)
		if !ok {
			conn.Close()
			return errNetworkChannel
		}
		s.session(c, pid)
	}
	for {
		c, e := u.AcceptUnix()
		if e != nil {
			return e
		}
		s.session(c, 0)
	}
}

func (a managedAnchor) managedForwarding() bool {
	return a.role == "anchor" && a.reason("capable") == ""
}

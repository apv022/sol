package daemon

import (
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestNetworkRequestDeny(t *testing.T) {
	for _, q := range []networkRequest{
		{Op: "exec"}, {Op: "mark"}, {Op: "switch", Slot: 0}, {Op: "open", Slot: exitSlots}, {Op: "open", Slot: -1},
		{Op: "guard", Address: netip.MustParseAddr("2001:db8::")}, {Op: "guard", Address: netip.MustParseAddr("fd01::1")},
		{Op: "private", Address: netip.MustParseAddr("fd00::1%evil")}, {Op: "check", Subnets: []netip.Prefix{exitPool6}},
		{Op: "check", Subnets: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}},
		{Op: "check", Subnets: []netip.Prefix{netip.MustParsePrefix("10.77.0.1/24")}},
	} {
		for _, role := range []string{"client", "anchor"} {
			s := networkServer{role: role, opened: -1}
			if _, e := s.dispatch(q, -1, new(networkReply)); e == nil {
				t.Fatalf("accepted %+v as %s", q, role)
			}
		}
	}
	for i := 0; i < exitSlots; i++ {
		a := exitSlotAssignment(i)
		if assignmentSlot(a) != i {
			t.Fatal(i)
		}
		a.Client4 = exitSlotAssignment((i + 1) % exitSlots).Client4
		a.Anchor4 = exitSlotAssignment((i + 1) % exitSlots).Anchor4
		if !a.Valid() || assignmentSlot(a) != -1 {
			t.Fatal("mixed slot")
		}
	}
}

func TestNetworkPeerFD(t *testing.T) {
	uid := uint32(os.Getuid())
	for _, typ := range []int{syscall.SOCK_STREAM, syscall.SOCK_DGRAM} {
		fd, e := syscall.Socket(syscall.AF_INET, typ, 0)
		if e != nil {
			t.Fatal(e)
		}
		defer syscall.Close(fd)
		if checkedPeerSocket(fd, uid) != nil || checkedPeerSocket(fd, uid+1) == nil {
			t.Fatal("ownership check")
		}
		if e = syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); e != nil {
			t.Fatal(e)
		}
		if checkedPeerSocket(fd, uid) == nil {
			t.Fatal("accepted bound socket")
		}
	}
	if checkedPeerSocket(int(os.Stdin.Fd()), uid) == nil {
		t.Fatal("accepted nonsocket")
	}
}

func TestNetworkPacket(t *testing.T) {
	pair, e := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET, 0)
	if e != nil {
		t.Fatal(e)
	}
	if e = syscall.SetsockoptInt(pair[0], syscall.SOL_SOCKET, syscall.SO_PASSCRED, 1); e != nil {
		t.Fatal(e)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "test")
		defer f.Close()
		c, e := net.FileConn(f)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c.(*net.UnixConn)
	}
	a, b := conn(pair[0]), conn(pair[1])
	var pid int32
	uid := uint32(os.Getuid())
	test := func(data string, rights []byte, user uint32, ok bool) {
		t.Helper()
		if _, _, e := b.WriteMsgUnix([]byte(data), rights, nil); e != nil {
			t.Fatal(e)
		}
		got, e := networkPacket(a, new(networkRequest), user, &pid)
		if got >= 0 {
			syscall.Close(got)
		}
		if ok != (e == nil) {
			t.Fatalf("packet %q uid=%d: %v", data, user, e)
		}
	}
	const role = `{"Op":"role"}`
	test(role, nil, uid, true)
	test(role, nil, uid+1, false)
	test(role, syscall.UnixRights(0, 0), uid, false)
	test(role+role, nil, uid, false)
	test(`{"Op":"role","path":"ignored"}`, nil, uid, false)
	test(role+string(make([]byte, 5000)), nil, uid, false)
	pid++
	test(role, nil, uid, false)
}

func TestNetworkFDStore(t *testing.T) {
	for _, tc := range []struct {
		names, count string
		l, p         int
		pid          int32
	}{
		{"sol-control", "1", 3, -1, 0},
		{"sol-control:sol-peer-819", "2", 3, 4, 819},
		{"sol-peer-900:sol-control", "2", 4, 3, 900},
		{"sol-peer-2", "1", -1, -1, 0},
		{"sol-control:sol-peer-2", "1", -1, -1, 0},
		{"sol-control:sol-control", "2", -1, -1, 0},
		{"sol-control:sol-peer-1", "2", -1, -1, 0},
		{"sol-control:sol-peer-0", "2", -1, -1, 0},
		{"sol-control:sol-peer--5", "2", -1, -1, 0},
		{"sol-control:sol-peer-008", "2", -1, -1, 0},
		{"sol-control:sol-peer-2147483648", "2", -1, -1, 0},
	} {
		if l, p, pid := networkFDs(tc.names, tc.count); l != tc.l || p != tc.p || pid != tc.pid {
			t.Fatalf("%+v got %d,%d,%d", tc, l, p, pid)
		}
	}
}

func TestNetworkFDStoreDelivery(t *testing.T) {
	addr := &net.UnixAddr{Net: "unixgram", Name: t.TempDir() + "/notify"}
	receiver, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	t.Setenv("NOTIFY_SOCKET", addr.Name)
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pair[1])
	f := os.NewFile(uintptr(pair[0]), "test")
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i, want := range []string{"FDSTORE=1\nFDNAME=sol-peer-123", "FDSTOREREMOVE=1\nFDNAME=sol-peer-123"} {
		if e := storeChannel(c.(*net.UnixConn), 123, i != 0); e != nil {
			t.Fatal(e)
		}
		var buf, rights [128]byte
		receiver.SetReadDeadline(time.Now().Add(time.Second))
		n, m, _, _, err := receiver.ReadMsgUnix(buf[:], rights[:])
		if err != nil || string(buf[:n]) != want {
			t.Fatalf("store delivery: %q %v", buf[:n], err)
		}
		msgs, e := syscall.ParseSocketControlMessage(rights[:m])
		if e != nil || len(msgs) != 1-i {
			t.Fatal("bad rights count", e)
		}
		if i == 0 {
			fd, e := syscall.ParseUnixRights(&msgs[0])
			if e != nil || len(fd) != 1 {
				t.Fatal(e)
			}
			defer syscall.Close(fd[0])
			if _, e := syscall.Write(fd[0], []byte("Z")); e != nil {
				t.Fatal(e)
			}
			if n, e := syscall.Read(pair[1], buf[:]); e != nil || n != 1 || buf[0] != 'Z' {
				t.Fatal("wrong socket")
			}
		}
	}
}

// The helper may die on either side of recvmsg. Drive the real ordered
// socket protocol with and without the original reply, including the
// late barrier suppressed on the next call. Never repeat a mutation.
func TestNetworkResume(t *testing.T) {
	for _, tc := range []struct {
		op                       string
		queued, replay, mismatch bool
	}{
		{"guarded", false, true, false},
		{"health", false, true, false},
		{"guarded", true, false, false},
		{"off", true, false, false},
		{"off", false, false, false},
		{"switch", false, false, false},
		{"guarded", false, false, true},
	} {
		t.Run(tc.op, func(t *testing.T) {
			pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			conn := func(fd int) *net.UnixConn {
				f := os.NewFile(uintptr(fd), "resume")
				defer f.Close()
				c, e := net.FileConn(f)
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { c.Close() })
				c.SetDeadline(time.Now().Add(3 * time.Second))
				return c.(*net.UnixConn)
			}
			client, server := conn(pair[0]), conn(pair[1])
			lease := networkLease{conn: client, role: "client"}
			send := func(r networkReply) {
				t.Helper()
				if e := sendNetworkPacket(server, r, -1); e != nil {
					t.Fatal(e)
				}
			}
			read := func(op string) networkRequest {
				t.Helper()
				var req networkRequest
				fd, e := networkPacket(server, &req, 0, nil)
				if e != nil || fd >= 0 || req.Op != op {
					t.Fatalf("want %s, got %+v fd=%d err=%v", op, req, fd, e)
				}
				return req
			}
			result := make(chan error, 1)
			call := func(op string) {
				go func() { result <- lease.run(networkRequest{Op: op}) }()
			}
			call(tc.op)
			if !tc.queued {
				read(tc.op)
			}
			send(networkReply{Resumed: true})
			if tc.queued {
				read(tc.op)
				send(networkReply{})
			}
			barrier := read("role").Barrier
			if barrier == 0 {
				t.Fatal("missing synchronization request")
			}
			if tc.mismatch {
				send(networkReply{Barrier: barrier, Detail: "anchor"})
				if <-result == nil || lease.conn != nil {
					t.Fatal("accepted a different role")
				}
				return
			}
			send(networkReply{Barrier: barrier, Detail: "client"})
			if tc.replay {
				read(tc.op)
				send(networkReply{})
			}
			if e := <-result; (e == nil) != (tc.queued || tc.replay) {
				t.Fatalf("unexpected result %v", e)
			}
			call("client")
			read("client")
			send(networkReply{Error: "following reply"})
			if err := <-result; err == nil || err.Error() != "following reply" {
				t.Fatalf("lost synchronization %v", err)
			}
		})
	}
}

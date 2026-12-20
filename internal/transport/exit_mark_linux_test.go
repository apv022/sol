//go:build linux

package transport

import (
	"context"
	"net"
	"os"
	"syscall"
	"testing"
)

func sockMark(t *testing.T, c syscall.Conn) int {
	t.Helper()
	rc, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var mark int
	var gerr error
	_ = rc.Control(func(fd uintptr) { mark, gerr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK) })
	if gerr != nil {
		t.Fatal(gerr)
	}
	return mark
}

// TestExitBypassMarkOnPeerSockets: once enabled, dialed and accepted peer sockets carry the
// bypass mark, so the client's exit policy routing keeps them outside the tunnel.
func TestExitBypassMarkOnPeerSockets(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("SO_MARK needs CAP_NET_ADMIN")
	}
	EnableExitBypassMark()
	defer bypassMark.Store(0)
	ln, err := listenPeerTCP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	acc := make(chan net.Conn, 1)
	go func() { c, _ := ln.Accept(); acc <- c }()
	c, err := (&Clearnet{}).Dial(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	in := <-acc
	defer in.Close()
	if m := sockMark(t, c.(*net.TCPConn)); uint32(m) != ExitBypassMark {
		t.Fatalf("dialed mark %#x", m)
	}
	if m := sockMark(t, in.(*net.TCPConn)); uint32(m) != ExitBypassMark {
		t.Fatalf("accepted mark %#x", m)
	}
	bypassMark.Store(0)
	c2, err := (&Clearnet{}).Dial(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if m := sockMark(t, c2.(*net.TCPConn)); m != 0 {
		t.Fatalf("mark %#x while disabled", m)
	}
}

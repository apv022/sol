//go:build linux && sol_exit_lab

package transport

import (
	"net"
	"testing"
	"time"
)

func TestExitPackets(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(time.Second))
	b.SetDeadline(time.Now().Add(time.Second))
	valid := true
	p := &exitPackets{Conn: a, valid: func() bool { return valid }, done: make(chan struct{})}
	q := &exitPackets{Conn: b, valid: func() bool { return true }, done: make(chan struct{})}
	for _, ok := range []bool{true, false} {
		valid = ok
		go q.WriteTo([]byte("test"), nil)
		var buf [32]byte
		n, _, err := p.ReadFrom(buf[:])
		if ok && (err != nil || string(buf[:n]) != "test") {
			t.Fatalf("frame: %d %v", n, err)
		}
		if !ok && (err != net.ErrClosed || n != 0) {
			t.Fatal("retired frame delivered")
		}
	}
	select {
	case <-p.done:
	default:
		t.Fatal("missing retirement signal")
	}
	if _, err := p.WriteTo([]byte("test"), nil); err != net.ErrClosed {
		t.Fatal("sent retired frame")
	}
}

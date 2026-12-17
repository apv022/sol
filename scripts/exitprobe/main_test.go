package main

import (
	"bytes"
	"net"
	"testing"
)

func TestObserverDNS(t *testing.T) {
	peer := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 12345}
	q := []byte{4, 2, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 1, 'x', 0, 0, 1, 0, 1}
	for i := range q {
		if answer(q[:i], peer, "53") != nil {
			t.Fatalf("accepted %d-byte truncation", i)
		}
	}
	for typ, addr := range map[byte][]byte{1: net.ParseIP(hosts[0]).To4(), 28: net.ParseIP(hosts[1]).To16()} {
		q[16] = typ
		got := answer(q, peer, "53")
		if len(got) != len(q)+12+len(addr) || !bytes.Equal(got[:2], q[:2]) || !bytes.HasSuffix(got, addr) || got[7] != 1 {
			t.Fatalf("type %d: %x", typ, got)
		}
		if answer(got, peer, "53") != nil {
			t.Fatal("answered a response")
		}
	}
}

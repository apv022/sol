package daemon

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
)

func TestExitPrivateDNS(t *testing.T) {
	var lookups atomic.Int32
	addr := netip.MustParseAddr("127.0.0.1")
	f, err := startExitDNS([]netip.Addr{addr}, func() []string { lookups.Add(1); return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	server := addr.String() + ":" + strconv.Itoa(exitDNSPort)
	for _, tcp := range []bool{false, true} {
		for _, name := range []string{"home.sol.", "web.lab.SoL.", "sol."} {
			for _, typ := range []dns.Type{dns.TypeA, dns.TypeAAAA, dns.Type(65)} {
				q := dns.Question{Name: dns.MustNewName(name), Class: dns.ClassINET, Type: typ}
				req := dns.Message{Header: dns.Header{ID: 881, RecursionDesired: true}, Questions: []dns.Question{q}}
				raw, e := req.Pack()
				if e != nil {
					t.Fatal(e)
				}
				reply, e := dnsExchange(context.Background(), server, raw, tcp)
				if e != nil {
					t.Fatal(e)
				}
				var m dns.Message
				if m.Unpack(reply) != nil || !m.Response || m.ID != req.ID || m.RCode != dns.RCodeNameError || len(m.Questions) != 1 || m.Questions[0] != q || len(m.Answers) != 0 {
					t.Fatalf("tcp=%v unexpected reply %+v", tcp, m)
				}
			}
		}
	}
	if lookups.Load() != 0 {
		t.Fatal("private question reached resolver selection")
	}
	m := dns.Message{Questions: []dns.Question{{Name: dns.MustNewName("notsol.test."), Class: dns.ClassINET, Type: dns.TypeA}}}
	raw, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	f.exchange(raw, false)
	if lookups.Load() != 1 {
		t.Fatal("ordinary question did not reach resolver selection")
	}
	m.Questions = append(m.Questions, dns.Question{Name: dns.MustNewName("home.sol."), Class: dns.ClassINET, Type: dns.TypeA})
	mixed, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range [][]byte{nil, raw[:12], mixed} {
		if _, err := f.exchange(q, true); err == nil {
			t.Fatal("accepted malformed or multiple questions")
		}
	}
	if lookups.Load() != 1 {
		t.Fatal("malformed or mixed questions reached resolver selection")
	}
}

// A stub can keep a TCP session open after a successful answer. Neither
// that connection nor a silent upstream may delay revocation or reassignment.
func TestExitDNSCloseCancelsWorkers(t *testing.T) {
	upstream, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	addr := netip.MustParseAddr("127.0.0.1")
	f, err := startExitDNS([]netip.Addr{addr}, func() []string { return []string{upstream.LocalAddr().String()} })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := net.DialTimeout("tcp", f.tcp[0].Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	query := func(name string) []byte {
		t.Helper()
		q := dns.Message{Questions: []dns.Question{{Name: dns.MustNewName(name), Class: dns.ClassINET, Type: dns.TypeA}}}
		raw, e := q.Pack()
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	if err := writeDNSTCP(c, query("home.sol.")); err != nil {
		t.Fatal(err)
	}
	if _, err := readDNSTCP(c); err != nil {
		t.Fatal(err)
	}
	u, err := net.DialUDP("udp4", nil, f.udp[0].LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	if _, err = u.Write(query("test.invalid.")); err != nil {
		t.Fatal(err)
	}
	upstream.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err = upstream.ReadFromUDP(make([]byte, 512)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown still waiting for a DNS socket")
	}
}

// A stub may pipeline address queries behind a stalled reverse lookup on
// the same stream after falling back to TCP. Verify out-of-order replies,
// local private denial, and immediate cancellation on revocation.
func TestExitDNSPipeline(t *testing.T) {
	up, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	f, err := startExitDNS([]netip.Addr{netip.MustParseAddr("127.0.0.1")}, func() []string { return []string{up.Addr().String()} })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := net.DialTimeout("tcp", f.tcp[0].Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	deadline := time.Now().Add(2 * time.Second)
	c.SetDeadline(deadline)
	up.(*net.TCPListener).SetDeadline(deadline)
	send := func(id uint16, name string, typ dns.Type) {
		t.Helper()
		m := dns.Message{Header: dns.Header{ID: id}, Questions: []dns.Question{{Name: dns.MustNewName(name), Class: dns.ClassINET, Type: typ}}}
		b, e := m.Pack()
		if e != nil {
			t.Fatal(e)
		}
		if e = writeDNSTCP(c, b); e != nil {
			t.Fatal(e)
		}
	}
	receive := func(id uint16, code dns.RCode) {
		t.Helper()
		b, e := readDNSTCP(c)
		if e != nil {
			t.Fatal(e)
		}
		var m dns.Message
		if m.Unpack(b) != nil || !m.Response || m.ID != id || m.RCode != code {
			t.Fatalf("unexpected answer %+v", m)
		}
	}
	accept := func() (net.Conn, dns.Message) {
		t.Helper()
		conn, e := up.Accept()
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { conn.Close() })
		conn.SetDeadline(deadline)
		b, e := readDNSTCP(conn)
		if e != nil {
			t.Fatal(e)
		}
		var m dns.Message
		if e = m.Unpack(b); e != nil {
			t.Fatal(e)
		}
		return conn, m
	}
	send(1, "20.50.168.192.in-addr.arpa.", dns.TypePTR)
	_, slow := accept()
	if slow.ID != 1 {
		t.Fatal("expected reverse lookup")
	}
	send(2, "home.sol.", dns.TypeAAAA)
	receive(2, dns.RCodeNameError)
	send(3, "www.lab.test.", dns.TypeA)
	second, fast := accept()
	if fast.ID != 3 {
		t.Fatal("wrong question reached upstream")
	}
	fast.Response = true
	b, e := fast.Pack()
	if e != nil {
		t.Fatal(e)
	}
	if e = writeDNSTCP(second, b); e != nil {
		t.Fatal(e)
	}
	receive(3, dns.RCodeSuccess)
	start := time.Now()
	f.Close()
	if time.Since(start) > time.Second || len(f.sem) != 0 {
		t.Fatal("worker still waiting on reverse lookup")
	}
}

func TestExitDNSPipelineFailureIsPerQuestion(t *testing.T) {
	f, err := startExitDNS([]netip.Addr{netip.MustParseAddr("127.0.0.1")}, func() []string { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := net.DialTimeout("tcp", f.tcp[0].Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	for i, tt := range []struct {
		name string
		want dns.RCode
	}{{"www.lab.test.", dns.RCodeServerFailure}, {"home.sol.", dns.RCodeNameError}} {
		q := dns.Message{Header: dns.Header{ID: uint16(i + 1)}, Questions: []dns.Question{{Name: dns.MustNewName(tt.name), Type: dns.TypeA, Class: dns.ClassINET}}}
		b, err := q.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if err = writeDNSTCP(c, b); err != nil {
			t.Fatal(err)
		}
		reply, err := readDNSTCP(c)
		if err != nil {
			t.Fatal(err)
		}
		var m dns.Message
		if m.Unpack(reply) != nil || !m.Response || m.ID != q.ID || m.RCode != tt.want || len(m.Questions) != 1 || m.Questions[0] != q.Questions[0] {
			t.Fatalf("unexpected %+v", m)
		}
	}
}

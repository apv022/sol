package daemon

import (
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"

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
				reply, e := dnsExchange(server, raw, tcp)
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

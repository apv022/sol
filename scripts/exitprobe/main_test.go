package main

import (
	"bytes"
	"encoding/json"
	"testing"

	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
)

func TestAnswer(t *testing.T) {
	q := []byte{4, 2, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 3, 'w', 'w', 'w', 3, 'l', 'a', 'b', 4, 't', 'e', 's', 't', 0, 0, 1, 0, 1}
	for i := range 17 {
		if _, r := answer(q[:i]); r != nil {
			t.Fatalf("accepted %d-byte truncation", i)
		}
	}
	for typ, addr := range map[byte][]byte{1: pub4.AsSlice(), 28: pub6.AsSlice()} {
		q[len(q)-3] = typ
		name, got := answer(q)
		if name != "www.lab.test" || !bytes.Equal(got[:2], q[:2]) || !bytes.HasSuffix(got, addr) || got[7] != 1 {
			t.Fatalf("type %d: %s %x", typ, name, got)
		}
		if _, r := answer(got); r != nil {
			t.Fatal("answered a response")
		}
	}
	other := append([]byte(nil), q...)
	other[13] = 'x'
	other[17] = 'z' // "xww.zab.test" is not under lab.test
	if _, r := answer(other); r == nil || r[3]&15 != 3 {
		t.Fatalf("expected NXDOMAIN: %x", r)
	}
}

func TestGet(t *testing.T) {
	var v any
	_ = json.Unmarshal([]byte(`{"exit":{"state":"active","serve":{"clients":[{"device":"a","connected":true}]}},"devices":[{"id":"x","address":"fd::1"},{"id":"y","address":"fd::2"}],"n":3}`), &v)
	for path, want := range map[string]string{"exit.state": "active", "devices[id=y].address": "fd::2", "exit.serve.clients#": "1",
		"exit.serve.clients[device=a].connected": "true", "n": "3"} {
		if got, ok := get(v, path); !ok || got != want {
			t.Errorf("%s = %q %v, want %q", path, got, ok, want)
		}
	}
	if _, ok := get(v, "exit.missing"); ok {
		t.Error("missing key found")
	}
}

func TestLabEDNS(t *testing.T) {
	for _, legacy := range []string{"0", "1"} {
		t.Setenv("EXITPROBE_LEGACY_DNS", legacy)
		for _, withOPT := range []bool{true, false} {
			q := dns.Message{Header: dns.Header{ID: 81}, Questions: []dns.Question{{Name: dns.MustNewName("www.lab.test."), Type: dns.TypeAAAA, Class: dns.ClassINET}}}
			if withOPT {
				var h dns.ResourceHeader
				if err := h.SetEDNS0(1400, 0, true); err != nil {
					t.Fatal(err)
				}
				q.Additionals = []dns.Resource{{Header: h, Body: &dns.OPTResource{}}}
			}
			packet, err := q.Pack()
			if err != nil {
				t.Fatal(err)
			}
			_, reply := answer(packet)
			var r dns.Message
			if err := r.Unpack(reply); err != nil || r.ID != 81 || !r.Response || len(r.Answers) != 1 {
				t.Fatal("invalid reply", err)
			}
			if !withOPT || legacy == "1" {
				if len(r.Additionals) != 0 {
					t.Fatal("unexpected OPT")
				}
				continue
			}
			if len(r.Additionals) != 1 || r.Additionals[0].Header.Type != dns.TypeOPT || !r.Additionals[0].Header.DNSSECAllowed() || r.Additionals[0].Header.Class != 1232 {
				t.Fatal("missing EDNS(0) response")
			}
		}
	}
}

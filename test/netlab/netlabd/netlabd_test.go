package main

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func query(name string, qtype uint16, edns bool) []byte {
	msg := []byte{0x12, 0x34, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range splitLabels(name) {
		msg = append(msg, byte(len(l)))
		msg = append(msg, l...)
	}
	msg = append(msg, 0, byte(qtype>>8), byte(qtype), 0, 1)
	if edns {
		binary.BigEndian.PutUint16(msg[10:], 1)
		msg = append(msg, 0, 0, typeOPT, 0x10, 0, 0, 0, 0, 0, 0, 0)
	}
	return msg
}

func splitLabels(name string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(name); i++ {
		if i == len(name) || name[i] == '.' {
			out = append(out, name[start:i])
			start = i + 1
		}
	}
	return out
}

func TestAnswer(t *testing.T) {
	z := zone{"www.public.test": {netip.MustParseAddr("203.0.113.80"), netip.MustParseAddr("2001:db8:80::80")},
		"*.wild.test": {netip.MustParseAddr("203.0.113.9")}}
	for _, tc := range []struct {
		name    string
		qtype   uint16
		rcode   string
		answers int
	}{
		{"www.public.test", typeA, "NOERROR", 1},
		{"WWW.Public.Test", typeAAAA, "NOERROR", 1},
		{"www.public.test", typeHTTPS, "NODATA", 0},
		{"a.b.wild.test", typeA, "NOERROR", 1},
		{"git.homelab.sol", typeAAAA, "NXDOMAIN", 0},
		{"home.sol", typeHTTPS, "NXDOMAIN", 0},
	} {
		for _, edns := range []bool{false, true} {
			resp, e := answer(query(tc.name, tc.qtype, edns), z, 512)
			if e.Rcode != tc.rcode || e.Type != typeName(tc.qtype) {
				t.Errorf("%s %d: log %+v, want rcode %s", tc.name, tc.qtype, e, tc.rcode)
			}
			if resp == nil || resp[0] != 0x12 || resp[2]&0x80 == 0 {
				t.Fatalf("%s: bad response %x", tc.name, resp)
			}
			if got := int(binary.BigEndian.Uint16(resp[6:])); got != tc.answers {
				t.Errorf("%s %d: %d answers, want %d", tc.name, tc.qtype, got, tc.answers)
			}
			if wantAR := map[bool]uint16{false: 0, true: 1}[edns]; binary.BigEndian.Uint16(resp[10:]) != wantAR {
				t.Errorf("%s: additional count mismatch for edns=%v", tc.name, edns)
			}
		}
	}
	if resp, _ := answer([]byte{1, 2, 3}, z, 512); resp != nil {
		t.Error("garbage answered")
	}
}

func TestLz4Block(t *testing.T) {
	// "abcabcabcabcX": literals "abc", a match of 9 at offset 3 (overlapping), then a final literal.
	src := []byte{0x35, 'a', 'b', 'c', 3, 0, 0x10, 'X'}
	got, err := lz4Block(src, 13)
	if err != nil || string(got) != "abcabcabcabcX" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := lz4Block([]byte{0x35, 'a', 'b', 'c', 9, 0}, 13); err == nil {
		t.Fatal("bad offset accepted")
	}
	if _, err := decodeMozLz4([]byte("notmozlz4....")); err == nil {
		t.Fatal("bad magic accepted")
	}
}

func TestSelfSigned(t *testing.T) {
	c, err := selfSigned()
	if err != nil || len(c.Certificate) != 1 || c.PrivateKey == nil {
		t.Fatalf("selfSigned: %v %+v", err, c)
	}
}

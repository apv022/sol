package hosting

import (
	"strings"
	"testing"
)

const (
	onion = "aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dyp3kead.onion"
	i2p   = "aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dypq.b32.i2p"
)

func TestPlan(t *testing.T) {
	seen := map[string]bool{}
	for net, addr := range map[string]string{"onion": onion, "i2p": i2p} {
		for _, id := range []string{"h1", "h2"} {
			before, e := Plan("/tmp/private", id, net, "")
			if e != nil {
				t.Fatal(e)
			}
			p, e := Plan("/tmp/private", id, net, addr)
			if e != nil {
				t.Fatal(e)
			}
			if before.Socket != p.Socket || seen[p.Socket] || !strings.Contains(p.Instructions, addr) || !strings.Contains(p.Instructions, p.Socket) {
				t.Fatal(p)
			}
			seen[p.Socket] = true
		}
		for _, invalid := range []string{strings.ToUpper(addr), addr + ":80", addr + ".", addr + "/", addr + "\n", addr[:1], strings.Repeat("a", 56) + ".onion", strings.TrimSuffix(i2p, "q.b32.i2p") + "r.b32.i2p"} {
			if _, e := Plan("/tmp/private", "h1", net, invalid); e == nil {
				t.Fatal(invalid)
			}
		}
	}
	// Preserve the alphabet and version while changing the checksum.
	for _, x := range [][4]string{
		{"/tmp", "a", "onion", "b" + onion[1:]}, {"/tmp", "a", "onion", i2p}, {"/tmp", "a", "i2p", onion},
		{"/tmp", "a", "http", ""}, {"/tmp", "../escape", "onion", ""}, {"/tmp", "a\n[other]", "i2p", ""},
		{"relative", "a", "i2p", ""}, {"/a/../b", "a", "onion", ""}, {"/a,exec", "a", "i2p", ""}, {"/a #", "a", "onion", ""}, {"/" + strings.Repeat("a", 100), "a", "i2p", ""},
	} {
		if _, e := Plan(x[0], x[1], x[2], x[3]); e == nil {
			t.Fatal(x)
		}
	}
}

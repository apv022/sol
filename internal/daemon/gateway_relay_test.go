package daemon

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestRelayGrantBinding(t *testing.T) {
	a := GatewayRoute{Domain: "relay.example.org", Service: "events", Prefix: "/", Mode: "nostr-private", AccessHash: strings.Repeat("a", 64)}
	if a.validatePolicy() != nil {
		t.Fatal("valid private policy rejected")
	}
	for _, hash := range []string{"", "BAD", strings.Repeat("a", 63), strings.Repeat("A", 64)} {
		r := a
		r.AccessHash = hash
		if r.validatePolicy() == nil {
			t.Fatal("invalid credential verifier accepted")
		}
	}
	for _, mode := range []string{"read", "full", "nostr-public"} {
		r := a
		r.Mode = mode
		if r.validatePolicy() == nil {
			t.Fatal("silent downgrade")
		}
		r.AccessHash = ""
		if r.validatePolicy() != nil || r.binding() == a.binding() {
			t.Fatal(mode)
		}
		if mode == "read" && r.binding() != fmt.Sprintf("%x", sha256.Sum256([]byte("relay.example.org\x00events\x00/\x00read"))) {
			t.Fatal("changed c06870b HTTP binding")
		}
	}
	changed := a
	changed.AccessHash = strings.Repeat("b", 64)
	if changed.binding() == a.binding() {
		t.Fatal("different verifiers could pair")
	}
}

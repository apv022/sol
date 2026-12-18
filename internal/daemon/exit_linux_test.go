//go:build linux && sol_exit_lab

package daemon

import (
	"testing"
	"time"
)

func TestExitHandshake(t *testing.T) {
	for state, want := range map[string]string{
		"": "unknown", "bad": "unknown", "0": "pending", "1": "stale", "999": "recent", "1001": "unknown",
	} {
		if got := exitHandshake("private_key=ignored\nlast_handshake_time_sec="+state+"\n", time.Unix(1000, 0)); got != want {
			t.Fatalf("%q: %s", state, got)
		}
	}
}

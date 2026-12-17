package daemon

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPairedAppGrantIsSingleUseAndExpires(t *testing.T) {
	d := &Daemon{}
	c := pairedAppChoice{App: "demo", Channel: "trusted", Seq: 1}
	now := time.Now()
	d.pairedAppGrants.Store("phone", pairedAppGrant{Choice: c, Expires: now})
	if d.usePairedAppGrant("phone", c, now) {
		t.Fatal("accepted expired grant")
	}
	d.pairedAppGrants.Store("phone", pairedAppGrant{Choice: c, Expires: now.Add(time.Minute)})
	if d.usePairedAppGrant("other-phone", c, now) {
		t.Fatal("accepted grant for another device")
	}
	var wg sync.WaitGroup
	var successes atomic.Int32
	for range 16 {
		wg.Go(func() {
			if d.usePairedAppGrant("phone", c, now) {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("grant was accepted %d times", got)
	}
}

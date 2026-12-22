package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/sol/internal/blob"
	"github.com/apv022/sol/internal/blobnet"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/pairing"
	"github.com/apv022/sol/sdk/go/sol"
)

// reach connects d to other again after a restart forgot its peers.
func (d *daemon) reach(t *testing.T, other *daemon) {
	t.Helper()
	d.m.NoteEndpoints(other.kr.Endpoints())
	eventually(t, "a session after a restart", func() bool {
		if _, ok := d.m.Session(other.dev()); ok {
			return true
		}
		_, _ = d.m.Connect(context.Background(), other.kr.Person(), other.dev())
		return false
	})
}

func (d *daemon) id() string { return identity.ID(d.dev()) }

// offload runs one offload to other and returns the results by hash (hex).
func (d *daemon) offload(t *testing.T, other *daemon, hashes ...string) map[string]blobnet.OffloadUpdate {
	t.Helper()
	return collect(t, hashes, func(rep func(blobnet.OffloadUpdate)) error {
		return d.bn.Offload(context.Background(), other.id(), hashes, rep)
	})
}

func (d *daemon) restore(t *testing.T, hashes ...string) map[string]blobnet.OffloadUpdate {
	t.Helper()
	return collect(t, hashes, func(rep func(blobnet.OffloadUpdate)) error {
		return d.bn.Restore(context.Background(), hashes, rep)
	})
}

func (d *daemon) check(t *testing.T, hash string) blobnet.OffloadUpdate {
	t.Helper()
	return collect(t, []string{hash}, func(rep func(blobnet.OffloadUpdate)) error {
		return d.bn.Check(context.Background(), "", []string{hash}, rep)
	})[hash]
}

func collect(t *testing.T, hashes []string, run func(func(blobnet.OffloadUpdate)) error) map[string]blobnet.OffloadUpdate {
	t.Helper()
	out := map[string]blobnet.OffloadUpdate{}
	if err := run(func(u blobnet.OffloadUpdate) {
		if !u.Final() {
			return
		}
		h, _ := blobnet.ParseHash(u.Hash)
		if _, dup := out[h]; dup {
			t.Errorf("two results for %s", h[:8])
		}
		out[h] = u
	}); err != nil {
		t.Fatal(err)
	}
	if len(out) != len(hashes) {
		t.Fatalf("%d results for %d blobs", len(out), len(hashes))
	}
	return out
}

func (d *daemon) heldFor(t *testing.T, hash string, other *daemon) bool {
	t.Helper()
	m, err := d.blobs.Holds(hash)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := m[other.id()]
	return ok
}

// read reads a blob through the service, as an app would.
func (d *daemon) read(t *testing.T, hash string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := d.bn.Get(ctx, hash, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (d *daemon) corrupt(t *testing.T, hash string) {
	t.Helper()
	p := filepath.Join(d.blobDir, hash)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 1
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// set changes a tunable for one test.
func set[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func TestOffloadBlobs(t *testing.T) {
	a1, a2, b := aliceAndBob(t)
	a1.session(t, a2)
	big, bh := randomBlob(2*blob.ChunkSize+5, 1)
	small, sh := randomBlob(1000, 2)
	empty, eh := randomBlob(0, 3)
	for _, x := range [][]byte{big, small, empty} {
		a1.putBlob(t, x)
	}
	res := a1.offload(t, a2, bh, sh, eh)
	for h, u := range res {
		if u.State != blobnet.StateOffloaded || a1.blobs.Has(h) || !a2.blobs.Has(h) || !a2.heldFor(t, h, a1) {
			t.Fatalf("%s: %+v", h[:8], u)
		}
	}
	if res[bh].Freed != int64(len(big)) || res[eh].Freed != 0 {
		t.Fatalf("freed: %+v", res)
	}
	if u := a1.check(t, bh); u.State != blobnet.StateConfirmed || u.Size != int64(len(big)) {
		t.Fatalf("check: %+v", u)
	}

	// The holder keeps them through its own clean-ups.
	if removed, err := a2.bn.GC(); err != nil || len(removed) != 0 {
		t.Fatalf("GC on the holder: %v %v", removed, err)
	}
	if err := a2.blobs.Remove(bh); !errors.Is(err, blob.ErrHeld) {
		t.Fatalf("remove on the holder: %v", err)
	}
	if u := a2.offload(t, a1, bh)[bh]; u.Reason != blobnet.ReasonReliedOn || !a2.blobs.Has(bh) {
		t.Fatalf("offloading the last copy: %+v", u)
	}
	// Both survive a restart, and the bytes are readable from here.
	a1.restart()
	a2.restart()
	a1.reach(t, a2)
	if a1.bn.HeldBy(bh) != a2.id() || !a2.heldFor(t, bh, a1) {
		t.Fatal("forgotten after a restart")
	}
	if !bytes.Equal(a1.read(t, bh), big) || !bytes.Equal(a1.read(t, sh), small) || len(a1.read(t, eh)) != 0 {
		t.Fatal("reads other bytes")
	}

	// Only my own devices may ask.
	s := b.session(t, a1)
	for _, path := range []string{"hold", blob.Ref(bh) + "/hold", blob.Ref(bh) + "/unhold"} {
		method := http.MethodPost
		if path == "hold" {
			method = http.MethodGet
		}
		req, _ := http.NewRequest(method, "http://peer"+blobnet.Path+path, strings.NewReader(`{"id":"0123456789abcdef"}`))
		resp, err := s.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("a contact asking %s: %d", path, resp.StatusCode)
		}
	}

	// Back here, the other device may let go.
	if u := a1.restore(t, bh)[bh]; u.State != blobnet.StateRestored {
		t.Fatalf("restore: %+v", u)
	}
	eventually(t, "the release", func() bool { return !a2.heldFor(t, bh, a1) })
	if removed, err := a2.bn.GC(); err != nil || len(removed) != 1 || removed[0] != bh {
		t.Fatalf("GC after the release: %v %v", removed, err)
	}
	if !bytes.Equal(a1.blobBytes(t, bh), big) {
		t.Fatal("the restored copy differs")
	}
}

// TestOffloadChecksTheDisk: what counts is what the other device reads back from its disk.
func TestOffloadChecksTheDisk(t *testing.T) {
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	data, h := randomBlob(blob.ChunkSize+77, 4)
	a1.putBlob(t, data)
	a2.putBlob(t, data)
	a2.corrupt(t, h) // it says it has the blob, but a bit flipped
	if u := a1.offload(t, a2, h)[h]; u.State != blobnet.StateOffloaded {
		t.Fatalf("offload: %+v", u)
	}
	if !bytes.Equal(a2.blobBytes(t, h), data) {
		t.Fatal("confirmed a damaged copy")
	}
	// Damaged later: a check says so and changes nothing.
	a2.corrupt(t, h)
	if u := a1.check(t, h); u.State != blobnet.StateKept || u.Reason != blobnet.ReasonDamaged {
		t.Fatalf("check of a damaged copy: %+v", u)
	}
	// This device still has the bytes (it saved the file again): asking again repairs the other copy.
	a1.putBlob(t, data)
	if u := a1.offload(t, a2, h)[h]; u.State != blobnet.StateOffloaded || !bytes.Equal(a2.blobBytes(t, h), data) {
		t.Fatalf("repair: %+v", u)
	}

	// Damaged here before the offload: the other device refuses bytes that are not the blob, and
	// this copy stays for the person to look at.
	d2, h2 := randomBlob(5000, 5)
	a1.putBlob(t, d2)
	a1.corrupt(t, h2)
	if u := a1.offload(t, a2, h2)[h2]; u.State != blobnet.StateKept || !a1.blobs.Has(h2) || a2.blobs.Has(h2) {
		t.Fatalf("offloading a damaged blob: %+v", u)
	}
	if a1.check(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855").Reason != blobnet.ReasonMissing {
		t.Fatal("check of a blob nobody keeps")
	}
}

func TestOffloadWhenTheOtherDeviceCannot(t *testing.T) {
	set(t, &blobnet.HoldReserve, 1<<20)
	set(t, &blobnet.StallTimeout, 3*time.Second)
	set(t, &blobnet.HoldHeartbeat, 20*time.Millisecond)
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	data, h := randomBlob(blob.ChunkSize+1, 6)
	a1.putBlob(t, data)
	stays := func(what, reason string) {
		t.Helper()
		u := a1.offload(t, a2, h)[h]
		if u.State != blobnet.StateKept || u.Reason != reason || u.Message == "" {
			t.Errorf("%s: %+v", what, u)
		}
		if !bytes.Equal(a1.blobBytes(t, h), data) || a1.bn.HeldBy(h) != "" {
			t.Fatalf("%s: the copy here is gone", what)
		}
	}
	// Full: known before anything is copied.
	free := int64(3 << 20)
	a2.free.Store(&free)
	stays("full", blobnet.ReasonFull)
	if a2.blobs.Has(h) {
		t.Fatal("copied to a full disk")
	}
	if info := a1.bn.AskHolder(context.Background(), a2.id()); !info.OK || info.Free != 2<<20 {
		t.Fatalf("holder info: %+v", info)
	}
	a2.free.Store(nil)

	// A Sol without this: what it answers to the request.
	a2.oldBlobs.Store(true)
	stays("an older Sol", blobnet.ReasonOldVersion)
	if info := a1.bn.AskHolder(context.Background(), a2.id()); info.OK || info.Reason != blobnet.ReasonOldVersion {
		t.Fatalf("holder info of an older Sol: %+v", info)
	}
	a2.oldBlobs.Store(false)
	drop := func(r *http.Request) bool { return r.Method != http.MethodPost } // an empty answer
	a2.blobGate.Store(&drop)
	stays("an empty answer", blobnet.ReasonOffline)
	a2.blobGate.Store(nil)

	a2.stopNet()
	stays("away", blobnet.ReasonOffline)
	a2.startNet(a2.addr)
	eventually(t, "back", func() bool { s, ok := a1.m.Session(a2.dev()); return ok && s.Alive() })

	// The bytes stop coming while it copies.
	stop := make(chan struct{})
	g := func(r *http.Request) bool {
		if r.Method == http.MethodGet {
			select {
			case <-stop:
			case <-r.Context().Done():
			}
		}
		return true
	}
	a1.blobGate.Store(&g)
	stays("stalled", blobnet.ReasonStalled)
	close(stop)
	a1.blobGate.Store(nil)

	// It goes away while it copies (another blob: the last one may be there by now).
	data, h = randomBlob(blob.ChunkSize+2, 60)
	a1.putBlob(t, data)
	var once sync.Once
	stopped := make(chan struct{})
	g2 := func(r *http.Request) bool {
		if r.Method == http.MethodGet {
			once.Do(func() { go func() { defer close(stopped); a2.stopNet() }() })
			<-r.Context().Done()
		}
		return true
	}
	a1.blobGate.Store(&g2)
	stays("lost in the middle", blobnet.ReasonOffline)
	<-stopped
	a1.blobGate.Store(nil)
	a2.startNet(a2.addr)

	// And in the end it works, with nothing left over.
	eventually(t, "the offload", func() bool { return a1.offload(t, a2, h)[h].State == blobnet.StateOffloaded })
	if !bytes.Equal(a2.blobBytes(t, h), data) {
		t.Fatal("the other copy differs")
	}
	// Cancelled by the caller.
	d2, h2 := randomBlob(blob.ChunkSize, 7)
	a1.putBlob(t, d2)
	ctx, cancel := context.WithCancel(context.Background())
	g3 := func(r *http.Request) bool {
		if r.Method == http.MethodGet {
			cancel()
			<-r.Context().Done()
		}
		return true
	}
	a1.blobGate.Store(&g3)
	var last blobnet.OffloadUpdate
	_ = a1.bn.Offload(ctx, a2.id(), []string{h2}, func(u blobnet.OffloadUpdate) { last = u })
	a1.blobGate.Store(nil)
	if last.Reason != blobnet.ReasonCancelled || !a1.blobs.Has(h2) {
		t.Fatalf("cancelled: %+v", last)
	}
}

// TestOffloadReleasesLostAnswers: the other device promised, but the answer never arrived. The
// copy here stays, and the promise is taken back when the devices meet again.
func TestOffloadReleasesLostAnswers(t *testing.T) {
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	data, h := randomBlob(3000, 8)
	a1.putBlob(t, data)
	var once sync.Once
	blobnet.SetTestStage(func(s string) {
		if s == "held" {
			once.Do(func() { a2.m.Close() }) // its network dies before it can say so
		}
	})
	u := a1.offload(t, a2, h)[h]
	blobnet.SetTestStage(nil)
	if u.Reason != blobnet.ReasonOffline || !a1.blobs.Has(h) {
		t.Fatalf("lost answer: %+v", u)
	}
	if !a2.heldFor(t, h, a1) {
		t.Fatal("the test did not reach the promise")
	}
	a1.restart() // also over a restart of the asking device
	a2.restart()
	a1.reach(t, a2)
	eventually(t, "the promise to be taken back", func() bool { return !a2.heldFor(t, h, a1) })
	if !a1.blobs.Has(h) {
		t.Fatal("gone")
	}
}

// TestOffloadToEachOther: two devices offloading the same blobs to each other, all at once and
// over and over, never lose one.
func TestOffloadToEachOther(t *testing.T) {
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	a2.session(t, a1)
	blobs := map[string][]byte{}
	var hs []string
	for i := range 24 {
		b, h := randomBlob(2000+i, uint64(100+i))
		blobs[h] = b
		hs = append(hs, h)
		a1.putBlob(t, b)
		a2.putBlob(t, b)
	}
	freed := 0
	for range 4 {
		var wg sync.WaitGroup
		var r1, r2 map[string]blobnet.OffloadUpdate
		wg.Go(func() { r1 = a1.offload(t, a2, hs...) })
		wg.Go(func() { r2 = a2.offload(t, a1, hs...) })
		wg.Wait()
		for _, h := range hs {
			one, two := r1[h].State == blobnet.StateOffloaded, r2[h].State == blobnet.StateOffloaded
			if one && two {
				t.Fatalf("%s: both freed it: %+v %+v", h[:8], r1[h], r2[h])
			}
			if one || two {
				freed++
			}
			for _, u := range []blobnet.OffloadUpdate{r1[h], r2[h]} {
				if u.State == blobnet.StateKept && u.Reason != blobnet.ReasonCrossing && u.Reason != blobnet.ReasonReliedOn {
					t.Errorf("%s: %+v", h[:8], u)
				}
			}
			if !a1.blobs.Has(h) && !a2.blobs.Has(h) {
				t.Fatalf("%s is gone everywhere", h[:8])
			}
		}
		for _, d := range []*daemon{a1, a2} {
			d.restore(t, hs...)
		}
		eventually(t, "every promise returned", func() bool { return len(a1.blobs.Held()) == 0 && len(a2.blobs.Held()) == 0 })
	}
	if freed < len(hs)*2 {
		t.Errorf("only %d of %d were freed anywhere: they block each other", freed, 4*len(hs))
	}
	for h, b := range blobs {
		if !bytes.Equal(a1.blobBytes(t, h), b) || !bytes.Equal(a2.blobBytes(t, h), b) {
			t.Fatal("a copy differs")
		}
	}
}

// aliceAndMore is Alice with n devices that all know each other.
func aliceAndMore(t *testing.T, n int) []*daemon {
	t.Helper()
	a1, a2, _ := aliceAndBob(t)
	ds := []*daemon{a1, a2}
	ctx := context.Background()
	for len(ds) < n {
		kr, err := identity.NewDevice(t.TempDir(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		d := newDaemon(t, kr)
		link, err := a1.m.Invite(pairing.KindJoin)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.m.Join(ctx, link, ""); err != nil {
			t.Fatal(err)
		}
		// The others learn of it from the first device's list.
		b, err := a1.kr.Bundle()
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range ds[1:] {
			if err := x.kr.Adopt(b.Person, b.Devices); err != nil {
				t.Fatal(err)
			}
			x.m.NoteEndpoints(d.kr.Endpoints())
			if _, err := x.m.Connect(ctx, x.kr.Person(), d.dev()); err != nil {
				t.Fatal(err)
			}
			x.m.Keep(x.kr.Person(), d.dev())
		}
		ds = append(ds, d)
	}
	for _, x := range ds {
		for _, y := range ds {
			if x != y {
				x.session(t, y)
			}
		}
	}
	return ds
}

// TestOffloadStorm: three devices offload, restore, read, collect, restart and drop off at
// random. Whatever happens, every blob is whole on at least one device at every moment that
// can be looked at, and every device can read all of them in the end.
func TestOffloadStorm(t *testing.T) {
	set(t, &blobnet.OffloadCache, 20000)
	ds := aliceAndMore(t, 3)
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	blobs := map[string][]byte{}
	var hs []string
	for i := range 20 {
		b, h := randomBlob(3000+i, seed+uint64(i))
		blobs[h] = b
		hs = append(hs, h)
		ds[i%3].putBlob(t, b)
		ds[i%3].append(t, "files", "tree", `{"blob":"`+blob.Ref(h)+`"}`) // referenced: not garbage
	}
	anywhere := func(h string) bool {
		for range 3 { // a blob may move between two looks
			for _, d := range ds {
				if _, err := os.Stat(filepath.Join(d.blobDir, h)); err == nil {
					return true
				}
			}
		}
		return false
	}
	var ops atomic.Int64
	var wg sync.WaitGroup
	stop := time.Now().Add(4 * time.Second)
	// One lock per device: a restart swaps what the others would be using.
	var mu [3]sync.RWMutex
	for w := range 9 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(w)))
			for time.Now().Before(stop) {
				i := r.IntN(3)
				d, other := ds[i], ds[(i+1+r.IntN(2))%3]
				some := []string{}
				for range 1 + r.IntN(4) {
					some = append(some, hs[r.IntN(len(hs))])
				}
				ops.Add(1)
				if w == 0 {
					mu[i].Lock()
					if r.IntN(3) == 0 {
						d.restart()
					} else {
						d.stopNet()
						d.startNet(d.addr)
					}
					mu[i].Unlock()
					time.Sleep(150 * time.Millisecond)
					continue
				}
				mu[i].RLock()
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(1+r.IntN(2000))*time.Millisecond)
				switch r.IntN(6) {
				case 0, 1, 2:
					_ = d.bn.Offload(ctx, other.id(), some, nil)
				case 3:
					_ = d.bn.Restore(ctx, some, nil)
				case 4:
					if rd, err := d.bn.Get(ctx, some[0], ""); err == nil {
						if b, err := io.ReadAll(rd); err == nil && !bytes.Equal(b, blobs[some[0]]) {
							t.Error("read other bytes")
						}
					}
				case 5:
					_, _ = d.bn.GC()
				}
				cancel()
				mu[i].RUnlock()
				for _, h := range some {
					if !anywhere(h) {
						t.Errorf("%s is gone everywhere", h[:8])
						return
					}
				}
			}
		})
	}
	wg.Wait()
	t.Logf("%d operations", ops.Load())
	if t.Failed() {
		return
	}
	for _, d := range ds {
		eventually(t, "everything back", func() bool {
			for _, u := range d.restore(t, hs...) {
				if u.State != blobnet.StateRestored {
					return false
				}
			}
			return true
		})
	}
	for _, d := range ds {
		for h, b := range blobs {
			if !bytes.Equal(d.blobBytes(t, h), b) {
				t.Fatal("a copy differs")
			}
		}
	}
	eventually(t, "every promise returned", func() bool {
		return len(ds[0].blobs.Held())+len(ds[1].blobs.Held())+len(ds[2].blobs.Held()) == 0
	})
}

// TestOffloadMovesToAnotherDevice: the first holder is released only after the second confirmed.
func TestOffloadMovesToAnotherDevice(t *testing.T) {
	ds := aliceAndMore(t, 3)
	a, b, c := ds[0], ds[1], ds[2]
	data, h := randomBlob(9000, 9)
	a.putBlob(t, data)
	a.offload(t, b, h)
	c.stopNet()
	if u := a.offload(t, c, h)[h]; u.State != blobnet.StateKept || a.bn.HeldBy(h) != b.id() || !b.heldFor(t, h, a) {
		t.Fatalf("move to a device that is away: %+v", u)
	}
	c.startNet(c.addr)
	eventually(t, "the move", func() bool { return a.offload(t, c, h)[h].State == blobnet.StateOffloaded })
	if a.bn.HeldBy(h) != c.id() || !c.heldFor(t, h, a) {
		t.Fatal("not held by the second device")
	}
	eventually(t, "the first to be released", func() bool { return !b.heldFor(t, h, a) })
	// Everyone relies on c now; b offloading there too is fine, c offloading to b is not.
	if u := b.offload(t, c, h)[h]; u.State != blobnet.StateOffloaded {
		t.Fatalf("second device relying on it: %+v", u)
	}
	if u := c.offload(t, b, h)[h]; u.Reason != blobnet.ReasonReliedOn {
		t.Fatalf("the last copy: %+v", u)
	}
	a.restore(t, h)
	eventually(t, "a's promise returned", func() bool { return !c.heldFor(t, h, a) })
	if u := c.offload(t, a, h)[h]; u.Reason != blobnet.ReasonReliedOn {
		t.Fatalf("b still relies on it: %+v", u)
	}
	// b is taken off the person's devices: what it relied on does not matter any more.
	c.notMine.Store(b.id(), true)
	if u := c.offload(t, a, h)[h]; u.State != blobnet.StateOffloaded || !a.blobs.Has(h) {
		t.Fatalf("after b was removed: %+v", u)
	}
}

func TestOffloadCacheIsBounded(t *testing.T) {
	set(t, &blobnet.OffloadCache, 5000)
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	var hs []string
	blobs := map[string][]byte{}
	for i := range 6 {
		b, h := randomBlob(2000, uint64(200+i))
		a1.putBlob(t, b)
		hs = append(hs, h)
		blobs[h] = b
	}
	mine, mh := randomBlob(50000, 300) // not offloaded: never trimmed
	a1.putBlob(t, mine)
	a1.offload(t, a2, hs...)
	for _, h := range hs {
		if !bytes.Equal(a1.read(t, h), blobs[h]) {
			t.Fatal("reads other bytes")
		}
	}
	count := func() (n int) {
		for _, h := range hs {
			if a1.blobs.Has(h) {
				n++
			}
		}
		return n
	}
	eventually(t, "the cache to be trimmed", func() bool { return count() <= 2 })
	if !a1.blobs.Has(hs[5]) || !a1.blobs.Has(mh) {
		t.Fatal("trimmed the newest, or a file that was not offloaded")
	}
	// With the holder away nothing more goes, whatever the size.
	a2.stopNet()
	a1.stopNet()
	blobnet.OffloadCache = 0
	a1.startNet(a1.addr)
	n := count()
	a1.read(t, hs[5])
	time.Sleep(50 * time.Millisecond)
	if count() != n {
		t.Fatal("trimmed without a confirmation")
	}
}

// TestOffloadOverASlowLink: a link that is slow but moves is waited for, however long one range
// takes; one that hardly moves is given up.
func TestOffloadOverASlowLink(t *testing.T) {
	set(t, &blobnet.RangeTimeout, 400*time.Millisecond)
	set(t, &blobnet.StallTimeout, 400*time.Millisecond)
	set(t, &blobnet.HoldHeartbeat, 20*time.Millisecond)
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	data, h := randomBlob(blob.ChunkSize+100, 21)
	a1.putBlob(t, data)
	var pace atomic.Int64 // bytes per 20 ms
	pace.Store(100 << 10)
	a1.slow.Store(&pace)
	start := time.Now()
	last, steps := int64(-1), 0
	var res blobnet.OffloadUpdate
	_ = a1.bn.Offload(context.Background(), a2.id(), []string{h}, func(u blobnet.OffloadUpdate) {
		if u.State == blobnet.StateCopying {
			if u.Have < last || u.Have > u.Size {
				t.Errorf("progress went from %d to %d of %d", last, u.Have, u.Size)
			}
			last = u.Have
			steps++
		}
		res = u
	})
	if res.State != blobnet.StateOffloaded || steps < 5 {
		t.Fatalf("over a slow link: %+v after %s and %d steps", res, time.Since(start), steps)
	}
	if d := time.Since(start); d < 600*time.Millisecond {
		t.Fatalf("the link was not slow: %s", d)
	}
	d2, h2 := randomBlob(blob.ChunkSize, 22)
	a1.putBlob(t, d2)
	pace.Store(50)
	if u := a1.offload(t, a2, h2)[h2]; u.State != blobnet.StateKept || u.Reason != blobnet.ReasonStalled || !a1.blobs.Has(h2) {
		t.Fatalf("over a link that hardly moves: %+v", u)
	}
}

// TestReadDuringOffload: a stream that runs while its blob is offloaded goes on.
func TestReadDuringOffload(t *testing.T) {
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	data, h := randomBlob(2*blob.ChunkSize+9, 10)
	a1.putBlob(t, data)
	r, err := a1.bn.Get(context.Background(), h, "")
	if err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 1000)
	if _, err := io.ReadFull(r, head); err != nil {
		t.Fatal(err)
	}
	if u := a1.offload(t, a2, h)[h]; u.State != blobnet.StateOffloaded {
		t.Fatalf("offload: %+v", u)
	}
	rest, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(append(head, rest...), data) {
		t.Fatalf("the stream broke after %d bytes: %v", len(rest), err)
	}
}

// TestOffloadOnAnAnchor: an anchor copies pinned blobs by itself, but not back what it handed
// to another device.
func TestOffloadOnAnAnchor(t *testing.T) {
	a1, a2, _ := aliceAndBob(t)
	dl, err := a1.kr.AddDevice(a2.kr.DeviceKey(), a2.kr.PairKey(), "anchor", identity.FlagAnchor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	bnd, _ := a1.kr.Bundle()
	if err := a2.kr.Adopt(bnd.Person, dl); err != nil {
		t.Fatal(err)
	}
	a2.session(t, a1)
	data, h := randomBlob(4000, 11)
	a1.putBlob(t, data)
	if err := a1.bn.Pin([]string{h}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the anchor's copy", func() bool { return a2.blobs.Has(h) })
	if u := a2.offload(t, a1, h)[h]; u.State != blobnet.StateOffloaded {
		t.Fatalf("offload: %+v", u)
	}
	other, oh := randomBlob(4000, 12)
	a1.putBlob(t, other)
	if err := a1.bn.Pin([]string{oh}); err != nil { // makes the copier run
		t.Fatal(err)
	}
	eventually(t, "the next pinned blob", func() bool { return a2.blobs.Has(oh) })
	if a2.blobs.Has(h) {
		t.Fatal("copied back what it offloaded")
	}
	// Unpinned here, the promise still holds.
	if err := a1.bn.Unpin([]string{h}); err != nil {
		t.Fatal(err)
	}
	if removed, err := a1.bn.GC(); err != nil || a1.blobs.Has(h) == false {
		t.Fatalf("GC took the last copy: %v %v", removed, err)
	}
}

// TestOffloadedBlobDeletedForGood: emptying the Trash releases a content; then no promise keeps
// it anywhere.
func TestOffloadedBlobDeletedForGood(t *testing.T) {
	set(t, &blobnet.ReleaseGrace, 50*time.Millisecond)
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	data, h := randomBlob(4000, 13)
	a1.putBlob(t, data)
	a1.append(t, "files", "tree", `{"blob":"`+blob.Ref(h)+`"}`)
	a2.count(t, feeds.Address(a1.person(), "files", "tree"), 1)
	if u := a1.offload(t, a2, h)[h]; u.State != blobnet.StateOffloaded {
		t.Fatalf("offload: %+v", u)
	}
	a1.append(t, "files", "tree", `{"`+feeds.ReleaseField+`":["`+blob.Ref(h)+`"]}`)
	eventually(t, "the bytes to go everywhere", func() bool { return !a2.blobs.Has(h) && !a1.blobs.Has(h) })
	eventually(t, "the records to go", func() bool { return a1.bn.HeldBy(h) == "" && !a2.heldFor(t, h, a1) })
}

func TestOffloadALargeLibraryOfBlobs(t *testing.T) {
	a1, a2, _ := aliceAndBob(t)
	a1.session(t, a2)
	n := 600
	if testing.Short() {
		n = 100
	}
	var hs []string
	for i := range n {
		b, h := randomBlob(500+i, uint64(1000+i))
		a1.putBlob(t, b)
		hs = append(hs, h)
	}
	start := time.Now()
	for h, u := range a1.offload(t, a2, hs...) {
		if u.State != blobnet.StateOffloaded || a1.blobs.Has(h) {
			t.Fatalf("%+v", u)
		}
	}
	t.Logf("%d blobs in %s", n, time.Since(start))
	left, _ := os.ReadDir(a1.blobDir)
	for _, e := range left {
		if !strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("left over: %s", e.Name())
		}
	}
	a1.restart()
	a1.reach(t, a2)
	for _, h := range hs {
		if a1.bn.HeldBy(h) != a2.id() {
			t.Fatal(fmt.Sprint("forgotten: ", h))
		}
	}
}

// TestRemoveDeviceThatKeepsFiles: a device is not dropped from the list by accident while it
// has the only copies of files offloaded from here.
func TestRemoveDeviceThatKeepsFiles(t *testing.T) {
	laptop := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, nil)
	server := joinNode(t, laptop, nil)
	waitSession(t, laptop, server)
	do := admin(t, laptop)
	var hashes []string
	for i := range 3 {
		data, h := randomBlob(5000, uint64(40+i))
		if _, err := laptop.Blobs.Put(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	if err := laptop.Blobnet.Offload(t.Context(), server.DeviceID(), hashes[:2], func(u blobnet.OffloadUpdate) {
		if u.State == blobnet.StateKept {
			t.Errorf("kept: %+v", u)
		}
	}); err != nil {
		t.Fatal(err)
	}
	listed := func() bool {
		return slices.ContainsFunc(laptop.Devices(), func(d sold.DeviceInfo) bool { return d.ID == server.DeviceID() })
	}
	err := do("DELETE", "/admin/v1/devices/"+server.DeviceID(), nil, nil)
	if !errors.Is(err, sol.ErrConflict) || !strings.Contains(err.Error(), "2 files") || !listed() {
		t.Fatalf("removed a device that keeps files: %v", err)
	}
	if err := laptop.Blobnet.Restore(t.Context(), hashes[:1], func(blobnet.OffloadUpdate) {}); err != nil {
		t.Fatal(err)
	}
	if err = do("DELETE", "/admin/v1/devices/"+server.DeviceID(), nil, nil); !errors.Is(err, sol.ErrConflict) || !strings.Contains(err.Error(), "1 file ") {
		t.Fatalf("after bringing one back: %v", err)
	}
	if err = do("DELETE", "/admin/v1/devices/"+server.DeviceID()+"?force=1", nil, nil); err != nil || listed() {
		t.Fatalf("remove anyway: %v", err)
	}
}

package blob

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func holdStore(t *testing.T) (*Store, string) {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.Put(strings.NewReader("a song"))
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

func TestHoldKeepsTheCopy(t *testing.T) {
	s, h := holdStore(t)
	st, err := s.Verify(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Hold(h, "laptop", "id-1", st); err != nil {
		t.Fatal(err)
	}
	for _, reopened := range []bool{false, true} {
		if reopened { // a hold is on disk, not in memory
			if s, err = New(s.Dir); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Evict(h, nil); !errors.Is(err, ErrHeld) {
			t.Fatalf("evict of a held blob: %v", err)
		}
		if err := s.Remove(h); !errors.Is(err, ErrHeld) {
			t.Fatalf("remove of a held blob: %v", err)
		}
	}
	// A late release of an older offload does not touch the newer hold.
	if err := s.Hold(h, "laptop", "id-2", st); err != nil {
		t.Fatal(err)
	}
	if err := s.Unhold(h, "laptop", "id-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Unhold(h, "phone", "id-2"); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Holds(h); err != nil || m["laptop"].ID != "id-2" {
		t.Fatalf("holds: %v %v", m, err)
	}
	// A device that does not count any more is no reason to keep it.
	if err := s.Hold(h, "phone", "id-3", st); err != nil {
		t.Fatal(err)
	}
	if n, b := s.HoldingFor(); n["laptop"] != 1 || b["phone"] != 6 {
		t.Fatalf("holding for: %v %v", n, b)
	}
	if err := s.Unhold(h, "laptop", "id-2"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Evict(h, func(d string) bool { return d != "phone" }); err != nil || n != 6 || s.Has(h) {
		t.Fatalf("evict: %d %v", n, err)
	}
	// Nothing to promise without the bytes, and evicting twice is fine.
	if err := s.Hold(h, "laptop", "id-4", st); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hold without the blob: %v", err)
	}
	if err := s.DropHolds(h); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Evict(h, nil); err != nil || n != 0 {
		t.Fatalf("evict of nothing: %d %v", n, err)
	}
}

func TestHoldNeedsTheCheckedFile(t *testing.T) {
	s, h := holdStore(t)
	st, err := s.Verify(h, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Replaced after it was read, by a file of the same size.
	p := filepath.Join(s.Dir, h)
	if err := os.WriteFile(p+".new", []byte("a sOng"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p+".new", p); err != nil {
		t.Fatal(err)
	}
	if err := s.Hold(h, "laptop", "id", st); !errors.Is(err, ErrChanged) {
		t.Fatalf("hold of a replaced file: %v", err)
	}
	if _, err := s.Verify(h, nil); !errors.Is(err, ErrBadHash) {
		t.Fatalf("verify of other bytes: %v", err)
	}
	if err := s.RemoveDamaged(h); err != nil || s.Has(h) {
		t.Fatalf("remove damaged: %v", err)
	}
	if _, err := s.Verify(h, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("verify of nothing: %v", err)
	}
}

// TestUnreadableHoldsKeepTheCopy: a record that cannot be read never means "nobody".
func TestUnreadableHoldsKeepTheCopy(t *testing.T) {
	s, h := holdStore(t)
	st, _ := s.Verify(h, nil)
	if err := s.Hold(h, "laptop", "id", st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.holdPath(h), []byte(`{"lap`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Evict(h, nil); err == nil || !s.Has(h) {
		t.Fatal("evicted although the holds cannot be read")
	}
	if err := s.Remove(h); err == nil || !s.Has(h) {
		t.Fatal("removed although the holds cannot be read")
	}
}

// TestHoldOrEvict: of a hold and an eviction at the same moment exactly one wins.
func TestHoldOrEvict(t *testing.T) {
	s, _ := holdStore(t)
	for range 300 {
		h, err := s.Put(strings.NewReader("the last copy"))
		if err != nil {
			t.Fatal(err)
		}
		st, err := s.Verify(h, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var herr, eerr error
		wg.Go(func() { herr = s.Hold(h, "laptop", "id", st) })
		wg.Go(func() { _, eerr = s.Evict(h, nil) })
		wg.Wait()
		if (herr == nil) == (eerr == nil) {
			t.Fatalf("hold %v, evict %v", herr, eerr)
		}
		if herr == nil && !s.Has(h) {
			t.Fatal("promised bytes that are gone")
		}
		if err := s.DropHolds(h); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOffloadRecords(t *testing.T) {
	s, h := holdStore(t)
	o := Offload{Device: "server", ID: "x", Size: 6, Release: []HoldRef{{"old", "y"}}}
	if o.Away() {
		t.Fatal("away before it was confirmed")
	}
	if err := s.SetOffload(h, o); err != nil {
		t.Fatal(err)
	}
	// One damaged record does not hide the others.
	bad := strings.Repeat("0", 64)
	if err := os.WriteFile(filepath.Join(s.Dir, ".offloaded", bad+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := s.Offloads()
	if err == nil || len(m) != 1 || m[h].Device != "server" || len(m[h].Release) != 1 {
		t.Fatalf("records: %v %v", m, err)
	}
	if err := s.SetOffload(h, Offload{}); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Offloads(); len(m) != 0 {
		t.Fatalf("left: %v", m)
	}
	// The folders are not blobs.
	if l, err := s.List(); err != nil || len(l) != 1 {
		t.Fatalf("list: %v %v", l, err)
	}
}

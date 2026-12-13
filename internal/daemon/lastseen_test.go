package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLastSeenLifecycle(t *testing.T) {
	t.Run("unchanged shutdown", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		d := &Daemon{dir: t.TempDir(), ctx: ctx, cancel: cancel, lastSeen: map[string]time.Time{}}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(d.dir, "lastseen.json")); !os.IsNotExist(err) {
			t.Fatalf("lastseen.json after unchanged shutdown: %v", err)
		}
	})

	t.Run("out of order and closing sessions", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		d := &Daemon{dir: t.TempDir(), ctx: ctx, cancel: cancel, lastSeen: map[string]time.Time{},
			log: slog.New(slog.DiscardHandler)}
		newer := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		older := newer.Add(-time.Second)
		d.markSeen("phone", "alice", newer)
		d.markSeen("laptop", "alice", older)
		d.markSeen("phone", "alice", older)
		path := filepath.Join(d.dir, "lastseen.json")
		check := func(want map[string]time.Time) {
			t.Helper()
			var got map[string]time.Time
			if err := readJSON(path, &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) {
				t.Fatalf("saved times = %v, want %v", got, want)
			}
			for id, at := range want {
				if !got[id].Equal(at) {
					t.Fatalf("%s = %v, want %v", id, got[id], at)
				}
			}
		}
		check(map[string]time.Time{"phone": newer, "laptop": older, "alice": newer})
		cancel()
		final := newer.Add(time.Second)
		d.markSeen("phone", "alice", final)
		d.forgetSeen("laptop")
		check(map[string]time.Time{"phone": newer, "laptop": older, "alice": newer})
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		d.markSeen("late", "alice", final.Add(time.Second))
		d.forgetSeen("phone", "alice")
		check(map[string]time.Time{"phone": final, "alice": final})
	})
}

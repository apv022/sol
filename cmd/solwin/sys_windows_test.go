//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWinLockIsExclusive(t *testing.T) {
	s := newSys()
	p := filepath.Join(t.TempDir(), "launcher.lock")
	release, err := s.Lock(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lock(p); !errors.Is(err, errLocked) {
		t.Fatalf("second lock: %v, want errLocked", err)
	}
	release()
	release2, err := s.Lock(p)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	release2()
}

// What Windows programs do in SolDrive reaches the launcher, subfolders included.
func TestWinWatchSeesWindowsWrites(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := newSys().Watch(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "Notes")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(sub, "todo.md")
	if err := os.WriteFile(want, []byte("- milk"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case p := <-ch:
			if p == want {
				return
			}
		case <-deadline:
			t.Fatalf("no event for %s", want)
		}
	}
}

// Every process the launcher starts is hidden: this is what keeps console windows away.
func TestWinCommandIsHidden(t *testing.T) {
	c := newSys().Command("cmd.exe", "/c", "exit 0")
	if c.SysProcAttr == nil || !c.SysProcAttr.HideWindow || c.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Fatalf("not hidden: %+v", c.SysProcAttr)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestWinLinuxPath(t *testing.T) {
	if p, err := newSys().LinuxPath(`C:\Users\a\SolDrive`); err != nil || p != "/mnt/c/Users/a/SolDrive" {
		t.Fatalf("%q %v", p, err)
	}
}

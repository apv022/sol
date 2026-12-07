package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// A touched path wakes an inotify watcher (what Files and Notes use) without changing the
// file's content or mtime; a deleted path wakes its folder's watcher.
func TestHostTouchRaisesInotify(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "note.md")
	if err := os.WriteFile(f, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2024, 1, 2, 3, 4, 5, 600, time.UTC)
	if err := os.Chtimes(f, old, old); err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if _, err := syscall.InotifyAddWatch(fd, dir, syscall.IN_ATTRIB|syscall.IN_CLOSE_WRITE|syscall.IN_MODIFY); err != nil {
		t.Fatal(err)
	}
	in := strings.Join([]string{f, f, filepath.Join(dir, "gone", "deep.md"), "relative/ignored", ""}, "\n")
	n, err := hostTouch(strings.NewReader(in))
	if err != nil || n != 2 {
		t.Fatalf("touched %d, %v; want 2 (the file once, the folder for the gone path)", n, err)
	}
	names := map[string]bool{}
	buf := make([]byte, 4096)
	k, err := syscall.Read(fd, buf)
	if err != nil {
		t.Fatalf("no inotify event: %v", err)
	}
	for off := 0; off+syscall.SizeofInotifyEvent <= k; {
		ev := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[off]))
		name := strings.TrimRight(string(buf[off+syscall.SizeofInotifyEvent:off+syscall.SizeofInotifyEvent+int(ev.Len)]), "\x00")
		if ev.Mask&(syscall.IN_ATTRIB|syscall.IN_MODIFY) != 0 {
			names[name] = true
		}
		off += syscall.SizeofInotifyEvent + int(ev.Len)
	}
	if !names["note.md"] || !names[""] {
		t.Fatalf("events for %v; want note.md and the folder itself", names)
	}
	fi, _ := os.Stat(f)
	b, _ := os.ReadFile(f)
	if !fi.ModTime().Equal(old) || string(b) != "hello" {
		t.Fatalf("touch changed the file: mtime %v, %q", fi.ModTime(), b)
	}
}

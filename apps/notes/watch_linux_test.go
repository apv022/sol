//go:build linux

package notes

import "testing"

// An ordinary local folder keeps its inotify watcher; only a 9p mount (a Windows drive in
// WSL) falls back to scanning.
func TestLocalFolderIsNotAWindowsDrive(t *testing.T) {
	if onWindowsDrive(t.TempDir()) {
		t.Fatal("a temporary folder counted as a Windows drive")
	}
	w, err := newWatcher(t.TempDir(), func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
}

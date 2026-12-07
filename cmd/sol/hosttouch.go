package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// hostTouchMax bounds one batch; a bigger one touches the common folders instead (apps rescan
// a folder they get an event for).
const hostTouchMax = 10000

// hostTouch is `sol host-touch`, the Windows launcher's plumbing (design/WINDOWS.md): inside
// WSL, inotify does not see what Windows programs write on /mnt/c, so Sol.exe sends the paths
// it saw change, one absolute Linux path per line on stdin, and this sets each one's mtime to
// its own value. That changes nothing on disk but raises IN_MODIFY, so every app watching the
// synced folder (Files, Notes, any folder app) notices, through its usual watcher. A path that
// no longer exists (deleted, renamed away) is reported through its nearest existing folder.
func hostTouch(r io.Reader) (touched int, err error) {
	seen := map[string]bool{}
	var paths []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		p := sc.Text()
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		p = existing(filepath.Clean(p))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	if len(paths) > hostTouchMax {
		dirs := map[string]bool{}
		for _, p := range paths {
			dirs[filepath.Dir(p)] = true
		}
		paths = paths[:0]
		for d := range dirs {
			paths = append(paths, d)
		}
	}
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			continue // gone again since: nothing to report
		}
		if err := os.Chtimes(p, time.Time{}, fi.ModTime()); err != nil {
			fmt.Fprintln(os.Stderr, "host-touch:", err)
			continue
		}
		touched++
	}
	return touched, nil
}

// existing is p, or its nearest existing ancestor ("" at the root).
func existing(p string) string {
	for {
		if _, err := os.Lstat(p); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ""
		}
		p = parent
	}
}

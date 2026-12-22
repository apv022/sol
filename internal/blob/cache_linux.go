package blob

import (
	"os"

	"golang.org/x/sys/unix"
)

// dropCache asks the kernel to forget its copy of f's (synced) contents, so the next read comes
// from the disk. It is advice: where it is not taken, the read is of the page cache.
func dropCache(f *os.File) { _ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED) }

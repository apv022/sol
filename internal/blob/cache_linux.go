//go:build amd64 || arm64

package blob

import (
	"os"
	"syscall"
)

// dropCache asks the kernel to forget its copy of f's (synced) contents, so the next read comes
// from the disk (posix_fadvise DONTNEED). It is advice: where it is not taken, the read is of the
// page cache.
func dropCache(f *os.File) {
	const dontNeed = 4
	_, _, _ = syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, dontNeed, 0, 0)
}

//go:build linux || darwin

package fsutil

import (
	"errors"
	"os"
	"syscall"
)

// LockImage serializes the CLI and daemon updaters across processes.
// Closing the returned file or exiting releases the lock.
func LockImage(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another update is in progress")
	}
	current, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if image, err := os.Stat("/proc/self/exe"); err == nil && !os.SameFile(current, image) {
		f.Close()
		return nil, errors.New("executable changed, retry")
	}
	return f, nil
}

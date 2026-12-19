//go:build (linux && !android) || (darwin && !ios)

package cliupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/apv022/sol/internal/fsutil"
)

func lockImage(path string) (*os.File, error) {
	f, err := fsutil.LockImage(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	p, e := os.Lstat(path)
	parent, d := os.Stat(filepath.Dir(path))
	if err != nil || e != nil || d != nil || !st.Mode().IsRegular() || !os.SameFile(st, p) || st.Mode()&(os.ModeSetuid|os.ModeSetgid|0022) != 0 || parent.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || parent.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, errors.New("unsafe or shared installation; use the original installer")
	}
	return f, nil
}

func replace(ctx context.Context, lock *os.File, path, next string) error {
	old, err := lock.Stat()
	if err != nil {
		return err
	}
	f, err := os.Open(next)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Chmod(old.Mode().Perm()); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	backup := path + ".previous"
	tmp := filepath.Join(filepath.Dir(next), "previous")
	if err = os.Link(path, tmp); err != nil {
		return err
	}
	pinned, err := os.Lstat(tmp)
	if err != nil || !os.SameFile(old, pinned) {
		return errors.New("installed binary changed during update")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Rename(tmp, backup); err != nil {
		return err
	}
	if err = os.Rename(next, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

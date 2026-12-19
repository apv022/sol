//go:build linux

package daemon

// Historical upgrade fixtures only. Production never grants file capabilities.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/apv022/sol/internal/identity"
	"io"
	"os"
	"syscall"
)

// Linux VFS_CAP_REVISION_2, effective bit, CAP_NET_ADMIN (12) permitted.
// No inheritable bits. setfattr follows the kernel's running-image link,
// unlike setcap, so renaming the install path cannot redirect the grant.
const routingCapability = "0100000200100000000000000000000000000000"

func verifyRoutingImage(file *os.File, release identity.Release, version string) error {
	if drill() || release.Version != version || CheckPublisher("sol", release) != nil {
		return errors.New("cannot verify this version against the signed Sol release")
	}
	sum := sha256.New()
	size, err := io.Copy(sum, file)
	if err != nil {
		return err
	}
	for _, a := range release.Artifacts {
		if a.Platform == ThisPlatform && a.Kind == identity.KindSolApp && a.Size == uint64(size) && a.Hash() == hex.EncodeToString(sum.Sum(nil)) {
			return nil
		}
	}
	return errors.New("the running executable does not match the signed Linux release")
}

func routingXattr(path string) (string, error) {
	var b [32]byte
	n, err := syscall.Getxattr(path, "security.capability", b[:])
	if errors.Is(err, syscall.ENODATA) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:n]), nil
}

func grantRouting(ctx context.Context, file *os.File, path string, prompt func(context.Context, string) error) error {
	st, err := file.Stat()
	if err != nil {
		return err
	}
	stat := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || st.Mode().Perm()&0022 != 0 || st.Mode().Perm()&0100 == 0 {
		return errors.New("authorization requires a personal, unshared Sol installation")
	}
	if attr, err := routingXattr(path); err != nil || attr != "" {
		return errors.New("cannot replace existing or unreadable file capabilities")
	}
	// File capabilities apply to every user who can execute the file. Make
	// this personal install private before prompting. Restore on no grant.
	if err = file.Chmod(0700); err != nil {
		return err
	}
	promptErr := prompt(ctx, path)
	attr, err := routingXattr(path)
	if err == nil && attr == "" {
		if restore := file.Chmod(st.Mode().Perm()); restore != nil {
			return restore
		}
	}
	if promptErr != nil {
		return promptErr
	}
	if err != nil || attr != routingCapability {
		return errors.New("the system did not grant the requested routing permission")
	}
	return nil
}

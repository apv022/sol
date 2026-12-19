//go:build !linux && !darwin

package fsutil

import (
	"errors"
	"os"
)

// LockImage fails closed outside the supported desktop platforms.
func LockImage(string) (*os.File, error) { return nil, errors.New("use your platform installer") }

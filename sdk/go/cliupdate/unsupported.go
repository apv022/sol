//go:build (!linux && !darwin) || android || ios

package cliupdate

import (
	"context"
	"errors"
	"os"
)

func lockImage(string) (*os.File, error) {
	return nil, errors.New("update through your platform installer")
}
func replace(context.Context, *os.File, string, string) error {
	return errors.New("unsupported platform")
}

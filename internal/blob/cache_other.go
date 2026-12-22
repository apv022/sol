//go:build !linux

package blob

import "os"

func dropCache(*os.File) {}

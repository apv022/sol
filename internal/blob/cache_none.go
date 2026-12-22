//go:build !linux || !(amd64 || arm64)

package blob

import "os"

func dropCache(*os.File) {}

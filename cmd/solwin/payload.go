//go:build payload

package main

import (
	_ "embed"
	"strings"
)

// The payload is built by scripts/build-windows.sh (make windows) into payload/, which git
// ignores: the Linux sol of this version and the pinned, checksum-verified Alpine minirootfs.

//go:embed payload/sol-linux
var paySol []byte

//go:embed payload/alpine.tar.gz
var payAlpine []byte

//go:embed payload/VERSION
var payVersion string

func embedded() payload {
	return payload{Version: strings.TrimSpace(payVersion), Sol: paySol, Alpine: payAlpine}
}

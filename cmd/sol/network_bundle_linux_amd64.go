//go:build sol_network && !android

package main

import _ "embed"

//go:embed network-bundle/sol-network-linux-amd64.tar.gz
var bundledNetwork []byte

func init() { networkPackage = bundledNetwork }

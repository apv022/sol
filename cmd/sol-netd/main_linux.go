//go:build linux && !android

// Command sol-netd serves the systemd-owned local network channel only.
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/apv022/sol/internal/daemon"
)

func main() {
	if len(os.Args) != 3 {
		os.Exit(2)
	}
	id, err := strconv.ParseUint(os.Args[1], 10, 32)
	if err != nil || id == 0 || id >= 4294967295 {
		os.Exit(2)
	}
	switch os.Args[2] {
	case "forward", "restore":
		err = forwardSession(uint32(id), os.Args[2] == "restore")
	default:
		err = daemon.ServeNetwork(uint32(id), os.Args[2])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

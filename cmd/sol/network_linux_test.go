//go:build linux && !android

package main

import (
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func TestSetupCommand(t *testing.T) {
	const path = "/tmp/test space/$(false)/setup.sock"
	cmd := setupCommand(path, &syscall.Stat_t{Dev: 10, Ino: 20})
	if cmd.Path != "/usr/bin/sudo" || !reflect.DeepEqual(cmd.Args, []string{"/usr/bin/sudo", "-k", "--", "/usr/bin/python3", "-I", "-S", "-c", networkSetup, path, "10", "20"}) {
		t.Fatal("expected one fixed terminal elevation with literal socket argument")
	}
	for _, bad := range []string{"shell=True", "pkexec", "setcap", "\"sudo\"", "resolv.conf", "systemctl\", \"enable"} {
		if strings.Contains(networkSetup, bad) {
			t.Fatalf("unexpected helper operation %q", bad)
		}
	}
	for _, args := range [][]string{nil, {"--sudo", "extra"}, {"--interface", "eth0"}} {
		if networkCmd(args) == nil {
			t.Fatal("unexpected arguments accepted")
		}
	}
}

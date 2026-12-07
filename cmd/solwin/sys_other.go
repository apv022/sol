//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
)

// plainSys lets the launcher build and run outside Windows (development, tests): commands are
// ordinary processes, the lock is in-process, paths are already Linux paths.
type plainSys struct{}

func newSys() sys { return plainSys{} }

func (plainSys) Command(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }
func (plainSys) Contain(*exec.Cmd)                             {}

var (
	locksMu sync.Mutex
	locks   = map[string]bool{}
)

func (plainSys) Lock(path string) (func(), error) {
	locksMu.Lock()
	defer locksMu.Unlock()
	if locks[path] {
		return nil, errLocked
	}
	locks[path] = true
	return func() { locksMu.Lock(); delete(locks, path); locksMu.Unlock() }, nil
}

func (plainSys) Watch(context.Context, string) (<-chan string, error) {
	return nil, errors.New("folder watching is Windows-only here")
}

func (plainSys) Message(title, text string, yesNo bool) bool {
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, text)
	return false
}

func (plainSys) OpenURL(string) error               { return errors.New("no browser here") }
func (plainSys) Toast(string, string) error         { return errors.New("no notifications here") }
func (plainSys) Shortcut(string, string) error      { return errors.New("no Start menu here") }
func (plainSys) AttachConsole() bool                { return true }
func (plainSys) LinuxPath(p string) (string, error) { return p, nil }
func (plainSys) Env(k string) string                { return os.Getenv(k) }

func (plainSys) Autostart(*bool, string) (bool, error) {
	return false, errors.New("not_implemented: autostart is Windows-only here")
}

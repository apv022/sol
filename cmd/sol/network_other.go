//go:build !linux || android

package main

import "errors"

func networkCmd([]string) error { return errors.New("network-setup requires desktop Linux") }

func anchorSetup([]string) error { return errors.New("Anchor setup requires Linux") }

func networkInstall([]string) error { return errors.New("network-install requires desktop Linux") }

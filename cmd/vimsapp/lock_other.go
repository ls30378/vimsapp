//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || windows)

package main

import (
	"errors"
	"os"
	"syscall"
)

// canStop: there is no signal here that asks a program to end, so there is no background mode.
const canStop = false

func askToStop(int) error { return errors.ErrUnsupported }

func detached() *syscall.SysProcAttr { return nil }

// openLocked only opens the file: Go's standard library has no lock for this system.
func openLocked(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
}

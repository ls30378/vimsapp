package main

import (
	"errors"
	"os"
	"syscall"
)

const sharingViolation = syscall.Errno(32)

// canStop: there is no signal here that asks a program to end, so there is no background mode.
const canStop = false

func askToStop(int) error { return errors.ErrUnsupported }

func detached() *syscall.SysProcAttr { return nil }

// openLocked opens the file so that others can only read it while it is open, or fails with
// errLocked: a second vimsapp asks to write.
func openLocked(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, sharingViolation) {
		return nil, errLocked
	} else if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

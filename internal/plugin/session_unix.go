//go:build unix

package plugin

import (
	"os/exec"
	"syscall"
)

// ownSession keeps a program away from vimsapp's terminal, which it could otherwise draw on or
// read keys from, and makes ending it also end what it started.
func ownSession(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return nil
}

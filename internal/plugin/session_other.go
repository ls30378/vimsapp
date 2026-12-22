//go:build !unix

package plugin

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// ownSession can't do here what it does on Unix: only the program itself is ended, not what it
// started. It refuses scripts, as Windows runs those in a shell that reads the arguments.
func ownSession(cmd *exec.Cmd) error {
	if ext := strings.ToLower(filepath.Ext(cmd.Path)); cmd.Err == nil && ext != ".exe" && ext != ".com" {
		return fmt.Errorf("%s is a script, which can't be run safely here", filepath.Base(cmd.Path))
	}
	return nil
}

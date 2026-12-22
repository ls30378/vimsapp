package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var errLocked = errors.New("locked by another program")

// lockData keeps a second vimsapp out of the data folder: both would sign in as the same linked
// device and write the same files. The system lets go of the lock when the program ends, however
// it ends, so the file may stay behind. Where files can't be locked, as on some network drives, it
// returns a warning: better to start than not at all.
func lockData(dir string) (release func(), warning string, err error) {
	path := filepath.Join(dir, "vimsapp.lock")
	f, err := openLocked(path)
	switch {
	case errors.Is(err, errLocked):
		return nil, "", fmt.Errorf("already running%s with the data in %s; quit that one first, or wait a few seconds if you just closed it", holder(path), dir)
	case f == nil:
		return nil, "", err
	case err != nil:
		warning = "don't start a second vimsapp: the data folder can't be locked (" + err.Error() + ")"
	}
	// only for the message above, so a failure doesn't matter
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	return func() { f.Close() }, warning, nil
}

// holder names the process that has the lock, if it can be read.
func holder(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 20))
	if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
		return fmt.Sprintf(" (process %d)", pid)
	}
	return ""
}

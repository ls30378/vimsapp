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

// role is what a vimsapp does while it has the data folder.
type role string

const (
	onScreen     role = "screen"
	inBackground role = "background" // the only one that others may stop
)

// owner is who has the lock, as written in the lock file. The zero value is an owner that isn't
// known, for example because it is just starting or ending.
type owner struct {
	pid  int
	role role
}

func (o owner) String() string {
	if o.pid == 0 {
		return ""
	}
	return fmt.Sprintf(" (process %d)", o.pid)
}

// lockedError says that another vimsapp has the data folder.
type lockedError struct {
	owner owner
	dir   string
}

func (e *lockedError) Error() string {
	if e.owner.role == inBackground {
		return fmt.Sprintf("already running in the background%s with the data in %s", e.owner, e.dir)
	}
	return fmt.Sprintf("already running%s with the data in %s; quit that one first, or wait a few seconds if you just closed it", e.owner, e.dir)
}

func lockPath(dir string) string { return filepath.Join(dir, "vimsapp.lock") }

// lockData keeps a second vimsapp out of the data folder: both would sign in as the same linked
// device and write the same files. The system lets go of the lock when the program ends, however
// it ends, so the file may stay behind. If another vimsapp has it, the error is a *lockedError.
// Where files can't be locked, as on some network drives, it returns a warning: better to start
// than not at all.
func lockData(dir string, as role) (release func(), warning string, err error) {
	path := lockPath(dir)
	f, err := openLocked(path)
	switch {
	case errors.Is(err, errLocked):
		return nil, "", &lockedError{readOwner(path), dir}
	case f == nil:
		return nil, "", err
	case err != nil:
		warning = "don't start a second vimsapp: the data folder can't be locked (" + err.Error() + ")"
	}
	// a failure only means that others can't tell who this is
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n%s\n", os.Getpid(), as)), 0)
	}
	return func() {
		_ = f.Truncate(0) // the number may soon belong to another program
		f.Close()
	}, warning, nil
}

// readOwner reads who has the lock. After a crash the file still names the program that crashed,
// so it means something only while the lock is held.
func readOwner(path string) owner {
	f, err := os.Open(path)
	if err != nil {
		return owner{}
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 40))
	number, rest, _ := strings.Cut(string(b), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(number))
	if err != nil || pid <= 0 {
		return owner{}
	}
	if role(strings.TrimSpace(rest)) == inBackground {
		return owner{pid, inBackground}
	}
	return owner{pid, onScreen} // also what older versions wrote, which is only the number
}

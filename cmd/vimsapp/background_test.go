package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTheScreenTakesOverFromTheBackground(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	back, bystander := play(t, "background", dir), play(t, "background", other)
	release, warning, stopped, err := takeOver(dir, stopWait)
	if err != nil || warning != "" || !stopped {
		t.Fatalf("%v, warning %q, stopped %v", err, warning, stopped)
	}
	defer release()
	if err := back.Wait(); err != nil {
		t.Errorf("the one in the background should end by itself: %v", err)
	}
	if got, want := readOwner(lockPath(dir)), (owner{os.Getpid(), onScreen}); got != want {
		t.Errorf("owner %v, want %v", got, want)
	}
	if who, yes, err := running(other); err != nil || !yes || who.pid != bystander.Process.Pid {
		t.Errorf("another data folder must be left alone: %v, %v, %v", who, yes, err)
	}
}

func TestNothingElseIsAskedToEnd(t *testing.T) {
	dir := t.TempDir()
	screen := play(t, "vimsapp", dir)
	for name, err := range map[string]error{
		"take over": func() error { _, _, _, err := takeOver(dir, stopWait); return err }(),
		"stop":      stopBackground(&strings.Builder{}, dir),
	} {
		if err == nil || !strings.Contains(err.Error(), "process "+strconv.Itoa(screen.Process.Pid)+")") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := lockForBackground(dir); err == nil {
		t.Error("the background must not start beside a screen")
	}
	wantRefused(t, dir, screen.Process.Pid) // so it still runs
}

func TestABackgroundThatDoesNotEndIsNamed(t *testing.T) {
	dir := t.TempDir()
	back := play(t, "deaf", dir)
	_, _, _, err := takeOver(dir, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "process "+strconv.Itoa(back.Process.Pid)+")") {
		t.Fatal(err)
	}
}

// The lock file of a crashed vimsapp may name a process that is now another program.
func TestTheProcessOfACrashedBackgroundIsNotAsked(t *testing.T) {
	dir := t.TempDir()
	bystander := exec.Command("sleep", "60")
	if err := bystander.Start(); err != nil {
		t.Skip(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- bystander.Wait() }()
	defer func() { _ = bystander.Process.Kill() }()
	if err := os.WriteFile(lockPath(dir), []byte(strconv.Itoa(bystander.Process.Pid)+"\nbackground\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := errors.Join(printStatus(&out, dir), stopBackground(&out, dir)); err != nil {
		t.Fatal(err)
	}
	if want := "vimsapp is not running\nvimsapp is not running\n"; out.String() != want {
		t.Errorf("got %q", out.String())
	}
	release, _, _, err := takeOver(dir, stopWait)
	if err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err := <-ended:
		t.Fatalf("another program was ended: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if b, err := os.ReadFile(lockPath(dir)); err != nil || len(b) != 0 {
		t.Errorf("after a proper end the file should name nobody: %q, %v", b, err)
	}
}

func TestStatusAndStop(t *testing.T) {
	dir := t.TempDir()
	say := func(want string, do func(w *strings.Builder) error) {
		t.Helper()
		var out strings.Builder
		if err := do(&out); err != nil || out.String() != want+"\n" {
			t.Fatalf("got %q, %v, want %q", out.String(), err, want)
		}
	}
	status := func(w *strings.Builder) error { return printStatus(w, dir) }
	stop := func(w *strings.Builder) error { return stopBackground(w, dir) }

	say("vimsapp is not running", status)
	say("vimsapp is not running", stop)
	if _, err := os.Stat(lockPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("looking made the lock file: %v", err)
	}
	back := play(t, "background", dir)
	say("vimsapp is running in the background (process "+strconv.Itoa(back.Process.Pid)+")", status)
	say("vimsapp no longer runs in the background", stop)
	say("vimsapp is not running", status)
	release := lock(t, dir)
	say("vimsapp is open in a terminal (process "+strconv.Itoa(os.Getpid())+")", status)
	release()
}

// The real program, without an account.
func TestTheBackgroundNeedsALinkedPhone(t *testing.T) {
	home := t.TempDir()
	for want, args := range map[string][]string{
		"not linked to a phone yet": {"-background"},
		"can't be used with":        {"-background", "-offline"},
	} {
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = append(os.Environ(), playEnv+"=main", "HOME="+home, "XDG_DATA_HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "conf"))
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), want) {
			t.Errorf("%v: %q, %v", args, out, err)
		}
	}
}

// A vimsapp that has just taken the lock of a crashed one hasn't written its name yet.
func TestAProcessNamedOnlyOnceIsNotAsked(t *testing.T) {
	dir := t.TempDir()
	defer lock(t, dir)()
	bystander := exec.Command("sleep", "60")
	if err := bystander.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _, _ = bystander.Process.Wait() }()
	defer func() { _ = bystander.Process.Kill() }()
	write := func(s string) {
		if err := os.WriteFile(lockPath(dir), []byte(s), 0o600); err != nil {
			t.Error(err)
		}
	}
	write(strconv.Itoa(bystander.Process.Pid) + "\nbackground\n")
	defer func() { pause = time.Sleep }()
	pause = func(time.Duration) { write(strconv.Itoa(os.Getpid()) + "\nscreen\n") }
	if _, _, _, err := takeOver(dir, stopWait); err == nil || !strings.Contains(err.Error(), strconv.Itoa(os.Getpid())) {
		t.Fatalf("it should be refused by the new owner: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(bystander.Process.Pid) + "/stat"); err == nil && strings.Contains(string(b), ") Z ") {
		t.Fatal("another program was asked to end")
	}
}

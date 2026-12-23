package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The test program can also play a vimsapp that holds the lock, or a program started by it.
const playEnv, dirEnv = "VIMSAPP_TEST_PLAY", "VIMSAPP_TEST_DIR"

func TestMain(m *testing.M) {
	switch os.Getenv(playEnv) {
	case "background", "deaf": // a background vimsapp, and one that doesn't end when asked
		asked := make(chan os.Signal, 1)
		signal.Notify(asked, syscall.SIGTERM)
		release, _, err := lockForBackground(os.Getenv(dirEnv))
		if err != nil {
			panic(err)
		}
		os.Stdout.WriteString("locked\n")
		if os.Getenv(playEnv) == "deaf" {
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
		<-asked
		release()
	case "vimsapp":
		release, _, err := lockData(os.Getenv(dirEnv), onScreen)
		if err != nil {
			panic(err)
		}
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), playEnv+"=child")
		child.Stdin = os.Stdin
		if err := child.Start(); err != nil {
			panic(err)
		}
		os.Stdout.WriteString("locked\n")
		_, _ = io.Copy(io.Discard, os.Stdin) // until it is killed, or the test ends
		runtime.KeepAlive(release)           // or the garbage collector closes the lock file
	case "main":
		main()
	case "child":
		_, _ = io.Copy(io.Discard, os.Stdin) // until the test ends
	default:
		os.Exit(m.Run())
	}
}

// play starts the test program in a part of TestMain that locks dir, and waits until it has.
func play(t *testing.T, part, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), playEnv+"="+part, dirEnv+"="+dir)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // however the test ends, nothing stays behind
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		in.Close() // ends the child of "vimsapp", which outlives it
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("%q, %v", line, err)
	}
	return cmd
}

func lock(t *testing.T, dir string) (release func()) {
	t.Helper()
	release, warning, err := lockData(dir, onScreen)
	if err != nil || warning != "" {
		t.Fatalf("%v, warning %q", err, warning)
	}
	return release
}

func wantRefused(t *testing.T, dir string, pid int) {
	t.Helper()
	_, _, err := lockData(dir, onScreen)
	if err == nil {
		t.Fatal("a second one should be refused")
	}
	for _, s := range []string{"already running", "process " + strconv.Itoa(pid) + ")", dir} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("%q isn't in %q", s, err)
		}
	}
}

func TestOnlyOneVimsappPerDataFolder(t *testing.T) {
	dir := t.TempDir()
	release := lock(t, dir)
	wantRefused(t, dir, os.Getpid())
	wantRefused(t, dir, os.Getpid()) // being refused must not let go of the first one's lock
	lock(t, t.TempDir())()           // another folder is free
	release()
	lock(t, dir)()
}

func TestACrashLetsGoOfTheData(t *testing.T) {
	dir := t.TempDir()
	cmd := play(t, "vimsapp", dir)
	wantRefused(t, dir, cmd.Process.Pid)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := cmd.Process.Wait(); err != nil {
		t.Fatal(err)
	}
	lock(t, dir)() // though the program it started still runs
}

func TestReadOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vimsapp.lock")
	if got := readOwner(path); got != (owner{}) {
		t.Errorf("no file: %v", got)
	}
	for in, want := range map[string]owner{
		"": {}, "x\x1b[2J": {}, "-5\n": {}, "0": {}, "\nbackground\n": {},
		"12\n":                    {12, onScreen}, // written by an older version
		"12\nscreen\n":            {12, onScreen},
		"12\nbackground\n":        {12, inBackground},
		"12\nbackground\x1b[2J\n": {12, onScreen},
	} {
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readOwner(path); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

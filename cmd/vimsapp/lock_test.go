package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// The test program can also play a vimsapp that holds the lock, or a program started by it.
const playEnv, dirEnv = "VIMSAPP_TEST_PLAY", "VIMSAPP_TEST_DIR"

func TestMain(m *testing.M) {
	switch os.Getenv(playEnv) {
	case "vimsapp":
		release, _, err := lockData(os.Getenv(dirEnv))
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

func lock(t *testing.T, dir string) (release func()) {
	t.Helper()
	release, warning, err := lockData(dir)
	if err != nil || warning != "" {
		t.Fatalf("%v, warning %q", err, warning)
	}
	return release
}

func wantRefused(t *testing.T, dir string, pid int) {
	t.Helper()
	_, _, err := lockData(dir)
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
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), playEnv+"=vimsapp", dirEnv+"="+dir)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close() // ends the child, which outlives its vimsapp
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
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("%q, %v", line, err)
	}
	wantRefused(t, dir, cmd.Process.Pid)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := cmd.Process.Wait(); err != nil {
		t.Fatal(err)
	}
	lock(t, dir)() // though the program it started still runs
}

func TestHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vimsapp.lock")
	if got := holder(path); got != "" {
		t.Errorf("no file: %q", got)
	}
	for in, want := range map[string]string{"": "", "x\x1b[2J": "", "-5\n": "", "0": "", "12\n": " (process 12)"} {
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := holder(path); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

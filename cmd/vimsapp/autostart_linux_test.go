package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ls30378/vimsapp/internal/theme"
)

// fakeSystemd puts a systemctl first in PATH that writes down what it is asked, and fails for the
// commands in the file "fails". The config folder is a temporary one.
func fakeSystemd(t *testing.T) (dir string, asked func() string) {
	t.Helper()
	dir = t.TempDir()
	script := `#!/bin/sh
shift
echo "$*" >> '` + dir + `/asked'
if grep -qx "$1" '` + dir + `/fails' 2>/dev/null; then echo "no $1 today" >&2; exit 1; fi
`
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "conf"))
	return dir, func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "asked"))
		_ = os.Remove(filepath.Join(dir, "asked"))
		return strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", ", ")
	}
}

func failOn(t *testing.T, dir, commands string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "fails"), []byte(commands), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAutostart(t *testing.T) {
	_, asked := fakeSystemd(t)
	data := t.TempDir()
	path, _ := unitPath()
	on := "show-environment, enable " + path + ", daemon-reload, restart vimsapp.service"
	for range 2 { // the second time is harmless
		var out strings.Builder
		if err := autostart(&out, "on", data); err != nil {
			t.Fatal(err)
		}
		if got := asked(); got != on {
			t.Errorf("asked %s", got)
		}
		if !strings.Contains(out.String(), "wrote "+path) {
			t.Errorf("it doesn't name the file: %s", out.String())
		}
	}
	if s, err := readUnit(path); err != nil || !strings.Contains(s, "-data \""+data+"\"") {
		t.Errorf("%v: %s", err, s)
	}
	if cfg, err := theme.LoadConfig(); err != nil || !cfg.Background {
		t.Errorf("the background setting should be on: %v", err)
	}
	for _, want := range []string{"removed " + path, "doesn't start at login"} {
		var out strings.Builder
		if err := autostart(&out, "off", data); err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("want %q: %v, %s", want, err, out.String())
		}
	}
	if got := asked(); got != "stop vimsapp.service, disable vimsapp.service, daemon-reload" {
		t.Errorf("asked %s", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
}

func TestAutostartThatCanNotBeSetUpChangesNothing(t *testing.T) {
	for name, c := range map[string]struct{ fails, want string }{
		"no systemd":  {"show-environment", "vimsapp -background"},
		"not enabled": {"enable", "no enable today"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := fakeSystemd(t)
			failOn(t, dir, c.fails)
			if err := autostart(&strings.Builder{}, "on", t.TempDir()); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v", err)
			}
			path, _ := unitPath()
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the service file was left behind: %v", err)
			}
			if cfg, err := theme.LoadConfig(); err != nil || cfg.Background {
				t.Errorf("the setting was turned on: %v", err)
			}
		})
	}
}

func TestAutostartLeavesAServiceOfTheUserAlone(t *testing.T) {
	_, asked := fakeSystemd(t)
	path, _ := unitPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"on", "off", "maybe"} {
		if err := autostart(&strings.Builder{}, how, t.TempDir()); err == nil {
			t.Errorf("%s: no error", how)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != "[Unit]\n" || asked() != "" {
		t.Errorf("it was changed: %s", b)
	}
}

func TestAutostartWithAVimsappThatRuns(t *testing.T) {
	for part, want := range map[string]string{
		"vimsapp":    "daemon-reload",
		"background": "restart vimsapp.service",
	} {
		t.Run(part, func(t *testing.T) {
			_, asked := fakeSystemd(t)
			dir := t.TempDir()
			play(t, part, dir)
			var out strings.Builder
			if err := autostart(&out, "on", dir); err != nil {
				t.Fatal(err)
			}
			if got := asked(); !strings.HasSuffix(got, ", "+want) {
				t.Errorf("asked %s", got)
			}
			// the one with a screen goes on, the other one makes way for the service
			if _, yes, err := running(dir); err != nil || yes != (part == "vimsapp") {
				t.Errorf("running %v, %v: %s", yes, err, out.String())
			}
		})
	}
}

func TestHandingBackStartsTheService(t *testing.T) {
	dir, asked := fakeSystemd(t)
	data := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	service := func(exe, data string) bool { ok, _ := startService(exe, data); return ok }
	if service(exe, data) || asked() != "" {
		t.Error("there is no service yet")
	}
	if err := autostart(&strings.Builder{}, "on", data); err != nil {
		t.Fatal(err)
	}
	asked()
	if err := startBackground(data); err != nil || asked() != "start vimsapp.service" {
		t.Errorf("the service should be started: %v", err)
	}
	if service(exe, t.TempDir()) || service("/another/vimsapp", data) || asked() != "" {
		t.Error("the service is for another vimsapp or other data")
	}
	// one that doesn't start must not start later, beside the one that is started instead
	failOn(t, dir, "start")
	t.Setenv(playEnv, "main")
	if err := startBackground(data); err == nil || !strings.Contains(err.Error(), "not linked") || !strings.Contains(err.Error(), "no start today") {
		t.Errorf("both reasons should be named: %v", err)
	}
	if got := asked(); got != "start vimsapp.service, stop vimsapp.service" {
		t.Errorf("asked %s", got)
	}
}

func TestAutostartThatDoesNotStartNow(t *testing.T) {
	dir, _ := fakeSystemd(t)
	failOn(t, dir, "restart")
	if err := autostart(&strings.Builder{}, "on", t.TempDir()); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Errorf("got %v", err)
	}
}

func TestUnit(t *testing.T) {
	got := unit("/a b/50%/$X/vimsapp", `/d "q" \ %h`, "/c d")
	for _, line := range []string{
		`ExecStart=:"/a b/50%%/$X/vimsapp" -background -data "/d \"q\" \\ %%h"`,
		`Environment="XDG_CONFIG_HOME=/c d"`,
		"Type=notify", "Restart=on-failure", "RestartPreventExitStatus=3", "WantedBy=default.target",
	} {
		if !strings.Contains(got, "\n"+line+"\n") {
			t.Errorf("no line %s in\n%s", line, got)
		}
	}
}

// What the service sees of the real program: that it runs, and whether starting it again can help.
func TestTheServiceProgram(t *testing.T) {
	data, _ := linked(t)
	env := environment(t, true)
	code := func(data string) int {
		cmd := exec.Command(os.Args[0], "-background", "-data", data)
		cmd.Env = env
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode()
	}
	if got := code(t.TempDir()); got != finalCode {
		t.Errorf("not linked: exit status %d", got)
	}
	odd := t.TempDir()
	if err := os.Mkdir(filepath.Join(odd, "vimsapp.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := code(odd); got != 1 {
		t.Errorf("a lock that can't be opened may work later: exit status %d", got)
	}
	addr := &net.UnixAddr{Name: filepath.Join(t.TempDir(), "s"), Net: "unixgram"}
	c, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cmd := exec.Command(os.Args[0], "-background", "-data", data)
	cmd.Env = append(env, "NOTIFY_SOCKET="+addr.Name)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	b := make([]byte, 100)
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Second))
	if n, err := c.Read(b); err != nil || string(b[:n]) != "READY=1" {
		t.Errorf("%q, %v", b[:n], err)
	}
	if got := code(data); got != finalCode {
		t.Errorf("already running: exit status %d", got)
	}
}

func TestSystemdIsToldThatTheServiceRuns(t *testing.T) {
	addr := &net.UnixAddr{Name: filepath.Join(t.TempDir(), "s"), Net: "unixgram"}
	c, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	t.Setenv("NOTIFY_SOCKET", addr.Name)
	tellSystemd()
	b := make([]byte, 100)
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := c.Read(b); err != nil || string(b[:n]) != "READY=1" {
		t.Errorf("%q, %v", b[:n], err)
	}
	if _, set := os.LookupEnv("NOTIFY_SOCKET"); set {
		t.Error("programs that vimsapp starts would get the socket")
	}
}

func TestExitCode(t *testing.T) {
	if exitCode(errors.New("a crash")) != 1 || exitCode(fmt.Errorf("x: %w", finalError{errors.New("signed out")})) != finalCode {
		t.Error("systemd would start the wrong ones again")
	}
}

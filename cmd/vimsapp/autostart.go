package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/theme"
)

const (
	unitName = "vimsapp.service"
	unitMark = "# Written by vimsapp -autostart on; vimsapp -autostart off removes it.\n"
	// systemdWait is how long systemctl may take: longer than the service has to start and, if that
	// takes too long, to stop.
	systemdWait = 25 * time.Second
)

// finalError is why a vimsapp in the background ended, if starting it again can't help. The service
// isn't restarted then.
type finalError struct{ error }

func (e finalError) Unwrap() error { return e.error }

const finalCode = 3 // the exit status for a finalError

func exitCode(err error) int {
	if _, ok := errors.AsType[finalError](err); ok {
		return finalCode
	}
	return 1
}

func unitPath() (string, error) {
	conf, err := os.UserConfigDir()
	return filepath.Join(conf, "systemd", "user", unitName), err
}

// quoted writes a value for a unit file, where % and \ mean something even in quotes.
func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`
}

// execLine is what the service runs. The colon stops systemd from replacing $ in it.
func execLine(exe, dataDir string) string {
	return "ExecStart=:" + quoted(exe) + " -background -data " + quoted(dataDir) + "\n"
}

func unit(exe, dataDir, confHome string) string {
	env := ""
	if confHome != "" { // systemd doesn't know what the shell has set
		env = "Environment=" + quoted("XDG_CONFIG_HOME="+confHome) + "\n"
	}
	return unitMark + `[Unit]
Description=vimsapp in the background: WhatsApp messages and notifications

[Service]
Type=notify
` + execLine(exe, dataDir) + env + `TimeoutStartSec=10
TimeoutStopSec=9
Restart=on-failure
RestartSec=30
RestartPreventExitStatus=` + fmt.Sprint(finalCode) + `

[Install]
WantedBy=default.target
`
}

// systemctl runs a command for the user's own services.
func systemctl(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), systemdWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	cmd.SysProcAttr = detached() // the terminal may close meanwhile
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if said := text.CleanLine(strings.TrimSpace(string(out))); said != "" {
		return errors.New(said)
	}
	return fmt.Errorf("systemctl: %w", err)
}

// readUnit returns the service file, or "" if there is none. One that vimsapp didn't write is an
// error: it isn't vimsapp's to change.
func readUnit(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err == nil && !strings.HasPrefix(string(b), unitMark) {
		err = fmt.Errorf("%s was not made by vimsapp; move it away first", path)
	}
	return string(b), err
}

// autostart sets up, or removes, a service that runs vimsapp in the background from login.
func autostart(w io.Writer, how, dataDir string) error {
	if how != "on" && how != "off" {
		return errors.New(`-autostart needs "on" or "off"`)
	}
	path, err := unitPath()
	if err != nil {
		return err
	}
	old, err := readUnit(path)
	if err != nil {
		return err
	}
	if how == "off" {
		return autostartOff(w, path, old)
	}
	if !canStop {
		return errors.New("-autostart doesn't work on this system")
	}
	if err := systemctl("show-environment"); err != nil {
		return fmt.Errorf("this needs systemd, which doesn't answer (%w); have your desktop start \"vimsapp -background\" at login instead", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if dataDir, err = filepath.Abs(dataDir); err != nil {
		return err
	}
	confHome := os.Getenv("XDG_CONFIG_HOME")
	if strings.ContainsFunc(exe+dataDir+confHome, unicode.IsControl) {
		return errors.New("a path has a line break or another control character in it")
	}
	if strings.ContainsAny(exe, `'"\`) {
		return fmt.Errorf("systemd can't start a program with a quote or a backslash in its path: %s", exe)
	}
	cfg, err := theme.LoadConfig()
	if err != nil {
		return fmt.Errorf("config %s: %w", theme.ConfigPath(), err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(unit(exe, dataDir, confHome)), 0o644); err != nil {
		return err
	}
	// by its path, since systemd may not look in the folder that XDG_CONFIG_HOME names in the shell
	if err := errors.Join(systemctl("enable", path), systemctl("daemon-reload")); err != nil {
		if old == "" {
			_ = os.Remove(path)
		}
		return fmt.Errorf("the service could not be turned on: %w", err)
	}
	fmt.Fprintf(w, "wrote %s\nit starts %s when you log in\n", path, exe)
	// or the first :q would end what this begins
	if !cfg.Background {
		cfg.Background = true
		if err := cfg.Save(); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	who, yes, err := running(dataDir)
	if err != nil {
		return err
	}
	if yes && who.role != inBackground {
		_, err = fmt.Fprintln(w, "vimsapp is open now: type :set background in it, and it goes on in the background after :q")
		return err
	}
	if yes { // the service should be the one that runs
		if err := stopBackground(io.Discard, dataDir); err != nil {
			return err
		}
	}
	if err := systemctl("restart", unitName); err != nil {
		return fmt.Errorf("it could not start now, so vimsapp isn't running: %w; try vimsapp -background to see why", err)
	}
	_, err = fmt.Fprintln(w, "vimsapp is running in the background")
	return err
}

func autostartOff(w io.Writer, path, old string) error {
	if old == "" {
		_, err := fmt.Fprintln(w, "vimsapp doesn't start at login")
		return err
	}
	// a service that can't be stopped, for example without systemd, still has to go
	stopped := errors.Join(systemctl("stop", unitName), systemctl("disable", unitName))
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) { // disable removes links
		return err
	}
	fmt.Fprintf(w, "removed %s\n", path)
	if err := errors.Join(stopped, systemctl("daemon-reload")); err != nil {
		return fmt.Errorf("systemd may still know the service until you log in again: %w", err)
	}
	_, err := fmt.Fprintln(w, "vimsapp no longer starts at login; :set nobackground makes :q stop it too")
	return err
}

// startService starts the service instead of a program of its own, if there is one for this vimsapp
// and this data. It reports false if there isn't, or, with an error, if it doesn't start.
func startService(exe, dataDir string) (bool, error) {
	path, err := unitPath()
	if err != nil {
		return false, nil
	}
	if s, err := readUnit(path); err != nil || !strings.Contains(s, "\n"+execLine(exe, dataDir)) {
		return false, nil
	}
	if err := systemctl("start", unitName); err != nil {
		_ = systemctl("stop", unitName) // or systemd may still start it, beside another one
		return false, fmt.Errorf("the service: %w", err)
	}
	return true, nil
}

// tellSystemd tells systemd that the service runs.
func tellSystemd() {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return
	}
	os.Unsetenv("NOTIFY_SOCKET") // not for the programs this one starts
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		return
	}
	defer c.Close()
	_, _ = c.Write([]byte("READY=1"))
}

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/background"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/theme"
	"github.com/ls30378/vimsapp/internal/ui"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// window is a terminal window with a vimsapp in it.
type window struct {
	cmd   *exec.Cmd
	pty   *os.File
	ended chan error
	mu    sync.Mutex
	out   bytes.Buffer
}

func ioctl(t *testing.T, f *os.File, req uintptr, arg unsafe.Pointer) {
	t.Helper()
	c, err := f.SyscallConn() // Fd would make reading keep the file open after Close
	if err != nil {
		t.Fatal(err)
	}
	var e syscall.Errno
	if err := c.Control(func(fd uintptr) { _, _, e = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)) }); err != nil || e != 0 {
		t.Fatal(err, e)
	}
}

func open(t *testing.T, env []string, args ...string) *window {
	t.Helper()
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	var n, unlock int32
	ioctl(t, pty, syscall.TIOCGPTN, unsafe.Pointer(&n))
	ioctl(t, pty, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	size := [4]uint16{30, 100}
	ioctl(t, pty, syscall.TIOCSWINSZ, unsafe.Pointer(&size))
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	w := &window{pty: pty, ended: make(chan error, 1), cmd: exec.Command(os.Args[0], args...)}
	w.cmd.Env = append(env, "TERM=xterm-256color")
	w.cmd.Stdin, w.cmd.Stdout, w.cmd.Stderr = tty, tty, tty
	w.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.cmd.Process.Kill(); pty.Close() })
	go func() { w.ended <- w.cmd.Wait() }()
	go func() {
		b, answered := make([]byte, 65536), false
		for {
			n, err := pty.Read(b)
			if err != nil {
				return
			}
			w.mu.Lock()
			w.out.Write(b[:n])
			w.mu.Unlock()
			if !answered && w.shows("\x1b[6n")() { // the end of a question that terminals answer at the start
				answered = true
				_, _ = pty.WriteString("\x1b]11;rgb:0000/0000/0000\x1b\\\x1b[1;1R")
			}
		}
	}()
	return w
}

func (w *window) shows(s string) func() bool {
	return func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return strings.Contains(w.out.String(), s)
	}
}

func (w *window) drawn() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Len()
}

// keys types a command, each key once the one before shows: together they would look like a paste.
func (w *window) keys(t *testing.T, s string) {
	t.Helper()
	for _, k := range s {
		before := w.drawn()
		if _, err := w.pty.WriteString(string(k)); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); w.drawn() == before && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func (w *window) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-w.ended:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("vimsapp doesn't end")
		return nil
	}
}

// The real program with a made-up account. The window opens with -offline, which hands back what it
// took over, since signing in isn't possible here.
func TestGoingOnInTheBackground(t *testing.T) {
	quit := func(keys string) func(*testing.T, *window) {
		return func(t *testing.T, w *window) { w.keys(t, keys) }
	}
	for name, c := range map[string]struct {
		setting, before bool // the setting is on; one runs in the background before
		end             func(*testing.T, *window)
		after           bool // one runs in the background after
		says            string
	}{
		":q":                    {true, true, quit(":q\r"), true, "still running in the background"},
		":q!":                   {true, true, quit(":q!\r"), true, "still running in the background"},
		"ctrl-c":                {true, true, quit("\x03"), true, "still running in the background"},
		":quit all":             {true, true, quit(":quit all\r"), false, ""},
		":qa":                   {true, true, quit(":qa\r"), false, ""},
		"the window closes":     {true, true, func(_ *testing.T, w *window) { w.pty.Close() }, true, ""},
		"kill":                  {true, true, func(_ *testing.T, w *window) { _ = w.cmd.Process.Signal(syscall.SIGTERM) }, false, ""},
		"interrupt":             {true, true, func(_ *testing.T, w *window) { _ = w.cmd.Process.Signal(syscall.SIGINT) }, false, ""},
		"setting off":           {false, true, quit(":q\r"), false, ""},
		"setting off, closes":   {false, true, func(_ *testing.T, w *window) { w.pty.Close() }, false, ""},
		"offline, none before":  {true, false, quit(":q\r"), false, ""},
		"turned on and then :q": {false, true, quit(":set background\r:q\r"), true, "still running in the background"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := linked(t) // before the others start: libsignal sets up its log when first used
			t.Parallel()
			env := environment(t, c.setting)
			var first owner
			if c.before {
				cmd := exec.Command(os.Args[0], "-background", "-data", dir)
				cmd.Env = env
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				go func() { _ = cmd.Wait() }()
				eventually(t, "the background", func() bool { first, _, _ = running(dir); return first.role == inBackground })
			}
			t.Cleanup(func() { // nothing stays behind
				if err := stopBackground(&strings.Builder{}, dir); err != nil {
					t.Error(err)
				}
			})
			w := open(t, env, "-offline", "-data", dir)
			eventually(t, "the screen", w.shows("no chats"))
			if who, _, _ := running(dir); who.role != onScreen {
				t.Fatalf("the screen didn't take over: %v", who)
			}
			c.end(t, w)
			err := w.wait(t)
			if c.says != "" {
				if err != nil {
					t.Errorf("ended with %v", err)
				}
				eventually(t, c.says, w.shows(c.says))
			} else if w.shows("in the background;")() {
				t.Error("it says that it goes on")
			}
			w.pty.Close() // the terminal it was started from
			time.Sleep(200 * time.Millisecond)
			who, yes, err := running(dir)
			if err != nil || yes != c.after || (yes && (who.role != inBackground || who == first)) {
				t.Errorf("afterwards: %v, running %v, %v", who, yes, err)
			}
		})
	}
}

func TestStartingInTheBackgroundSaysWhatIsWrong(t *testing.T) {
	t.Setenv(playEnv, "main")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := startBackground(t.TempDir()); err == nil || !strings.Contains(err.Error(), "not linked to a phone yet") {
		t.Errorf("got %v", err)
	}
	dir, _ := linked(t)
	play(t, "vimsapp", dir) // another one was faster
	if err := startBackground(dir); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("got %v", err)
	}
}

// failing is a WhatsApp that sends nothing, slowly.
type failing struct {
	ui.Backend
	err error
}

func (f failing) LoadChats() ([]*store.Chat, error) {
	return []*store.Chat{{JID: "ana@s.whatsapp.net", Name: "Ana", Msgs: []store.Msg{{ID: "1", Text: "hey", FromMe: true}}}}, nil
}

func (f failing) Send(chat, text string) tea.Cmd {
	return func() tea.Msg {
		time.Sleep(300 * time.Millisecond)
		return whatsapp.SentMsg{Chat: chat, Text: text, Err: f.err}
	}
}

func TestTheUserHearsWhatWasNotSentAfterTheWindowClosed(t *testing.T) {
	for want, err := range map[string]error{
		"Not sent to Ana | ":       errors.New("offline"),
		"Maybe not sent to Ana | ": &whatsapp.MaybeSentError{Err: errors.New("lost")},
	} {
		b := receive(t) // for its account and notifications
		wa := whatsapp.New(b.cli, b.st, waLog.Noop)
		cfg := &theme.Config{Theme: "whatsapp", ShowList: true, Notify: true, Path: filepath.Join(t.TempDir(), "config.json")}
		themes, order, e := cfg.LoadThemes()
		if e != nil {
			t.Fatal(e)
		}
		m := ui.New(failing{err: err}, b.st, cfg, themes, order, false)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		m.Update(whatsapp.ReloadMsg{})
		for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyRunes, Runes: []rune("i")}, {Type: tea.KeyRunes, Runes: []rune("hi")}, {Type: tea.KeyEnter}} {
			m.Update(k)
		}
		r := newReceiver(wa, b.st, true, "", waLog.Noop)
		r.Send(whatsapp.NewMsg{Alert: true, M: store.Msg{Chat: "38344111222@s.whatsapp.net", Text: "came meanwhile"}})
		finishSending(m, r, time.Minute, waLog.Noop)
		if got := b.shown(); !strings.HasPrefix(got, "+38344111222 | came meanwhile\n"+want) {
			t.Errorf("shown %q, want %q", got, want)
		}
		b.asked <- syscall.SIGTERM
		if err := b.end(t); err != nil {
			t.Error(err)
		}
	}
}

func environment(t *testing.T, setting bool) []string {
	t.Helper()
	conf := t.TempDir()
	if err := os.Mkdir(filepath.Join(conf, "vimsapp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conf, "vimsapp", "config.json"), fmt.Appendf(nil, `{"theme":"nord","show_list":true,"background":%v}`, setting), 0o600); err != nil {
		t.Fatal(err)
	}
	return append(os.Environ(), playEnv+"=main", "HTTPS_PROXY="+proxy(t, false), "NO_PROXY=", "HOME="+conf, "XDG_CONFIG_HOME="+conf)
}

func TestAScreenThatFails(t *testing.T) {
	for name, before := range map[string]bool{"brings the background back": true, "starts nothing new": false} {
		t.Run(name, func(t *testing.T) {
			dir, _ := linked(t)
			env := environment(t, true)
			if before {
				cmd := exec.Command(os.Args[0], "-background", "-data", dir)
				cmd.Env = env
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				go func() { _ = cmd.Wait() }()
				eventually(t, "the background", func() bool { who, _, _ := running(dir); return who.role == inBackground })
			}
			t.Cleanup(func() { _ = stopBackground(&strings.Builder{}, dir) })
			for what, args := range map[string][]string{"no network": {"-data", dir}, "no terminal": {"-offline", "-data", dir}} {
				cmd := exec.Command(os.Args[0], args...)
				cmd.Env = env
				cmd.SysProcAttr = detached() // from a terminal
				if out, err := cmd.CombinedOutput(); err == nil {
					t.Errorf("%s: it should fail: %s", what, out)
				}
				if who, yes, err := running(dir); err != nil || yes != before || (yes && who.role != inBackground) {
					t.Errorf("%s: afterwards %v, running %v, %v", what, who, yes, err)
				}
			}
		})
	}
}

func TestOnlyAFailedReadMeansTheWindowClosed(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"no error":   {nil, false},
		"read error": {fmt.Errorf("%w: %w", tea.ErrProgramKilled, errors.New("input/output error")), true},
		"panic":      {fmt.Errorf("%w: %w", tea.ErrProgramKilled, tea.ErrProgramPanic), false},
		"no tty":     {errors.New("could not open a new TTY"), false},
		"interrupt":  {fmt.Errorf("%w: %w", tea.ErrProgramKilled, tea.ErrInterrupted), false},
	} {
		if got := windowClosed(c.err); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestNotGoingOnIsSaidOnTheDesktopIfTheWindowIsGone(t *testing.T) {
	shown := desktop(t)
	t.Setenv(playEnv, "main")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := handover{dataDir: t.TempDir(), notify: true, log: waLog.Noop}
	if h.start() || h.start() || shown() != "" {
		t.Errorf("with a window: shown %q", shown())
	}
	h = handover{dataDir: t.TempDir(), notify: true, windowGone: true, log: waLog.Noop}
	if h.start() || h.start() { // the second does nothing
		t.Error("it can't start without an account")
	}
	if got := shown(); strings.Count(got, "vimsapp has stopped") != 1 || !strings.Contains(got, "not linked") {
		t.Errorf("shown %q", got)
	}
}

// A message that comes while the screen ends is notified by what comes after it, once.
func TestMessagesBetweenTheScreenAndTheBackground(t *testing.T) {
	shown := desktop(t)
	r := background.New(true, "", func(string) string { return "Ana" }, waLog.Noop)
	msg := func(id string) whatsapp.NewMsg {
		return whatsapp.NewMsg{Alert: true, M: store.Msg{Chat: "ana@s.whatsapp.net", ID: id, Text: id}}
	}
	var events router
	works := func(m tea.Msg) { events.arrived(m) }
	ending := func(tea.Msg) {}
	events.send(msg("seen"), works)
	quiet := msg("muted")
	quiet.Alert = false
	events.send(quiet, ending)
	events.send(msg("missed"), ending)
	events.divert(r)
	events.send(msg("later"), func(tea.Msg) { t.Error("the screen has ended") })
	r.Flush(t.Context())
	if got := shown(); got != "Ana | missed\nAna | later\n" {
		t.Errorf("shown %q", got)
	}
}

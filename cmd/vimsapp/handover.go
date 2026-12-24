package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/background"
	"github.com/ls30378/vimsapp/internal/notify"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/ui"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const (
	finishWait = 15 * time.Minute // to send what is on its way: the largest file may take that long
	startWait  = 10 * time.Second // for the vimsapp in the background to say that it runs
)

// handover is what the vimsapp that goes on in the background needs to know.
type handover struct {
	wanted     bool
	dataDir    string
	notify     bool // the user wants notifications
	windowGone bool // nobody would see what is printed
	log        waLog.Logger

	once sync.Once
	ok   bool
}

// start starts vimsapp in the background, once, and says how that went.
func (h *handover) start() (ok bool) {
	h.once.Do(func() { h.ok = h.tryStart() })
	return h.ok
}

func (h *handover) tryStart() (ok bool) {
	err := startBackground(h.dataDir)
	if err == nil {
		fmt.Println("vimsapp is still running in the background; vimsapp -stop ends it")
		return true
	}
	h.log.Errorf("starting: %v", err)
	fmt.Fprintln(os.Stderr, "vimsapp: could not go on in the background:", err)
	if h.windowGone && h.notify {
		if err := notify.Show("vimsapp has stopped", "It could not go on in the background: "+text.CleanLine(err.Error())); err != nil {
			h.log.Warnf("notifications: %v", err)
		}
	}
	return false
}

// startBackground starts this program again without a screen and waits until it runs, though not
// until it is connected.
func startBackground(dataDir string) (err error) {
	if !canStop {
		return errors.New("that doesn't work on this system")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if dataDir, err = filepath.Abs(dataDir); err != nil {
		return err
	}
	started, serviceErr := startService(exe, dataDir)
	if started {
		return nil
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, serviceErr)
		} else if serviceErr != nil {
			fmt.Fprintln(os.Stderr, "vimsapp: running without", serviceErr)
		}
	}()
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd := exec.Command(exe, "-background", "-data", dataDir)
	cmd.Dir = "/" // not to keep the folder it was started in, which may be on a disk to remove
	cmd.Env = append(os.Environ(), starterEnv+"=1")
	cmd.ExtraFiles = []*os.File{w}
	cmd.SysProcAttr = detached()
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Release() }()
	if err := r.SetReadDeadline(time.Now().Add(startWait)); err != nil {
		return err
	}
	said, err := bufio.NewReader(r).ReadString('\n')
	switch said = strings.TrimSpace(said); {
	case said == isRunning:
		return nil
	case said != "":
		return errors.New(said)
	case errors.Is(err, os.ErrDeadlineExceeded):
		_ = cmd.Process.Kill() // or it might still run after this says that it doesn't
		return fmt.Errorf("it takes too long to start; see %s", filepath.Join(dataDir, "vimsapp.log"))
	}
	return fmt.Errorf("it ended at once; see %s", filepath.Join(dataDir, "vimsapp.log"))
}

const (
	starterEnv = "VIMSAPP_STARTER" // set for a vimsapp that startBackground started
	isRunning  = "running"
)

// tellStarter tells the vimsapp that started this one, if one did, that it runs or why it can't.
func tellStarter(failed error) {
	if os.Getenv(starterEnv) == "" {
		return
	}
	os.Unsetenv(starterEnv) // once, and not for the programs this one starts
	pipe := os.NewFile(3, "starter")
	defer pipe.Close()
	said := isRunning
	if failed != nil {
		said = text.CleanLine(failed.Error())
	}
	_, _ = fmt.Fprintln(pipe, said)
}

// router brings the client's events to the screen, and to a receiver once the screen has ended.
type router struct {
	mu      sync.Mutex
	waiting []whatsapp.NewMsg // to notify about, sent to the screen but not there yet
	to      *background.Receiver
}

func (t *router) send(msg tea.Msg, screen func(tea.Msg)) {
	t.mu.Lock()
	if t.to != nil {
		t.to.Send(msg)
		t.mu.Unlock()
		return
	}
	if m, ok := msg.(whatsapp.NewMsg); ok && m.Alert {
		t.waiting = append(t.waiting, m)
	}
	t.mu.Unlock()
	screen(msg) // does nothing while the screen is ending
}

// arrived is told what the screen gets.
func (t *router) arrived(msg tea.Msg) {
	if m, ok := msg.(whatsapp.NewMsg); ok && m.Alert {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.waiting = slices.DeleteFunc(t.waiting, func(w whatsapp.NewMsg) bool { return w.M.Chat == m.M.Chat && w.M.ID == m.M.ID })
	}
}

// divert sends everything to r from now on, also what never got to the screen.
func (t *router) divert(r *background.Receiver) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.to = r
	for _, m := range t.waiting {
		r.Send(m)
	}
	t.waiting = nil
}

// finishSending sends what is still on its way after the window was closed, and tells the user
// about what may not have arrived. Meanwhile r notifies about new messages.
func finishSending(ended tea.Model, r *background.Receiver, limit time.Duration, log waLog.Logger) {
	ctx, cancel := context.WithCancel(context.Background())
	shown := make(chan struct{})
	go func() { r.Run(ctx); close(shown) }()
	unsent := ui.Finish(ended, limit)
	cancel()
	<-shown
	if len(unsent) > 0 {
		log.Warnf("not everything was sent, in %d chats", len(unsent))
	}
	for _, u := range unsent {
		if u.Maybe {
			r.Say("Maybe not sent to "+u.Chat, "Your last message or file may have arrived. Check your phone before you send it again.")
		} else {
			r.Say("Not sent to "+u.Chat, "Your last message or file was not sent.")
		}
	}
}

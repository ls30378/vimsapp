package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/ls30378/vimsapp/internal/background"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const (
	stopWait = 10 * time.Second // how long a vimsapp in the background may take to end
	stopMax  = 8 * time.Second  // when it gives up ending properly, so that it stays within that
	lockPoll = 50 * time.Millisecond
	// how long to wait for an owner of the lock that isn't known: it is just starting or ending
	unknownWait = time.Second
)

// pause is time.Sleep, but for tests.
var pause = time.Sleep

// takeOver locks the data folder for a vimsapp with a screen. One in the background is asked to
// end and gets wait to do it; any other is left alone. stopped tells whether there was one.
func takeOver(dir string, wait time.Duration) (release func(), warning string, stopped bool, err error) {
	var before, asked owner
	start := time.Now()
	for ; ; pause(lockPoll) {
		release, warning, err = lockData(dir, onScreen)
		var locked *lockedError
		if !errors.As(err, &locked) {
			return release, warning, asked.pid != 0, err
		}
		now := locked.owner
		waited := time.Since(start)
		switch {
		case now.role == onScreen, now.pid == 0 && asked.pid == 0 && waited > unknownWait:
			return nil, "", false, err
		case waited > wait:
			return nil, "", false, fmt.Errorf("the vimsapp in the background%s doesn't end; stop that process and try again", cmp.Or(now, asked))
		// For an instant after a crash, the file can name the program that crashed and not the one
		// that has the lock now. Only who is there twice in a row is asked to end.
		case now.role == inBackground && now == before && now != asked:
			if err := askToStop(now.pid); err != nil {
				return nil, "", false, fmt.Errorf("stopping the vimsapp in the background%s: %w", now, err)
			}
			asked = now
		}
		before = now
	}
}

// lockForBackground locks the data folder for a vimsapp in the background, which never takes it
// from another one.
func lockForBackground(dir string) (release func(), warning string, err error) {
	for start := time.Now(); ; pause(lockPoll) {
		release, warning, err = lockData(dir, inBackground)
		var locked *lockedError
		if !errors.As(err, &locked) || locked.owner.pid != 0 || time.Since(start) > unknownWait {
			return release, warning, err
		}
	}
}

// running tells who has the data folder.
func running(dir string) (who owner, yes bool, err error) {
	if _, err := os.Stat(lockPath(dir)); errors.Is(err, os.ErrNotExist) {
		return owner{}, false, nil // don't make the file, or the folder, only to look
	}
	f, err := openLocked(lockPath(dir))
	if errors.Is(err, errLocked) {
		return readOwner(lockPath(dir)), true, nil
	}
	if f != nil {
		f.Close()
	}
	if err != nil {
		return owner{}, false, fmt.Errorf("can't tell whether vimsapp is running: %w", err)
	}
	return owner{}, false, nil
}

func printStatus(w io.Writer, dir string) error {
	who, yes, err := running(dir)
	if err != nil {
		return err
	}
	s := "vimsapp is not running"
	switch {
	case yes && who.role == inBackground:
		s = fmt.Sprintf("vimsapp is running in the background%s", who)
	case yes && who.role == onScreen:
		s = fmt.Sprintf("vimsapp is open in a terminal%s", who)
	case yes:
		s = "vimsapp is starting or ending"
	}
	_, err = fmt.Fprintln(w, s)
	return err
}

// stopBackground ends a vimsapp in the background, never one with a screen.
func stopBackground(w io.Writer, dir string) error {
	who, yes, err := running(dir)
	if err != nil {
		return err
	}
	if !yes {
		_, err = fmt.Fprintln(w, "vimsapp is not running")
		return err
	}
	if who.role == onScreen {
		return fmt.Errorf("vimsapp is open in a terminal%s; quit it there with :q", who)
	}
	release, _, _, err := takeOver(dir, stopWait)
	if err != nil {
		return err
	}
	release()
	_, err = fmt.Fprintln(w, "vimsapp no longer runs in the background")
	return err
}

// maxReconnects caps the wait between two tries to connect, which grows by 2 seconds each time.
const maxReconnects = 30

// newReceiver makes what notifies when there is no screen.
func newReceiver(wa *whatsapp.Client, st *store.Store, notifications bool, dataDir string, log waLog.Logger) *background.Receiver {
	return background.New(notifications, dataDir, func(chat string) string {
		name, err := st.ChatName(chat) // the client doesn't know groups before it has connected
		if err != nil {
			log.Warnf("chat name: %v", err)
		}
		if name == "" {
			name = wa.ChatName(context.Background(), chat)
		}
		return name
	}, log)
}

// runBackground receives messages until it is asked to end, or WhatsApp ends it for good.
func runBackground(cli *whatsmeow.Client, wa *whatsapp.Client, st *store.Store, notifications bool, dataDir string, asked <-chan os.Signal, log waLog.Logger) error {
	if cli.Store.ID == nil {
		return finalError{errors.New("not linked to a phone yet: start vimsapp without -background and link it first")}
	}
	r := newReceiver(wa, st, notifications, dataDir, log)
	wa.SetSender(r.Send)
	showing, stopShowing := context.WithCancel(context.Background())
	defer stopShowing()
	shown := make(chan struct{})
	go func() { r.Run(showing); close(shown) }()

	over := make(chan string, 1)
	cli.AddEventHandler(func(evt any) {
		if e, ok := evt.(events.PermanentDisconnect); ok {
			select {
			case over <- e.PermanentDisconnectDescription():
			default:
			}
		}
	})
	cli.InitialAutoReconnect = true // it may start before the network is there
	cli.AutoReconnectHook = func(error) bool {
		cli.AutoReconnectErrors = min(cli.AutoReconnectErrors, maxReconnects)
		return true
	}
	conn, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	failed := make(chan error, 1)
	go func() { // a network that never answers would keep it from hearing that it should end
		if err := cli.ConnectContext(conn); err != nil {
			failed <- err
		}
	}()
	log.Infof("started")
	tellStarter(nil)
	tellSystemd()

	var why error
	select {
	case <-asked:
	case err := <-failed:
		why = fmt.Errorf("connecting: %w", err)
	case s := <-over:
		why = finalError{fmt.Errorf("WhatsApp ended the connection (%s): open vimsapp to see to it", s)}
	}
	code := 0
	if why != nil {
		code = exitCode(why)
		log.Errorf("%v", why)
	}
	// whatever hangs below, the next vimsapp may be waiting
	defer time.AfterFunc(stopMax, func() { os.Exit(code) }).Stop()
	disconnect(cli, wa, hangUp)
	stopShowing()
	<-shown
	if why != nil {
		r.Say("vimsapp has stopped", text.CleanLine(why.Error()))
	}
	log.Infof("ended")
	return why
}

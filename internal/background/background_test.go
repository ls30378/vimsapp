package background

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ls30378/vimsapp/internal/notify"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// lines is a log that keeps what is written to it.
type lines struct {
	waLog.Logger
	mu  sync.Mutex
	all []string
}

func (l *lines) Warnf(f string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all = append(l.all, fmt.Sprintf(f, args...))
}

func incoming(chat, who, text string) whatsapp.NewMsg {
	return whatsapp.NewMsg{M: store.Msg{Chat: chat, SenderName: who, Text: text}, Alert: true}
}

// start runs a receiver whose notifications go to the channel.
func start(t *testing.T, fail error) (*Receiver, *lines, chan string) {
	t.Helper()
	log, shown := &lines{Logger: waLog.Noop}, make(chan string, 10)
	names := map[string]string{"ana@s.whatsapp.net": "Ana Kelmendi", "fam@g.us": "Family"}
	r := New(true, t.TempDir(), func(chat string) string { return names[chat] }, log)
	r.show = func(title, body string) error {
		shown <- title + " | " + body
		return fail
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return r, log, shown
}

func next(t *testing.T, shown chan string) string {
	t.Helper()
	select {
	case s := <-shown:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
		return ""
	}
}

func TestNotifiesLikeTheScreen(t *testing.T) {
	r, _, shown := start(t, nil)
	quiet := incoming("fam@g.us", "Mom", "muted")
	quiet.Alert = false
	r.Send(quiet)
	r.Send(whatsapp.ConnMsg(true))
	r.Send(incoming("ana@s.whatsapp.net", "Ana Kelmendi", "hi"))
	r.Send(incoming("fam@g.us", "Mom", "dinner"))
	r.Send(incoming("38344111222@s.whatsapp.net", "x", "new here"))
	for _, want := range []string{"Ana Kelmendi | hi", "Family | Mom: dinner", "+38344111222 | new here"} {
		if got := next(t, shown); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestTheSettingStopsNotifications(t *testing.T) {
	r := New(false, "", func(string) string { return "" }, waLog.Noop) // Run isn't running: nothing is taken off
	r.Send(incoming("fam@g.us", "Mom", "off"))
	if len(r.queue) != 0 {
		t.Fatal("nothing should be waiting to be shown")
	}
}

func TestAFailureIsLoggedOnceAndTheNextIsStillTried(t *testing.T) {
	r, log, shown := start(t, errors.New("no service"))
	for range 3 {
		r.Send(incoming("fam@g.us", "Mom", "hi"))
		next(t, shown)
	}
	r.Send(incoming("fam@g.us", "Mom", "last"))
	next(t, shown) // so the three before are dealt with
	log.mu.Lock()
	defer log.mu.Unlock()
	if !slices.Equal(log.all, []string{"notifications: no service"}) {
		t.Fatalf("log: %q", log.all)
	}
}

func TestASlowServiceNeverBlocksTheClient(t *testing.T) {
	log := &lines{Logger: waLog.Noop}
	r := New(true, "", func(string) string { return "" }, log) // Run isn't running: nothing is taken off
	done := make(chan struct{})
	go func() {
		for range maxWaiting + 1 {
			r.Send(incoming("fam@g.us", "Mom", "hi"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Send waits")
	}
	if len(r.queue) != maxWaiting || len(log.all) != 1 {
		t.Fatalf("%d waiting, log %q", len(r.queue), log.all)
	}
}

func TestNothingMoreIsShownAfterTheEnd(t *testing.T) {
	for range 20 { // the wrong order would only come up by chance
		r := New(true, "", func(string) string { return "" }, waLog.Noop)
		ctx, cancel := context.WithCancel(context.Background())
		shown := 0
		r.show = func(string, string) error {
			shown++
			cancel() // while this one is being shown
			return nil
		}
		for range 5 {
			r.Send(incoming("fam@g.us", "Mom", "hi"))
		}
		r.Run(ctx)
		if shown != 1 {
			t.Fatalf("%d shown", shown)
		}
	}
}

// Without a screen, stdout may be a log: the bell doesn't belong there.
func TestAFailureRingsNoBell(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no notify-send
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdout := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = stdout }()
	if err := New(true, "", nil, waLog.Noop).show("a", "b"); err == nil {
		t.Error("it should have failed")
	}
	if b, err := os.ReadFile(out.Name()); err != nil || len(b) != 0 {
		t.Errorf("wrote %q (%v)", b, err)
	}
}

func TestNotesWhenAMessageCameForStatusBars(t *testing.T) {
	r, _, shown := start(t, nil)
	before := time.Now().Unix()
	r.Send(incoming("ana@s.whatsapp.net", "Ana Kelmendi", "hi"))
	next(t, shown) // noted before it is shown
	data, err := os.ReadFile(filepath.Join(r.dir, notify.AlertFile))
	if err != nil {
		t.Fatal(err)
	}
	at, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || at < before || at > time.Now().Unix() {
		t.Fatalf("noted %q, %v", data, err)
	}
}

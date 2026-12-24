package ui

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// phone sends what it is given: the outcome depends on the text, or on the name of the file.
type phone struct {
	fakeBackend
	mu    sync.Mutex
	calls []string
	takes time.Duration
	fails map[string]error
	begun chan struct{} // gets a value when something starts going out, if set
}

func (p *phone) deliver(chat, what string) (store.Msg, error) {
	p.mu.Lock()
	p.calls = append(p.calls, what)
	p.mu.Unlock()
	if p.begun != nil {
		p.begun <- struct{}{}
	}
	time.Sleep(p.takes)
	return store.Msg{Chat: chat, ID: what, FromMe: true, TS: time.Now(), Text: what}, p.fails[what]
}

func (p *phone) Send(chat, text string) tea.Cmd {
	return func() tea.Msg {
		m, err := p.deliver(chat, text)
		return whatsapp.SentMsg{Chat: chat, Text: text, M: m, Err: err}
	}
}

func (p *phone) SendFile(chat, path, _ string) tea.Cmd {
	return func() tea.Msg {
		m, err := p.deliver(chat, filepath.Base(path))
		return whatsapp.FileSentMsg{Chat: chat, M: m, Err: err}
	}
}

func (p *phone) wantCalls(t *testing.T, want ...string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Equal(p.calls, want) {
		t.Fatalf("sent %q, want %q", p.calls, want)
	}
}

func wantUnsent(t *testing.T, got []Unsent, want ...Unsent) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("unsent %v, want %v", got, want)
	}
}

func TestFinishSendsEverythingOnceAndInOrder(t *testing.T) {
	m, _, drop := filesModel(t)
	p := &phone{takes: 20 * time.Millisecond}
	m.wa = p
	press(m, "l")
	drop("a.pdf")
	drop("b.pdf")
	drop("c.pdf")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	begun := make(chan struct{}, 3)
	p.begun = begun
	go run(cmd) // the interface started the first file, and won't see how it ends
	<-begun
	wantUnsent(t, Finish(m, time.Minute))
	p.wantCalls(t, "a.pdf", "b.pdf", "c.pdf")
	wantUnsent(t, Finish(m, time.Minute)) // nothing is left to do
	p.wantCalls(t, "a.pdf", "b.pdf", "c.pdf")
}

// Bubble Tea may end before it starts a command that it was given.
func TestFinishSendsWhatWasNeverStarted(t *testing.T) {
	m := testModel(t)
	p := &phone{}
	m.wa = p
	cmd := m.sendText(ana, "hi")
	wantUnsent(t, Finish(m, time.Minute))
	run(cmd) // even if it does start it later
	p.wantCalls(t, "hi")
}

// The text went out and failed, but the interface ended before it could say so.
func TestFinishReportsAnOutcomeNobodySaw(t *testing.T) {
	m := testModel(t)
	p := &phone{fails: map[string]error{"hi": errors.New("offline")}}
	m.wa = p
	run(m.sendText(ana, "hi"))
	wantUnsent(t, Finish(m, time.Minute), Unsent{"Ana Kelmendi", false})
	p.wantCalls(t, "hi")
}

func TestWhatTheScreenHasDealtWithIsNotReportedAgain(t *testing.T) {
	m := testModel(t)
	p := &phone{fails: map[string]error{"hi": errors.New("offline")}}
	m.wa = p
	for _, msg := range run(m.sendText(ana, "hi")) {
		m.Update(msg)
	}
	if m.texts != 0 || len(m.sending) != 0 || m.unsent[ana]+string(m.draft) != "hi" {
		t.Fatalf("%d texts, %d on their way, draft %q", m.texts, len(m.sending), m.unsent[ana]+string(m.draft))
	}
	wantUnsent(t, Finish(m, time.Minute))
}

func TestAFailedFileStopsTheRestOfItsChatOnly(t *testing.T) {
	m, _, drop := filesModel(t)
	p := &phone{fails: map[string]error{"a.pdf": &whatsapp.MaybeSentError{Err: errors.New("lost")}}}
	m.wa = p
	m.openChat(ana)
	drop("a.pdf")
	drop("b.pdf")
	press(m, "enter")
	press(m, "esc")
	m.openChat(fam)
	drop("c.pdf")
	press(m, "enter")
	wantUnsent(t, Finish(m, time.Minute), Unsent{"Ana Kelmendi", true})
	p.wantCalls(t, "a.pdf", "c.pdf")
}

func TestFinishGivesUpAfterTheLimit(t *testing.T) {
	m, _, drop := filesModel(t)
	m.openChat(ana)
	drop("a.pdf")
	drop("b.pdf")
	press(m, "enter")
	press(m, "esc")
	m.openChat(fam)
	drop("c.pdf")
	press(m, "enter")
	m.sending = nil // made for the backend before; this one hangs
	synctest.Test(t, func(t *testing.T) {
		p := &phone{takes: time.Hour}
		m.wa = p
		m.sendNext()
		start := time.Now()
		wantUnsent(t, Finish(m, time.Minute), Unsent{"Ana Kelmendi", true}, Unsent{"Family", false})
		if took := time.Since(start); took != time.Minute {
			t.Errorf("took %v", took)
		}
		p.wantCalls(t, "a.pdf")
		time.Sleep(time.Hour) // the one that hung ends too
	})
}

func TestATextPluginsAreLookingAtIsReported(t *testing.T) {
	m := testModel(t)
	m.plug = &plugins{asking: &draftAsk{chat: fam, raw: "hi", text: "hi"}}
	wantUnsent(t, Finish(m, time.Minute), Unsent{"Family", false})
}

func TestQuittingAnywayDoesNotSendTheRest(t *testing.T) {
	m := testModel(t)
	p := &phone{}
	m.wa = p
	m.sendText(ana, "hi")
	m.exec("q!")
	wantUnsent(t, Finish(m, time.Minute))
	p.wantCalls(t)
}

// closing is a terminal that is closed when the channel is.
type closing chan struct{}

func (c closing) Read([]byte) (int, error) {
	<-c
	return 0, errors.New("input/output error")
}

func TestFinishAfterTheTerminalIsGone(t *testing.T) {
	m := testModel(t)
	p := &phone{takes: 100 * time.Millisecond, begun: make(chan struct{}, 1), fails: map[string]error{"hi": errors.New("offline")}}
	m.wa = p
	send := m.sendText(ana, "hi")
	terminal := make(closing)
	prog := tea.NewProgram(withStart{m, send}, tea.WithInput(terminal), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	go func() {
		<-p.begun
		close(terminal)
	}()
	if _, err := prog.Run(); err == nil {
		t.Fatal("the program should have failed to read")
	}
	wantUnsent(t, Finish(m, time.Minute), Unsent{"Ana Kelmendi", false})
	p.wantCalls(t, "hi")
}

// withStart is the interface with one command to begin with.
type withStart struct {
	tea.Model
	cmd tea.Cmd
}

func (w withStart) Init() tea.Cmd { return w.cmd }

func TestQuittingCompletely(t *testing.T) {
	for cmd, all := range map[string]bool{"q": false, "quit": false, "q!": false, "qa": true, "quit all": true, "qa!": true, "quit all!": true} {
		m := testModel(t)
		if !m.known(cmd) || m.exec(cmd) == nil {
			t.Errorf(":%s doesn't quit", cmd)
		}
		if byUser, stopAll := Quit(m); !byUser || stopAll != all {
			t.Errorf(":%s: by user %v, stop all %v", cmd, byUser, stopAll)
		}
	}
	m := testModel(t)
	m.wa = &phone{}
	m.sendText(ana, "hi")
	if m.exec("quit all") != nil || m.stopAll {
		t.Error(":quit all has to wait for what is being sent, and be forgotten if it does")
	}
}

func TestTheBackgroundSetting(t *testing.T) {
	m := testModel(t)
	rows := func() (s string) {
		for _, c := range m.commands() {
			s += ":" + c.cmd + "\n"
		}
		return s
	}
	if s := rows(); !strings.Contains(s, ":set background\n") || strings.Contains(s, "quit all") {
		t.Fatalf("off: %s", s)
	}
	press(m, ":")
	typeText(m, "set background")
	press(m, "enter")
	saved, err := os.ReadFile(m.cfg.Path)
	if err != nil || !strings.Contains(string(saved), `"background": true`) || !strings.Contains(m.status, ":quit all") {
		t.Fatalf("saved %s, %v, status %q", saved, err, m.status)
	}
	if s := rows(); !strings.Contains(s, ":set nobackground\n") || !strings.Contains(s, ":quit all\n") {
		t.Fatalf("on: %s", s)
	}
	m.exec("set nobackground")
	if m.cfg.Background {
		t.Fatal("still on")
	}
}

package ui

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// delivery is a text or file on its way out, and the message that brings its outcome to the
// interface. When the interface ends, Bubble Tea may not have started its command yet, or drops
// what it returns. So the outcome is kept here, and whoever asks first starts it, only once.
type delivery struct {
	chat   string
	send   tea.Cmd
	once   sync.Once
	result tea.Msg
}

// run sends it, or waits until it was sent.
func (o *delivery) run() tea.Msg {
	o.once.Do(func() { o.result = o.send() })
	return o
}

// track makes the command that sends something part of what Finish waits for.
func (m *model) track(chat string, send tea.Cmd) tea.Cmd {
	o := &delivery{chat: chat, send: send}
	m.sending = append(m.sending, o)
	return o.run
}

// sent deals with the outcome of something that was sent.
func (m *model) sent(o *delivery) tea.Cmd {
	m.sending = slices.DeleteFunc(m.sending, func(other *delivery) bool { return other == o })
	_, cmd := m.update(o.result)
	return cmd
}

// Unsent names a chat for which something was not sent when the interface ended.
type Unsent struct {
	Chat  string // its display name
	Maybe bool   // it may have arrived all the same
}

// Finish sends what is still on its way out after the interface has ended without asking, as when
// its window was closed. It returns the chats for which that failed, or took longer than limit.
// Call it after the program's Run has returned, and before the store and the connection close.
// ended is the model from New: after a crash, Run returns none.
func Finish(ended tea.Model, limit time.Duration) []Unsent {
	m := ended.(*model)
	if m.quitting { // by the user: ":q" had nothing left to send, and ":q!" doesn't wait
		return nil
	}
	var out []Unsent
	failed := func(jid string, maybe bool) {
		name := "+" + strings.SplitN(jid, "@", 2)[0]
		if c := m.chat(jid); c != nil && c.Name != "" {
			name = c.Name
		}
		for i := range out {
			if out[i].Chat == name {
				out[i].Maybe = out[i].Maybe || maybe
				return
			}
		}
		out = append(out, Unsent{name, maybe})
	}
	if m.plug != nil && m.plug.asking != nil { // Enter was pressed, but it never went out
		failed(m.plug.asking.chat, false)
		m.plug.asking = nil
	}

	late := time.After(limit)
	stop := make(chan struct{})
	defer close(stop)
	done := make(chan *delivery)
	waiting := map[*delivery]bool{}
	for len(m.sending) > 0 {
		for _, o := range m.sending { // the outcome of a file adds the next one
			if waiting[o] {
				continue
			}
			waiting[o] = true
			go func() {
				o.run()
				select {
				case done <- o:
				case <-stop:
				}
			}()
		}
		select {
		case o := <-done:
			if err := sendError(o.result); err != nil {
				var maybe *whatsapp.MaybeSentError
				failed(o.chat, errors.As(err, &maybe))
			}
			m.sent(o) // the same rules as on the screen, for example for the other files of a chat
		case <-late:
			for _, o := range m.sending {
				failed(o.chat, true)
			}
			for _, f := range m.outbox {
				failed(f.chat, false)
			}
			return out
		}
	}
	return out
}

func sendError(result tea.Msg) error {
	switch r := result.(type) {
	case whatsapp.SentMsg:
		return r.Err
	case whatsapp.FileSentMsg:
		return r.Err
	}
	return nil
}

// Quit tells how the interface ended: whether the user quit, and whether that was to stop vimsapp
// completely. Call it after Run has returned, with the model from New.
func Quit(ended tea.Model) (byUser, stopAll bool) {
	m := ended.(*model)
	return m.quitting, m.stopAll
}

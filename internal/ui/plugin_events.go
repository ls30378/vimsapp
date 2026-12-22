package ui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/store"
)

// What plugins react to: events and timers.

const (
	evStarted    = "started"     // the plugin has loaded
	evChatOpened = "chat_opened" // with the chat, if the plugin may read messages
	evMessage    = "message"     // a new message came; needs messages.read
	evQuitting   = "quitting"    // the plugin is about to end: vimsapp quits, or it is turned off

	readPerm  = "messages.read"
	lastWords = 2 * time.Second // for all plugins together to deal with evQuitting
	maxHooks  = 50              // events and timers of one plugin
)

type pluginEvent struct {
	name string
	ref  plugin.Ref
}

type pluginTimer struct {
	id    int
	every time.Duration
	next  time.Time
	busy  <-chan struct{} // until this is closed the last run isn't finished
	ref   plugin.Ref
}

type pluginTickMsg struct{}

func pluginTick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return pluginTickMsg{} })
}

func eventArgs(c plugin.Call) (name string, fn plugin.FnRef, err error) {
	if err = c.Decode(&name, &fn); err != nil {
		return "", fn, err
	}
	if !slices.Contains([]string{evStarted, evChatOpened, evMessage, evQuitting}, name) || fn.Fn == 0 {
		return "", fn, errors.New("needs started, chat_opened, message or quitting, and a function")
	}
	return name, fn, nil
}

// eventPerm is the permission vimsapp.on needs.
func eventPerm(c plugin.Call) (string, error) {
	name, _, err := eventArgs(c)
	if name == evMessage {
		return readPerm, err
	}
	return "", err
}

func (p *plugins) hooks(name string) (n int) {
	for _, e := range p.events {
		if e.ref.Plugin == name {
			n++
		}
	}
	for _, t := range p.timers {
		if t.ref.Plugin == name {
			n++
		}
	}
	return n
}

// on is vimsapp.on(event, function).
func (p *plugins) on(c plugin.Call) error {
	name, fn, err := eventArgs(c)
	if err != nil {
		return err
	}
	if p.hooks(c.Plugin) >= maxHooks {
		return errors.New("too many events and timers")
	}
	ref := c.Ref(fn)
	p.events = append(p.events, pluginEvent{name, ref}) // also evStarted, so that it counts
	if name == evStarted {
		return p.mgr.Invoke(ref, nil) // it waits until init.lua is done
	}
	return nil
}

// every is vimsapp.every(seconds, function). It returns a number for vimsapp.cancel.
func (p *plugins) every(c plugin.Call) (int, error) {
	var secs float64
	var fn plugin.FnRef
	if err := c.Decode(&secs, &fn); err != nil {
		return 0, err
	}
	if !(secs >= 1 && secs <= 24*60*60) || fn.Fn == 0 {
		return 0, errors.New("needs 1 to 86400 seconds and a function")
	}
	if p.hooks(c.Plugin) >= maxHooks {
		return 0, errors.New("too many events and timers")
	}
	p.lastTimer++
	d := time.Duration(secs * float64(time.Second))
	p.timers = append(p.timers, pluginTimer{id: p.lastTimer, every: d, next: time.Now().Add(d), ref: c.Ref(fn)})
	return p.lastTimer, nil
}

// cancel is vimsapp.cancel(number). A timer that is gone already is fine.
func (p *plugins) cancel(c plugin.Call) error {
	var id int
	if err := c.Decode(&id); err != nil {
		return err
	}
	p.timers = slices.DeleteFunc(p.timers, func(t pluginTimer) bool { return t.id == id && t.ref.Plugin == c.Plugin })
	return nil
}

// tick runs the timers that are due. One that is still busy runs once when it is done.
func (p *plugins) tick(now time.Time) {
	// the longest waiting first, as the queue may not have room for all
	slices.SortStableFunc(p.timers, func(a, b pluginTimer) int { return a.next.Compare(b.next) })
	for i := range p.timers {
		t := &p.timers[i]
		if now.Before(t.next) {
			continue
		}
		if t.busy != nil {
			select {
			case <-t.busy:
			default:
				continue
			}
		}
		if done, err := p.mgr.InvokeDone(t.ref); err == nil { // or else its queue is full
			t.busy, t.next = done, now.Add(t.every)
		}
	}
}

// pluginEvent tells the plugins that asked for it. Those that can't keep up miss some.
func (m *model) pluginEvent(name string, c *store.Chat, msg *store.Msg) {
	if m.plug == nil {
		return
	}
	if msg != nil { // WhatsApp may bring one twice
		key := msg.Chat + " " + msg.ID
		if slices.Contains(m.plug.seen, key) {
			return
		}
		m.plug.seen = append(m.plug.seen, key)
		m.plug.seen = m.plug.seen[max(0, len(m.plug.seen)-200):]
	}
	for _, e := range m.plug.events {
		if e.name != name {
			continue
		}
		may := m.plug.mgr.May(e.ref, readPerm) // asked each time: it may have been taken away
		switch {
		case name == evMessage && !may:
		case !may || c == nil:
			_ = m.plug.mgr.Invoke(e.ref, nil)
		default:
			chat := map[string]any{"id": c.JID, "name": c.Name, "group": c.Group}
			if msg == nil {
				_ = m.plug.mgr.Invoke(e.ref, nil, chat)
				continue
			}
			_ = m.plug.mgr.Invoke(e.ref, nil, map[string]any{"chat": chat, "id": msg.ID, "sender": msg.SenderName, "from_me": msg.FromMe,
				"text": msg.Text, "time": msg.TS.Unix()})
		}
	}
}

// goodbyes are the evQuitting functions of one plugin, or of all for "".
func (p *plugins) goodbyes(name string) []plugin.Ref {
	var out []plugin.Ref
	for _, e := range p.events {
		if e.name == evQuitting && (name == "" || name == e.ref.Plugin) {
			out = append(out, e.ref)
		}
	}
	return out
}

// sayGoodbye runs them and waits, but not for longer than lastWords. Not from Update: the
// functions may need it.
func (p *plugins) sayGoodbye(refs []plugin.Ref) {
	ctx, cancel := context.WithTimeout(context.Background(), lastWords)
	defer cancel()
	var wg sync.WaitGroup
	for _, r := range refs {
		wg.Go(func() { p.mgr.InvokeAndWait(ctx, r) })
	}
	wg.Wait()
}

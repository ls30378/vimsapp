package ui

import (
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// receipts records which messages were marked as read.
type receipts struct {
	fakeBackend
	ids []string
}

func (r *receipts) MarkRead(_ string, msgs []store.Msg) tea.Cmd {
	for _, m := range msgs {
		r.ids = append(r.ids, m.ID)
	}
	return noop
}

// TestAMessageBehindAnotherPageIsNotRead: only what is on screen may get a read receipt.
func TestAMessageBehindAnotherPageIsNotRead(t *testing.T) {
	for _, c := range []struct {
		name  string
		cover func(m *model)
		close string
	}{
		{"help", func(m *model) { press(m, "?") }, "?"},
		{"help closed with Esc", func(m *model) { press(m, "?") }, "esc"},
		{"plugin page", func(m *model) { m.plug.page = "list" }, "q"},
		{"question", func(m *model) { m.plug.ask = &question{pl: &plugin.Plugin{}, no: "no"} }, "n"},
		{"list of commands", func(m *model) { press(m, ":") }, "esc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, r := newPluginModel(t, t.TempDir()).model, &receipts{}
			m.wa = r
			m.openChat(ana)
			r.ids = nil
			c.cover(m)
			for _, id := range []string{"one", "two"} {
				m.Update(whatsapp.NewMsg{M: store.Msg{Chat: ana, ID: id, Sender: ana, TS: time.Now(), Text: id}})
			}
			if len(r.ids) != 0 || m.chat(ana).Unread != 2 {
				t.Fatalf("read %v, unread %d", r.ids, m.chat(ana).Unread)
			}
			press(m, c.close)
			if len(r.ids) != 2 || m.chat(ana).Unread != 0 || m.newFrom != "one" {
				t.Fatalf("after closing: read %v, unread %d, new from %q", r.ids, m.chat(ana).Unread, m.newFrom)
			}
			m.Update(whatsapp.NewMsg{M: store.Msg{Chat: ana, ID: "three", Sender: ana, TS: time.Now(), Text: "three"}})
			if len(r.ids) != 3 {
				t.Fatalf("a message on screen is read at once: %v", r.ids)
			}
		})
	}
}

func TestClosingTheHelpReadsNothingWhileTheListHasTheFocus(t *testing.T) {
	m, r := testModel(t), &receipts{}
	m.wa = r
	m.openChat(ana)
	r.ids = nil
	press(m, "h", "?")
	m.Update(whatsapp.NewMsg{M: store.Msg{Chat: ana, ID: "one", Sender: ana, TS: time.Now(), Text: "one"}})
	press(m, "?")
	if len(r.ids) != 0 || m.chat(ana).Unread != 1 {
		t.Fatalf("read %v, unread %d", r.ids, m.chat(ana).Unread)
	}
}

func newMsg(id string) whatsapp.NewMsg {
	return whatsapp.NewMsg{M: store.Msg{Chat: ana, ID: id, Sender: ana, TS: time.Now(), Text: id}, Alert: true}
}

// coveredModel has Ana's chat open and the plugin page over it.
func coveredModel(t *testing.T) (*model, *receipts) {
	m, r := newPluginModel(t, t.TempDir()).model, &receipts{}
	m.wa = r
	m.openChat(ana)
	r.ids = nil
	m.plug.page = "list"
	return m, r
}

func TestFromOnePageToAnotherNothingIsRead(t *testing.T) {
	m, r := coveredModel(t)
	m.Update(newMsg("one"))
	press(m, ":")
	if len(r.ids) != 0 {
		t.Fatalf("the list of commands covers it too: %v", r.ids)
	}
	typeText(m, "read")
	press(m, "enter")
	if len(r.ids) != 0 || m.chat(ana).Unread != 0 {
		t.Fatalf(":read sends no receipts: %v, unread %d", r.ids, m.chat(ana).Unread)
	}
}

func TestQuittingReadsNothing(t *testing.T) {
	for _, keys := range [][]string{{"ctrl+c"}, {":", "q", "enter"}, {":", "q", "!", "enter"}} {
		m, r := coveredModel(t)
		m.Update(newMsg("one"))
		for _, k := range keys {
			if k == "ctrl+c" {
				m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			} else {
				press(m, k)
			}
		}
		if !m.quitting || len(r.ids) != 0 || m.chat(ana).Unread != 1 {
			t.Errorf("%v: quitting %v, read %v, unread %d", keys, m.quitting, r.ids, m.chat(ana).Unread)
		}
	}
}

func TestAPageThatClosesByItselfShowsTheMessages(t *testing.T) {
	m, r := coveredModel(t)
	m.plug.getting = &getting{what: "a/b", cancel: func() {}}
	m.plug.page = "getting"
	m.Update(newMsg("one"))
	if len(r.ids) != 0 {
		t.Fatalf("read %v", r.ids)
	}
	m.Update(pluginGotMsg{get: m.plug.getting, source: "a/b", err: errors.New("no network")})
	if len(r.ids) != 1 || m.chat(ana).Unread != 0 {
		t.Fatalf("read %v, unread %d", r.ids, m.chat(ana).Unread)
	}
}

func TestACoveredChatNotifies(t *testing.T) {
	m, _ := coveredModel(t)
	m.cfg.Notify = true
	c := m.chat(ana)
	if m.alert(store.Msg{Chat: ana, Text: "hi"}) == nil {
		t.Fatal("nobody can see the message, so it should notify")
	}
	press(m, "q")
	if m.alert(store.Msg{Chat: c.JID, Text: "hi"}) != nil {
		t.Fatal("the message is on screen")
	}
}

// TestAMessageAReloadAlreadyLoaded: the reload counted it as unread, and its event comes after.
func TestAMessageAReloadAlreadyLoaded(t *testing.T) {
	m, r := coveredModel(t)
	msg := newMsg("one")
	c := m.chat(ana)
	c.Msgs, c.Unread = append(c.Msgs, msg.M), 1
	m.Update(msg)
	if len(r.ids) != 0 || c.Unread != 1 {
		t.Fatalf("covered: read %v, unread %d", r.ids, c.Unread)
	}
	m.plug.page = ""
	m.Update(msg)
	if len(r.ids) != 1 || c.Unread != 0 {
		t.Fatalf("on screen: read %v, unread %d", r.ids, c.Unread)
	}
}

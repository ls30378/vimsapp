package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// run executes a command and any commands batched in it, and returns their messages.
func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, c := range batch {
		out = append(out, run(c)...)
	}
	return out
}

func notifyModel(t *testing.T) (*model, *[]string) {
	m := testModel(t)
	var shown []string
	m.notify = func(title, body string) error {
		shown = append(shown, title+" | "+body)
		return nil
	}
	return m, &shown
}

func incoming(chat, id, who, text string) whatsapp.NewMsg {
	return whatsapp.NewMsg{M: store.Msg{Chat: chat, ID: id, SenderName: who, TS: time.Now(), Text: text}, Alert: true}
}

func TestNotifiesUnlessTheChatIsBeingLookedAt(t *testing.T) {
	m, shown := notifyModel(t)
	press(m, "l") // Ana is open and focused
	send := func(msg whatsapp.NewMsg) {
		_, cmd := m.Update(msg)
		run(cmd)
	}
	send(incoming("ana@s.whatsapp.net", "1", "Ana", "seen"))
	if len(*shown) != 0 {
		t.Fatalf("the chat on screen should not notify: %q", *shown)
	}
	send(incoming("fam@g.us", "2", "Mom", "dinner"))
	m.Update(tea.BlurMsg{})
	send(incoming("ana@s.whatsapp.net", "3", "Ana", "away"))
	m.Update(tea.FocusMsg{})
	send(incoming("ana@s.whatsapp.net", "4", "Ana", "back"))
	if got, want := strings.Join(*shown, "\n"), "Family | Mom: dinner\nAna Kelmendi | away"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestQuietMessagesAndTheSettingStopNotifications(t *testing.T) {
	m, shown := notifyModel(t)
	msg := incoming("fam@g.us", "1", "Mom", "muted")
	msg.Alert = false
	_, cmd := m.Update(msg)
	run(cmd)
	m.exec("set nonotify")
	_, cmd = m.Update(incoming("fam@g.us", "2", "Mom", "off"))
	run(cmd)
	if len(*shown) != 0 {
		t.Fatalf("unexpected notifications: %q", *shown)
	}
	m.exec("set notify")
	_, cmd = m.Update(incoming("fam@g.us", "3", "Mom", "on"))
	run(cmd)
	if len(*shown) != 1 {
		t.Fatalf("notifications should be back on: %q", *shown)
	}
}

func TestNotifiesEvenIfAReloadShowedTheMessageFirst(t *testing.T) {
	m, shown := notifyModel(t)
	msg := incoming("fam@g.us", "1", "Mom", "raced")
	c := m.chat("fam@g.us")
	c.Msgs = append(c.Msgs, msg.M)
	_, cmd := m.Update(msg)
	run(cmd)
	if len(*shown) != 1 {
		t.Fatalf("got %q", *shown)
	}
}

func TestNotificationFailureIsReportedOnce(t *testing.T) {
	m, _ := notifyModel(t)
	m.notify = func(string, string) error { return errors.New("no service") }
	for i, id := range []string{"1", "2"} {
		_, cmd := m.Update(incoming("fam@g.us", id, "Mom", "hi"))
		for _, r := range run(cmd) {
			m.Update(r)
		}
		if shown := strings.Contains(m.status, "no service"); shown != (i == 0) {
			t.Fatalf("message %d: status %q", i+1, m.status)
		}
		m.status = ""
	}
}

package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
	"github.com/muesli/termenv"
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

func topLine(m *model) string { return strings.SplitN(ansi.Strip(m.View()), "\n", 2)[0] }

func TestNewMessageBlinksThenStaysLitUntilAKey(t *testing.T) {
	m, _ := notifyModel(t)
	press(m, "l") // Ana is open and focused
	m.Update(incoming("ana@s.whatsapp.net", "1", "Ana", "seen"))
	if strings.Contains(topLine(m), "new message") {
		t.Fatal("the chat being looked at should not blink")
	}
	m.Update(incoming("fam@g.us", "2", "Mom", "dinner"))
	for i := range blinkSteps {
		if got, want := strings.Contains(topLine(m), "new message"), i%2 == 0; got != want {
			t.Fatalf("step %d: lit %v, want %v: %q", i, got, want, topLine(m))
		}
		press(m, "k") // a key while it blinks must not hide it
		_, cmd := m.Update(blinkMsg{})
		if (cmd != nil) != (i < blinkSteps-1) {
			t.Fatalf("step %d: another step is coming: %v", i, cmd != nil)
		}
	}
	if !strings.Contains(topLine(m), "Family") {
		t.Fatalf("should stay lit: %q", topLine(m))
	}
	press(m, "k")
	if strings.Contains(topLine(m), "new message") {
		t.Fatal("a key should end it")
	}
}

func TestOpeningTheChatEndsTheBlinking(t *testing.T) {
	m, _ := notifyModel(t)
	m.Update(incoming("fam@g.us", "1", "Mom", "dinner"))
	m.openChat("fam@g.us")
	if strings.Contains(topLine(m), "new message") {
		t.Fatal("still lit after the chat was opened")
	}
	if m.blink("ana@s.whatsapp.net") != nil {
		t.Fatal("a second timer was started while one is on its way")
	}
}

func TestReadingOnThePhoneEndsTheBlinking(t *testing.T) {
	m, _ := notifyModel(t)
	m.Update(incoming("fam@g.us", "1", "Mom", "dinner"))
	m.Update(whatsapp.ReadElsewhereMsg{Chat: "fam@g.us"})
	if strings.Contains(topLine(m), "new message") {
		t.Fatal("still lit after the chat was read on the phone")
	}
}

func TestReadingOrTurningItOffEndsTheBlinking(t *testing.T) {
	for _, cmd := range []string{"read", "set nonotify"} {
		m, _ := notifyModel(t)
		m.Update(incoming("fam@g.us", "1", "Mom", "dinner"))
		m.exec(cmd)
		if strings.Contains(topLine(m), "new message") {
			t.Errorf("still lit after :%s", cmd)
		}
	}
}

func TestClosingTheHelpOverTheChatEndsTheBlinking(t *testing.T) {
	m, _ := notifyModel(t)
	press(m, "l") // Ana is open and focused
	press(m, "?")
	m.Update(incoming("ana@s.whatsapp.net", "1", "Ana", "hi"))
	if !m.lit("ana@s.whatsapp.net") {
		t.Fatal("a message behind the help should blink")
	}
	press(m, "?")
	if m.lit("ana@s.whatsapp.net") {
		t.Fatal("still lit with the message on screen")
	}
}

func TestBlinksAgainAfterTheTimerEnded(t *testing.T) {
	m, _ := notifyModel(t)
	m.Update(incoming("fam@g.us", "1", "Mom", "dinner"))
	m.openChat("fam@g.us")
	if _, cmd := m.Update(blinkMsg{}); cmd != nil {
		t.Fatal("the timer goes on with nothing to blink")
	}
	if m.blink("ana@s.whatsapp.net") == nil {
		t.Fatal("no timer for the next message")
	}
}

func TestTheChatRowBlinks(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor) // tests have no colours otherwise
	defer lipgloss.SetColorProfile(old)
	m, _ := notifyModel(t)
	m.Update(incoming("fam@g.us", "1", "Mom", "dinner"))
	row := func() string {
		for _, l := range m.listLines(listW, 10, true) {
			if strings.Contains(ansi.Strip(l), "Family") {
				return l
			}
		}
		t.Fatal("Family isn't in the list")
		return ""
	}
	lit := row()
	m.Update(blinkMsg{})
	dark := row()
	m.Update(blinkMsg{})
	if lit == dark || row() != lit || ansi.Strip(lit) != ansi.Strip(dark) {
		t.Fatalf("the row should change colours only, and back:\n%q\n%q\n%q", lit, dark, row())
	}
}

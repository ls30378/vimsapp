package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// logOf draws the open chat and returns its lines without the spacing.
func logOf(m *model) []string {
	var out []string
	for _, l := range m.logLines(70, 40) {
		if l = strings.Join(strings.Fields(ansi.Strip(l)), " "); l != "" {
			out = append(out, l)
		}
	}
	return out[1:] // without the "older messages" line
}

func TestNamesShowOncePerRun(t *testing.T) {
	m := testModel(t)
	at := time.Date(2026, 12, 18, 23, 50, 0, 0, time.Local)
	msg := func(who string, mine bool, mins int, text string) store.Msg {
		return store.Msg{Chat: "fam@g.us", ID: text, Sender: who, SenderName: who, FromMe: mine, TS: at.Add(time.Duration(mins) * time.Minute), Text: text}
	}
	m.openJID = "fam@g.us"
	m.chats[1].Msgs = []store.Msg{
		msg("Mom", false, 0, "a"), msg("Mom", false, 5, "b"), msg("Dad", false, 6, "c"), msg("me", true, 7, "d"), msg("me", true, 8, "e"),
		msg("me", true, 11, "next day"), msg("me", true, 17, "after a pause"),
	}
	want := []string{
		"23:50 Mom │ a", "23:55 │ b", "23:56 Dad │ c", "23:57 you │ d", "23:58 │ e",
		"00:01 you │ next day", "00:07 you │ after a pause",
	}
	got := slices.DeleteFunc(logOf(m), func(l string) bool { return strings.HasPrefix(l, "─") })
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestNewMessagesLine(t *testing.T) {
	m := testModel(t)
	fam := m.chats[1]
	base := fam.Msgs[0]
	for _, id := range []string{"one", "two", "three"} {
		n := base
		n.ID, n.Text = id, id
		fam.Msgs = append(fam.Msgs, n)
	}
	fam.Unread = 2
	after := func() string { // the message under the line, or nothing
		lines := logOf(m)
		for i, l := range lines {
			if strings.Contains(l, "new messages") {
				return lines[i+1]
			}
		}
		return ""
	}
	press(m, "j", "l")
	if m.openJID != fam.JID || after() != "10:50 Mom │ two" {
		t.Fatalf("the line should be above the first unread message, with its sender: %q", after())
	}
	m.Update(whatsapp.NewMsg{M: store.Msg{Chat: fam.JID, ID: "four", SenderName: "Mom", TS: base.TS, Text: "four"}})
	press(m, "h", "l")
	if after() != "10:50 Mom │ two" {
		t.Fatal("the line should stay while the chat is open")
	}
	press(m, "K", "J")
	if got := after(); m.openJID != fam.JID || got != "" {
		t.Fatalf("the line should be gone on the next visit, got %q", got)
	}
}

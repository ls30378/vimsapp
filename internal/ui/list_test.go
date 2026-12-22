package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
)

func TestPreviewLine(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.Local)
	msg := store.Msg{SenderName: "Mom", Text: "Dinner\nat 8 tonight?", TS: now.Add(-time.Hour)}
	mine, old, older, long := msg, msg, msg, msg
	mine.FromMe = true
	old.TS = now.AddDate(0, 0, -4)
	older.TS = now.AddDate(-1, 0, 0) // same day of the year
	long.Text = strings.Repeat("漢字", 20)
	for _, c := range []struct {
		msg   store.Msg
		group bool
		want  string
	}{
		{msg, false, "    Dinner at 8 tonight?     14:00 "},
		{msg, true, "    Mom: Dinner at 8 tonigh… 14:00 "},
		{mine, false, "    you: Dinner at 8 tonigh… 14:00 "},
		{old, false, "    Dinner at 8 tonight?    18 Dec "},
		{older, false, "    Dinner at 8 tonight? 22 Dec 25 "},
		{long, false, "    漢字漢字漢字漢字漢字漢…  14:00 "},
	} {
		got := previewLine(&store.Chat{Group: c.group, Msgs: []store.Msg{c.msg}}, 35, now)
		if got != c.want || ansi.StringWidthWc(got) != 35 {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
	for w := range 30 {
		if got := ansi.StringWidthWc(previewLine(&store.Chat{Msgs: []store.Msg{long}}, w, now)); got != w {
			t.Errorf("width %d came out %d", w, got)
		}
	}
}

func TestPreviewIsASettingAndKeepsTheSelectionOnScreen(t *testing.T) {
	m := testModel(t)
	if strings.Contains(screen(m), "Mom: Dinner") {
		t.Fatal("off by default")
	}
	m.exec("set preview")
	if !m.cfg.Preview || !strings.Contains(screen(m), "Mom: Dinner") {
		t.Fatalf("no preview:\n%s", screen(m))
	}
	for i := range 30 {
		m.chats = append(m.chats, &store.Chat{JID: fmt.Sprint(i), Name: fmt.Sprintf("Chat <%d>", i)})
	}
	for h := 4; h <= 23; h++ {
		m.Update(tea.WindowSizeMsg{Width: 130, Height: h})
		for i, c := range m.chats {
			m.selJID = c.JID
			lines := m.listLines(listW, m.logHeight(), true)
			if len(lines) != m.logHeight() || !strings.Contains(ansi.Strip(strings.Join(lines, "\n")), c.Name) {
				t.Fatalf("height %d: chat %d is not on screen", h, i)
			}
		}
	}
	m.exec("set nopreview")
	if m.cfg.Preview {
		t.Fatal("still on")
	}
}

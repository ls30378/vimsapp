package ui

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"
)

func TestBubbles(t *testing.T) {
	m := testModel(t)
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	msg := func(who string, mine bool, text string) store.Msg {
		return store.Msg{ID: text, Sender: who, SenderName: who, FromMe: mine, TS: at, Text: text}
	}
	mine := msg("me", true, "hi")
	mine.Status = store.Read
	m.chats[1].Msgs = []store.Msg{msg("Mom", false, "Dinner?"), msg("Mom", false, "123456789012345678901234567"), mine, msg("Dad", false, "a\nlonger one")}
	m.openJID = fam
	m.exec("set bubbles")
	var got []string
	for _, l := range m.logLines(40, 20) {
		got = append(got, strings.TrimRight(ansi.Strip(l), " "))
	}
	want := []string{ // 40 wide: up to 28 cells of text
		" Mom",
		"  Dinner?  10:00",
		"",
		"  123456789012345678901234567",
		"                        10:00",
		"",
		"                      hi  10:00 ✓✓",
		"",
		" Dad",
		"  a",
		"  longer one  10:00",
	}
	want[6] = strings.Repeat(" ", 40-1-1-len("hi  10:00 ")-2) + "hi  10:00 ✓✓"
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	m.openJID = ana // no names in a direct chat: the side says who
	if s := strings.Join(m.logLines(60, 30), "\n"); strings.Contains(ansi.Strip(s), "Ana") {
		t.Fatal(ansi.Strip(s))
	}
	m.exec("set nobubbles")
	if m.cfg.Bubbles || !strings.Contains(screen(m), "Ana │") {
		t.Fatalf("the log should be back:\n%s", screen(m))
	}
}

func TestBubblesFitAnyWidth(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	m.cfg.Bubbles, m.focusOn = true, "chat"
	for i, s := range []string{strings.Repeat("漢字😂", 40), strings.Repeat("word ", 50), "a\n\nb\n", "\u094d\u0915\u1100\u1161 odd"} {
		for _, mine := range []bool{true, false} {
			m.chats[0].Msgs = append(m.chats[0].Msgs, store.Msg{ID: s, FromMe: mine, Status: store.Status(i), SenderName: text.CleanLine(s), TS: time.Now(), Text: s})
		}
	}
	for _, group := range []bool{true, false} {
		m.chats[0].Group = group
		for w := 8; w <= 130; w += 3 {
			m.Update(tea.WindowSizeMsg{Width: w, Height: 60})
			for i, l := range strings.Split(screen(m), "\n") {
				if got := ansi.StringWidthWc(l); got != w {
					t.Fatalf("width %d line %d is %d wide: %q", w, i, got, l)
				}
			}
		}
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + screen(m))
	}
}

// Both looks must show all of a message: a row too wide would be cut, and its end lost.
func TestWrappingLosesNoText(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	letters := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '│' {
				return -1
			}
			return r
		}, ansi.Strip(s))
	}
	for _, s := range []string{
		"I looked at the flights and the cheapest one is on Friday - shall I book it?",
		"see you at 8 - ok", "https://example.com/a-long-path/with-many-hyphens-in-it/and-more?x=1-2-3 - look", "漢字-漢字 - 漢字漢字漢字漢字漢字-漢字",
	} {
		msg := store.Msg{Text: s, FromMe: true}
		for w := 35; w <= 130; w++ {
			for look, lines := range map[string][]string{"bubble": m.bubble(msg, false, w), "log": m.logMsg(msg, true, w)} {
				for _, l := range lines {
					if got := ansi.StringWidthWc(l); got > w {
						t.Fatalf("%s at %d: %d wide: %q", look, w, got, ansi.Strip(l))
					}
				}
				if got := letters(strings.Join(lines, "")); !strings.Contains(got, letters(s)) {
					t.Fatalf("%s at %d: text lost: %q", look, w, got)
				}
			}
		}
	}
}

package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// reloadBackend answers a reload with the chats it holds.
type reloadBackend struct {
	fakeBackend
	chats []*store.Chat
}

func (b reloadBackend) LoadChats() ([]*store.Chat, error) { return b.chats, nil }

const readW, readH = 60, 12

func readingMsg(i int) store.Msg {
	return store.Msg{Chat: ana, ID: fmt.Sprint("r", i), SenderName: "Ana", TS: time.Date(2026, 12, 18, 9, i, 0, 0, time.Local), Text: fmt.Sprintf("message %d.", i)}
}

// readingModel has Ana's chat open with n messages, at the bottom.
func readingModel(t *testing.T, bubbles bool, n int) *model {
	t.Helper()
	m := testModel(t)
	m.cfg.Bubbles = bubbles
	c := m.chat(ana)
	c.Msgs, c.Unread = nil, 0
	for i := range n {
		c.Msgs = append(c.Msgs, readingMsg(i))
	}
	press(m, "l")
	draw(m)
	return m
}

// draw draws the messages, as the program does after every update.
func draw(m *model) []string {
	out := m.logLines(readW, readH)
	for i := range out {
		out[i] = strings.TrimRight(ansi.Strip(out[i]), " ")
	}
	return out
}

func scrollUp(m *model, lines int) []string {
	for range lines {
		press(m, "k")
		draw(m)
	}
	return draw(m)
}

// wantTop fails unless the rows from the top of the view are still the ones of before.
func wantTop(t *testing.T, what string, before, after []string, rows int) {
	t.Helper()
	for i := range rows {
		if before[i] != after[i] {
			t.Fatalf("%s: row %d moved\nbefore:\n%s\nafter:\n%s", what, i, strings.Join(before, "\n"), strings.Join(after, "\n"))
		}
	}
}

func bothLooks(t *testing.T, test func(t *testing.T, bubbles bool)) {
	for _, bubbles := range []bool{false, true} {
		t.Run(fmt.Sprint("bubbles=", bubbles), func(t *testing.T) { test(t, bubbles) })
	}
}

func TestNewMessagesLeaveTheTextInPlace(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := readingModel(t, bubbles, 40)
		before := scrollUp(m, 10)
		long := readingMsg(41)
		long.Text = strings.Repeat("a longer message ", 8) + "\nand one more line"
		mine := readingMsg(42)
		mine.FromMe, mine.SenderName, mine.Status = true, "", store.Sent
		for _, step := range []struct {
			what string
			msg  tea.Msg
		}{
			{"one line", whatsapp.NewMsg{M: readingMsg(40)}},
			{"several lines", whatsapp.NewMsg{M: long}},
			{"my own send", whatsapp.SentMsg{Chat: ana, M: mine}},
		} {
			scroll, maxScroll := m.scroll, m.maxScroll
			m.Update(step.msg)
			after := draw(m)
			wantTop(t, step.what, before, after, readH-1)
			grown := m.scroll - scroll
			if grown <= 0 || m.maxScroll-maxScroll != grown { // the scrollbar's thumb goes by both
				t.Fatalf("%s: newer %d→%d, most %d→%d", step.what, scroll, m.scroll, maxScroll, m.maxScroll)
			}
			if want := fmt.Sprintf("%d lines newer below", m.scroll); !strings.Contains(after[readH-1], want) {
				t.Fatalf("%s: want %q, got %q", step.what, want, after[readH-1])
			}
		}
	})
}

func TestTheTypingRowLeavesTheTextInPlace(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		for _, up := range []int{1, 2, 10} {
			m := readingModel(t, bubbles, 40)
			before := scrollUp(m, up)
			for range 2 {
				m.Update(whatsapp.TypingMsg{Chat: ana, On: true})
				wantTop(t, fmt.Sprint("typing, up ", up), before, draw(m), readH-2)
				m.Update(whatsapp.TypingMsg{Chat: ana})
				wantTop(t, fmt.Sprint("typing gone, up ", up), before, draw(m), readH-1)
				if m.scroll == 0 {
					t.Fatal("the view must not start following")
				}
			}
		}
	})
}

func TestScrollingUpWhileSomeoneTypes(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := readingModel(t, bubbles, 40)
		m.Update(whatsapp.TypingMsg{Chat: ana, On: true})
		before := scrollUp(m, 1) // one line above the bottom, with the typing row
		m.Update(whatsapp.TypingMsg{Chat: ana})
		gone := draw(m)
		wantTop(t, "typing gone", before, gone, readH-2)
		if m.scroll != 1 || !strings.Contains(gone[readH-1], "1 lines newer below") {
			t.Fatalf("scroll %d:\n%s", m.scroll, strings.Join(gone, "\n"))
		}
		up := scrollUp(m, 1)
		wantTop(t, "k moves one line", gone[:readH-2], up[1:], readH-2)
		press(m, "G")
		m.Update(whatsapp.TypingMsg{Chat: ana, On: true})
		draw(m)
		scrollUp(m, 1)
		m.Update(whatsapp.TypingMsg{Chat: ana})
		draw(m)
		press(m, "j")
		if draw(m); m.scroll != 0 {
			t.Fatalf("j should reach the bottom, scroll %d", m.scroll)
		}
		m.Update(whatsapp.TypingMsg{Chat: ana, On: true})
		draw(m)
		scrollUp(m, 1)
		m.Update(whatsapp.NewMsg{M: readingMsg(40)}) // ends the typing
		after := draw(m)
		if m.scroll == 0 || strings.Contains(strings.Join(after, "\n"), "message 40.") {
			t.Fatalf("the new message must stay below, scroll %d:\n%s", m.scroll, strings.Join(after, "\n"))
		}
	})
}

func TestAChatThatJustFitsStaysInPlace(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		for n := 2; n <= 14; n++ {
			m := readingModel(t, bubbles, n)
			m.Update(whatsapp.TypingMsg{Chat: ana, On: true})
			draw(m)
			before := scrollUp(m, 1)
			if m.scroll == 0 {
				continue // all of it fits
			}
			m.Update(whatsapp.TypingMsg{Chat: ana})
			wantTop(t, fmt.Sprint(n, " messages"), before, draw(m), readH-2)
		}
	})
}

func TestReloadAndOlderMessagesLeaveTheTextInPlace(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := readingModel(t, bubbles, 40)
		before := scrollUp(m, 10)
		old := m.chat(ana)
		fresh := *old
		fresh.Msgs = append(append([]store.Msg{}, old.Msgs...), readingMsg(40), readingMsg(41))
		m.wa = reloadBackend{chats: []*store.Chat{&fresh}}
		m.Update(whatsapp.ReloadMsg{})
		wantTop(t, "reload", before, draw(m), readH-1)

		if _, err := m.st.SaveMsgs(fresh.Msgs); err != nil {
			t.Fatal(err)
		}
		press(m, "g", "g")
		top := draw(m)
		var older []store.Msg
		for i := range 30 {
			msg := readingMsg(i)
			msg.ID, msg.Text, msg.TS = fmt.Sprint("old", i), "older", msg.TS.Add(-time.Hour)
			older = append(older, msg)
		}
		n, err := m.st.SaveMsgs(older)
		if err != nil {
			t.Fatal(err)
		}
		m.histAsk[ana] = time.Now()
		draw(m)
		m.Update(whatsapp.HistoryMsg{Got: map[string]int{ana: n}})
		after := draw(m)
		// what is above the first message is now older messages; no message has moved a row
		for i, row := range top[:readH-1] {
			if at := strings.Index(row, "message "); at >= 0 && strings.HasSuffix(strings.Fields(row[at:])[1], ".") {
				if want := "message " + strings.Fields(row[at:])[1]; !strings.Contains(after[i], want) {
					t.Fatalf("row %d moved:\n%s\n---\n%s", i, strings.Join(top, "\n"), strings.Join(after, "\n"))
				}
			}
		}
		if m.atTop || !strings.Contains(strings.Join(after, "\n"), "older") {
			t.Fatalf("the older messages should be above:\n%s", strings.Join(after, "\n"))
		}
	})
}

func TestAReloadKeepsTheOldestLoadedMessages(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := readingModel(t, bubbles, 40)
		press(m, "g", "g")
		before := draw(m)
		old := m.chat(ana)
		all := append(append([]store.Msg{}, old.Msgs...), readingMsg(40), readingMsg(41))
		if _, err := m.st.SaveMsgs(all); err != nil {
			t.Fatal(err)
		}
		fresh := *old
		fresh.Msgs = all[2:] // the reload's window is full: the two oldest are no longer in it
		m.wa = reloadBackend{chats: []*store.Chat{&fresh}}
		m.Update(whatsapp.ReloadMsg{})
		wantTop(t, "reload", before, draw(m), readH-1)
		if n := len(m.chat(ana).Msgs); n != 42 {
			t.Fatalf("%d messages loaded, want 42", n)
		}
	})
}

func TestAForgottenMessageKeepsTheDistanceFromTheBottom(t *testing.T) {
	m := readingModel(t, false, 40)
	scrollUp(m, 10)
	scroll := m.scroll
	c := m.chat(ana)
	c.Msgs = c.Msgs[35:]
	draw(m)
	if m.scroll > scroll || m.scroll != m.maxScroll && m.scroll != scroll {
		t.Fatalf("scroll %d, was %d, most %d", m.scroll, scroll, m.maxScroll)
	}
	c.Msgs = []store.Msg{readingMsg(100), readingMsg(101)}
	for i := range 30 {
		c.Msgs = append(c.Msgs, readingMsg(102+i))
	}
	scroll = m.scroll
	if draw(m); m.scroll != scroll {
		t.Fatalf("scroll %d, want %d", m.scroll, scroll)
	}
}

func TestAtTheBottomTheViewFollows(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := readingModel(t, bubbles, 40)
		shows := func(what, text string) {
			t.Helper()
			if s := strings.Join(draw(m), "\n"); m.scroll != 0 || !strings.Contains(s, text) {
				t.Fatalf("%s: scroll %d, want %q:\n%s", what, m.scroll, text, s)
			}
		}
		m.Update(whatsapp.NewMsg{M: readingMsg(40)})
		shows("new message", "message 40.")

		scrollUp(m, 10)
		press(m, "i", "h", "i", "enter")
		shows("sending a text", "message 40.")
		press(m, "esc")

		scrollUp(m, 10)
		path := filepath.Join(t.TempDir(), "a.txt")
		if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := attach.Check(path)
		if err != nil {
			t.Fatal(err)
		}
		m.files = []attach.File{f}
		press(m, "i", "enter")
		shows("sending a file", "message 40.")
		press(m, "esc")

		scrollUp(m, 10)
		press(m, "G")
		shows("G", "message 40.")
		m.Update(whatsapp.NewMsg{M: readingMsg(41)})
		shows("after G", "message 41.")

		// G forgets the row even when the log isn't drawn before scrolling up again
		scrollUp(m, 1)
		press(m, "G", "k")
		if s := strings.Join(draw(m), "\n"); m.scroll != 1 || !strings.Contains(s, "message 40.") || strings.Contains(s, "message 41.") {
			t.Fatalf("scroll %d:\n%s", m.scroll, s)
		}
	})
}

func TestScrollKeysMoveAsBefore(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := readingModel(t, bubbles, 40)
		half := m.logHeight() / 2
		at := 0
		for _, step := range []struct {
			key  tea.KeyMsg
			move int
		}{
			{tea.KeyMsg{Type: tea.KeyCtrlU}, half},
			{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")}, 1},
			{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}, -1},
			{tea.KeyMsg{Type: tea.KeyCtrlU}, half},
			{tea.KeyMsg{Type: tea.KeyCtrlD}, -half},
		} {
			m.Update(step.key)
			at += step.move
			if draw(m); m.scroll != at {
				t.Fatalf("%v: scroll %d, want %d", step.key, m.scroll, at)
			}
		}
		press(m, "g", "g")
		if s := strings.Join(draw(m), "\n"); !m.atTop || !strings.Contains(s, "message 0.") {
			t.Fatalf("gg:\n%s", s)
		}
	})
}

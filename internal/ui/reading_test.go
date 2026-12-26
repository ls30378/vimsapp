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

// unreadModel has the chat list in front at 100x24, and unread new messages in Ana's chat after
// old read ones. Nothing is open yet.
func unreadModel(t *testing.T, bubbles bool, old, unread int) *model {
	t.Helper()
	m := testModel(t)
	m.cfg.Bubbles = bubbles
	c := m.chat(ana)
	c.Msgs, c.Unread = nil, unread
	for i := range old + unread {
		c.Msgs = append(c.Msgs, shortMsg(i))
	}
	m.openJID, m.selJID, m.focusOn = "", ana, "list"
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.View()
	return m
}

// shortMsg fits a row of the log at 100 wide, beside both side columns.
func shortMsg(i int) store.Msg {
	msg := readingMsg(i)
	msg.Text = fmt.Sprintf("m%d.", i)
	return msg
}

// area draws the screen, as the program does after every update, and returns the rows of the
// message area.
func area(m *model) []string {
	rows := strings.Split(m.View(), "\n")[1 : 1+m.logHeight()]
	left := listW + 1
	for i, row := range rows { // between the chat list's edge and the messages' own
		rows[i] = strings.TrimRight(ansi.Strip(ansi.Cut(row, left, m.w-infoW-1)), " ")
	}
	return rows
}

// open presses the keys and draws what they lead to.
func open(m *model, keys ...string) {
	press(m, keys...)
	m.View()
}

// wantAtLine fails unless the "new messages" line is at the top, then the message with text.
func wantAtLine(t *testing.T, m *model, text string) {
	t.Helper()
	rows := area(m)
	under := strings.Join(rows[1:min(4, len(rows))], "\n") // a bubble in a group has a name first
	if !strings.Contains(rows[0], "new messages") || !strings.Contains(under, text) {
		t.Fatalf("want the line and %q at the top:\n%s", text, strings.Join(rows, "\n"))
	}
	if want := fmt.Sprintf("%d lines newer below", m.scroll); m.scroll == 0 || !strings.Contains(rows[len(rows)-1], want) {
		t.Fatalf("scroll %d, bottom row %q", m.scroll, rows[len(rows)-1])
	}
}

// wantAtBottom fails unless the view follows and shows text.
func wantAtBottom(t *testing.T, m *model, text string) {
	t.Helper()
	if s := strings.Join(area(m), "\n"); m.scroll != 0 || !strings.Contains(s, text) {
		t.Fatalf("scroll %d, want %q at the bottom:\n%s", m.scroll, text, s)
	}
}

func TestAChatOpensAtTheFirstUnreadMessage(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		for _, way := range []struct {
			name string
			open func(m *model)
		}{
			{"l", func(m *model) { open(m, "l") }},
			{"enter", func(m *model) { open(m, "enter") }},
			{"J", func(m *model) { open(m, "J") }},
			{"K", func(m *model) { m.openJID = "fam@g.us"; open(m, "K") }},
			{":3", func(m *model) { open(m, ":", fmt.Sprint(m.indexOf(ana)+1), "enter") }},
			{":b", func(m *model) { open(m, ":", "b", " ", "A", "n", "a", "enter") }},
		} {
			t.Run(way.name, func(t *testing.T) {
				m, r := unreadModel(t, bubbles, 20, 40), &receipts{}
				m.wa = r
				way.open(m)
				wantAtLine(t, m, "m20.")
				if len(r.ids) != 40 || m.chat(ana).Unread != 0 {
					t.Fatalf("read %d, unread %d", len(r.ids), m.chat(ana).Unread)
				}
				before := area(m)
				m.Update(whatsapp.NewMsg{M: shortMsg(60)})
				wantTop(t, "new message", before, area(m), len(before)-1)
				press(m, "G")
				wantAtBottom(t, m, "m60.")
				m.Update(whatsapp.NewMsg{M: shortMsg(61)})
				wantAtBottom(t, m, "m61.")
			})
		}
	})
}

func TestUnreadMessagesThatFitLeaveTheChatAtTheBottom(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		for _, unread := range []int{0, 1, 3} {
			m := unreadModel(t, bubbles, 40, unread)
			open(m, "l")
			wantAtBottom(t, m, fmt.Sprintf("m%d.", 39+unread))
		}
		// the edge: it starts at the line as soon as the line and what is below don't fit
		moved := false
		for unread := 1; unread <= 30; unread++ {
			m := unreadModel(t, bubbles, 40, unread)
			open(m, "l")
			rows := area(m)
			if m.scroll == 0 {
				if moved || !strings.Contains(strings.Join(rows, "\n"), "new messages") {
					t.Fatalf("%d unread:\n%s", unread, strings.Join(rows, "\n"))
				}
				continue
			}
			moved = true
			wantAtLine(t, m, "m40.")
		}
		if !moved {
			t.Fatal("30 messages can't fit")
		}
	})
}

func TestATallUnreadMessageShowsFromItsBeginning(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := unreadModel(t, bubbles, 10, 1)
		m.chat(ana).Msgs[10].Text = "beginning" + strings.Repeat("\nmore", 40)
		open(m, "l")
		wantAtLine(t, m, "beginning")
	})
}

func TestAMessageInTheOpenChatDoesNotMoveToTheLine(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := unreadModel(t, bubbles, 40, 1)
		open(m, "l")
		long := readingMsg(41)
		long.Text = strings.Repeat("long\n", 40) + "end1"
		m.Update(whatsapp.NewMsg{M: long})
		wantAtBottom(t, m, "end1")
		// read once the help is closed, which isn't opening the chat
		press(m, "?")
		long.ID, long.Text = "later", long.Text+"\nend2"
		m.Update(whatsapp.NewMsg{M: long})
		press(m, "?")
		if m.chat(ana).Unread != 0 || m.newFrom != "later" {
			t.Fatalf("unread %d, new from %q", m.chat(ana).Unread, m.newFrom)
		}
		wantAtBottom(t, m, "end2")
		// nor does opening it again with nothing new
		open(m, "h", "l")
		wantAtBottom(t, m, "end2")
	})
}

func TestOpeningTheOpenChatAgainStartsAtTheNewLine(t *testing.T) {
	bothLooks(t, func(t *testing.T, bubbles bool) {
		m := unreadModel(t, bubbles, 40, 0)
		open(m, "l")
		open(m, "h") // the chat stays open, but what arrives now isn't read
		for i := range 30 {
			m.Update(whatsapp.NewMsg{M: shortMsg(40 + i)})
		}
		open(m, "l")
		wantAtLine(t, m, "m40.")
	})
}

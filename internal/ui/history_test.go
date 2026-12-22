package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

func TestScrollingPastTheTopAsksForOlderMessages(t *testing.T) {
	m := testModel(t)
	press(m, "l") // open Ana, focus the messages
	_ = m.View()
	press(m, "g", "g")
	_ = m.View()
	if !strings.Contains(screen(m), "k here loads older messages") {
		t.Fatal("the top of the chat should say how to load more")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	if cmd == nil {
		t.Fatal("k at the top should send a request")
	}
	if _, ok := m.histAsk["ana@s.whatsapp.net"]; !ok || !strings.Contains(screen(m), "loading older messages") {
		t.Fatal("the request should be shown as pending")
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")}); cmd != nil {
		t.Fatal("a second k while waiting must not ask again")
	}
}

func TestOlderMessagesFromThePhoneAppearAndSurviveAReload(t *testing.T) {
	m := testModel(t)
	chat := "ana@s.whatsapp.net"
	c := m.chat(chat)
	// what the cache holds now, then 60 older messages arriving from the phone
	if _, err := m.st.SaveMsgs(c.Msgs); err != nil {
		t.Fatal(err)
	}
	var older []store.Msg
	base := c.Msgs[0].TS.Add(-time.Hour)
	for i := 0; i < 60; i++ {
		older = append(older, store.Msg{Chat: chat, ID: fmt.Sprintf("old%d", i), SenderName: "Ana", TS: base.Add(time.Duration(i) * time.Second), Text: "old"})
	}
	n, err := m.st.SaveMsgs(older)
	if err != nil || n != 60 {
		t.Fatalf("saved %d err %v", n, err)
	}
	before := len(c.Msgs)
	m.histAsk[chat] = time.Now()
	m.Update(whatsapp.HistoryMsg{Got: map[string]int{chat: n}})
	if len(c.Msgs) != before+60 || c.Msgs[0].ID != "old0" || m.status != "loaded 60 older messages" {
		t.Fatalf("msgs %d first %s status %q", len(c.Msgs), c.Msgs[0].ID, m.status)
	}
	if m.limits[chat] != before+60 {
		t.Fatalf("limit %d", m.limits[chat])
	}
}

func TestNoOlderMessagesIsReported(t *testing.T) {
	m := testModel(t)
	m.histAsk[m.openJID] = time.Now()
	m.Update(whatsapp.HistoryMsg{Got: map[string]int{m.openJID: 0}, Empty: map[string]bool{m.openJID: true}})
	if !strings.Contains(m.status, "start of the chat") {
		t.Fatalf("status %q", m.status)
	}
}

func TestHistoryCommand(t *testing.T) {
	m := testModel(t)
	press(m, ":", "h", "i", "s", "t", "o", "r", "y")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal(":history should send a request")
	}
}

func TestStartOfChatStopsAsking(t *testing.T) {
	m := testModel(t)
	press(m, "l")
	m.histAsk[m.openJID] = time.Now()
	m.Update(whatsapp.HistoryMsg{Got: map[string]int{m.openJID: 0}, Empty: map[string]bool{m.openJID: true}})
	press(m, "g", "g")
	if !strings.Contains(screen(m), "-- start of the chat --") {
		t.Fatal("the top should say the chat starts here")
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")}); cmd != nil {
		t.Fatal("no more requests once the start is reached")
	}
}

func TestFailedRequestCanBeRetriedAtOnce(t *testing.T) {
	m := testModel(t)
	m.histAsk[m.openJID] = time.Now()
	m.Update(whatsapp.HistoryFailMsg{Chat: m.openJID, Err: errorString("not connected")})
	if _, ok := m.histAsk[m.openJID]; ok {
		t.Fatal("a failed request must not block a retry")
	}
	press(m, "l")
	if cmd := m.loadOlder(); cmd == nil {
		t.Fatal("retry should send")
	}
}

func TestCtrlUInTheNarrowListDoesNotAsk(t *testing.T) {
	m := testModel(t)
	press(m, "l", "g", "g")
	_ = m.View() // at the top of the chat
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 22})
	press(m, "h")
	_ = m.View() // only the list is drawn now
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlU}); cmd != nil {
		t.Fatal("Ctrl-u must not ask for a chat that isn't shown")
	}
}

func TestFailedSaveOrNothingNewIsNotTheStart(t *testing.T) {
	m := testModel(t)
	chat := m.openJID
	if _, err := m.st.SaveMsgs(m.chat(chat).Msgs); err != nil {
		t.Fatal(err)
	}
	m.histAsk[chat] = time.Now()
	m.Update(whatsapp.HistoryMsg{Got: map[string]int{chat: 0}, Err: map[string]error{chat: errorString("disk full")}})
	m.histAsk[chat] = time.Now()
	m.Update(whatsapp.HistoryMsg{Got: map[string]int{chat: 0}}) // a batch with nothing readable
	if m.histDone[chat] {
		t.Fatal("only an empty reply marks the start of a chat")
	}
	press(m, "l")
	if m.loadOlder() == nil {
		t.Fatal("loading older messages must still work")
	}
}

func TestOneFailedChatDoesNotDropTheOthers(t *testing.T) {
	m := testModel(t)
	ana, fam := "ana@s.whatsapp.net", "fam@g.us"
	for _, c := range m.chats {
		if _, err := m.st.SaveMsgs(c.Msgs); err != nil {
			t.Fatal(err)
		}
	}
	m.openJID = fam           // the chat that succeeds is open, so it writes a status the error must win over
	for i := 0; i < 20; i++ { // map order is random: repeat
		m.histAsk[ana], m.histAsk[fam] = time.Now(), time.Now()
		m.Update(whatsapp.HistoryMsg{Got: map[string]int{ana: 0, fam: 5}, Err: map[string]error{ana: errorString("disk full")}})
		if strings.Contains(m.status, "loaded") {
			t.Fatalf("the error was hidden: %q", m.status)
		}
	}
	if _, waiting := m.histAsk[ana]; waiting || m.histDone[ana] {
		t.Fatal("the failed chat should be free to retry and not marked as started")
	}
	if m.limits[fam] == 0 || !strings.Contains(m.status, "could not save") {
		t.Fatalf("other chat limit %d, status %q", m.limits[fam], m.status)
	}
}

func TestTheTopLineShowsWhenScrolledUp(t *testing.T) {
	t.Parallel()
	const older, loading, start = "k here loads older messages", "loading older messages", "-- start of the chat --"
	for _, bubbles := range []bool{false, true} {
		for _, n := range []int{1, 5, 6, 7, 8, 9, 12, 13, 14, 15, 16, 17, 18, 40} { // around where the chat stops fitting, and far from it
			m := testModel(t)
			m.cfg.Bubbles = bubbles
			c := m.chat(ana)
			c.Msgs = nil
			for i := range n {
				c.Msgs = append(c.Msgs, store.Msg{Chat: ana, ID: fmt.Sprint(i), SenderName: "Ana", TS: time.Date(2026, 12, 18, 9, i, 0, 0, time.Local), Text: fmt.Sprintf("message %d.", i)})
			}
			press(m, "l")
			_ = m.View()
			check := func(what, want string) {
				t.Helper()
				if s := screen(m); !strings.Contains(s, want) || !strings.Contains(s, "message 0.") {
					t.Fatalf("%d messages, bubbles %v, %s: %q isn't on the screen:\n%s", n, bubbles, what, want, s)
				}
			}
			press(m, "g", "g")
			check("gg", older)
			m.typing[ana] = time.Now().Add(time.Hour)
			press(m, "g", "g")
			check("while Ana types", older)
			delete(m.typing, ana)
			press(m, "G")
			_ = m.View()
			for range 200 { // one line at a time, until it asks the phone
				press(m, "k")
				if s := screen(m); strings.Contains(s, loading) {
					break
				}
			}
			check("k", loading)
			delete(m.histAsk, ana)
			m.histDone[ana] = true
			check("the start", start)
			press(m, "G")
			if s := screen(m); !strings.Contains(s, fmt.Sprintf("message %d.", n-1)) || strings.Contains(s, "newer below") {
				t.Fatalf("G should show the newest message:\n%s", s)
			}
		}
	}
}

func TestScrollingInTinyWindows(t *testing.T) {
	m := testModel(t)
	press(m, "l")
	m.typing[ana] = time.Now().Add(time.Hour)
	for h := 1; h <= 14; h++ {
		m.Update(tea.WindowSizeMsg{Width: 60, Height: h})
		press(m, "g", "g")
		_ = m.View()
		press(m, "k", "j", "G")
		_ = m.View()
	}
}

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// chatsBackend loads the chats it is given, in place of the cache.
type chatsBackend struct {
	outgoing
	chats []*store.Chat
}

func (b *chatsBackend) LoadChats() ([]*store.Chat, error) { return b.chats, nil }

// startModel is vimsapp just after its start, with the chats of testModel.
func startModel(t *testing.T) (*model, *chatsBackend) {
	t.Helper()
	m := testModel(t)
	b := &chatsBackend{chats: m.chats}
	m.wa, m.chats, m.openJID, m.selJID = b, nil, "", ""
	m.Update(whatsapp.ReloadMsg{})
	return m, b
}

func TestNoChatIsOpenAtTheStart(t *testing.T) {
	m, _ := startModel(t)
	if m.openJID != "" || m.selJID != ana || m.focusOn != "list" || m.chat(ana).Unread != 2 {
		t.Fatalf("open %q, selected %q, focus %s, unread %d", m.openJID, m.selJID, m.focusOn, m.chat(ana).Unread)
	}
	s := screen(m)
	if !strings.Contains(s, "no chat open · j/k and Enter open one") || strings.Contains(s, "Morning!") || strings.Contains(s, "Message to") {
		t.Fatalf("no chat should show:\n%s", s)
	}
	m.Update(whatsapp.NewMsg{M: store.Msg{Chat: fam, ID: "new", SenderName: "Mom", TS: time.Now(), Text: "hello"}})
	m.Update(whatsapp.NewMsg{M: store.Msg{Chat: "new@s.whatsapp.net", ID: "n", SenderName: "Ben", TS: time.Now(), Text: "hi"}})
	m.Update(whatsapp.ReloadMsg{})
	if m.openJID != "" || m.selJID != ana {
		t.Fatalf("a message or a sync must not open a chat: open %q, selected %q", m.openJID, m.selJID)
	}
	press(m, "enter")
	if m.openJID != ana || m.chat(ana).Unread != 0 || !strings.Contains(screen(m), "Morning!") {
		t.Fatalf("Enter should open the selected chat, open %q", m.openJID)
	}
}

func TestTheFirstMessageEverOpensNothing(t *testing.T) {
	m, b := startModel(t)
	b.chats, m.chats, m.selJID = nil, nil, ""
	if !strings.Contains(screen(m), "no chats yet") {
		t.Fatalf("screen\n%s", screen(m))
	}
	press(m, "i", "J", "K", "l", "k")
	if m.mode != "NORMAL" {
		t.Fatal("there is nobody to write to")
	}
	m.Update(whatsapp.NewMsg{M: store.Msg{Chat: ana, ID: "1", SenderName: "Ana", TS: time.Now(), Text: "hi"}})
	if m.openJID != "" || m.selJID != ana || m.chat(ana).Unread != 1 {
		t.Fatalf("open %q, selected %q, unread %d", m.openJID, m.selJID, m.chat(ana).Unread)
	}
}

func TestKeysWithoutAnOpenChat(t *testing.T) {
	for _, c := range []struct {
		keys, open, mode, status string
	}{
		{"J", ana, "NORMAL", ""},
		{"K", fam, "NORMAL", ""},
		{"j l", fam, "NORMAL", ""},
		{"i", ana, "INSERT", ""},                     // the selected chat, as before
		{"tab i", "", "NORMAL", "open a chat first"}, // nothing says which chat that would be
		{"tab enter", "", "NORMAL", ""},
		{"tab enter enter", ana, "NORMAL", ""},
		{"tab k k g g G", "", "NORMAL", ""},
		{": h i s t o r y enter", "", "NORMAL", "open a chat first"},
		{": 2 enter", fam, "NORMAL", ""},
	} {
		m, _ := startModel(t)
		for _, k := range strings.Fields(c.keys) {
			if k == "tab" {
				m.Update(tea.KeyMsg{Type: tea.KeyTab})
			} else {
				press(m, k)
			}
			_ = m.View()
		}
		if m.openJID != c.open || m.mode != c.mode || m.status != c.status {
			t.Errorf("%s: open %q, mode %s, status %q", c.keys, m.openJID, m.mode, m.status)
		}
	}
}

func TestAHiddenListAtTheStart(t *testing.T) {
	m, _ := startModel(t)
	m.cfg.ShowList, m.focusOn = false, "chat"
	if !strings.Contains(screen(m), "no chat open · h shows your chats") {
		t.Fatalf("screen\n%s", screen(m))
	}
	press(m, "enter") // shows the list first
	if m.openJID != "" || m.chat(ana).Unread != 2 || !strings.Contains(screen(m), "Ana Kelmendi") {
		t.Fatalf("open %q, screen\n%s", m.openJID, screen(m))
	}
	for _, w := range []int{20, 45, 60, 100} {
		for _, h := range []int{4, 8, 22} {
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			if n := len(strings.Split(m.View(), "\n")); n != h {
				t.Errorf("%dx%d: %d lines", w, h, n)
			}
		}
	}
}

func TestAnOpenChatThatIsGoneIsClosed(t *testing.T) {
	m, b := startModel(t)
	press(m, "i")
	typeText(m, "for Ana")
	all := b.chats
	b.chats = []*store.Chat{m.chat(fam)}
	m.Update(whatsapp.ReloadMsg{})
	if m.openJID != "" || m.mode != "NORMAL" || m.focusOn != "list" || m.status != "the chat you had open is gone" || m.selJID != fam || len(m.draft) != 0 {
		t.Fatalf("open %q, mode %s, focus %s, selected %q, draft %q", m.openJID, m.mode, m.focusOn, m.selJID, string(m.draft))
	}
	b.chats = all
	m.Update(whatsapp.ReloadMsg{})
	press(m, "g", "g", "l")
	if m.openJID != ana || string(m.draft) != "for Ana" {
		t.Fatalf("open %q, draft %q", m.openJID, string(m.draft))
	}
}

func TestANarrowWindowNeverOpensAChatUnseen(t *testing.T) {
	m, _ := startModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 14})
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if s := screen(m); !strings.Contains(s, "h shows your chats") || !strings.Contains(s, "h chats") || strings.Contains(s, "i write") {
		t.Fatalf("the hints should name keys that work here:\n%s", s)
	}
	press(m, "l")
	if s := screen(m); m.openJID != "" || m.chat(ana).Unread != 2 || !strings.Contains(s, "Ana Kelmendi") {
		t.Fatalf("open %q, screen\n%s", m.openJID, s)
	}
	press(m, "l")
	if m.openJID != ana {
		t.Fatalf("open %q", m.openJID)
	}
}

func TestAFileNeedsAnOpenChat(t *testing.T) {
	m, _ := startModel(t)
	p := filepath.Join(t.TempDir(), "a.pdf")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(p), Paste: true})
	if len(m.files) != 0 || m.openJID != "" || !strings.Contains(m.status, "open a chat first") {
		t.Fatalf("files %d, open %q, status %q", len(m.files), m.openJID, m.status)
	}
}

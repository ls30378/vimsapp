package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/theme"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

func testModel(t *testing.T) *model {
	t.Helper()
	cfg := &theme.Config{Theme: "whatsapp", ShowList: true, ShowInfo: true, Notify: true, Path: filepath.Join(t.TempDir(), "config.json")}
	themes, order, err := cfg.LoadThemes()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := newModel(fakeBackend{}, st, cfg, themes, order, false)
	now := time.Date(2026, 12, 18, 11, 0, 0, 0, time.Local)
	mk := func(chat, who string, mine bool, mins int, text string) store.Msg {
		return store.Msg{Chat: chat, ID: chat + text, SenderName: who, FromMe: mine, TS: now.Add(time.Duration(mins) * time.Minute), Text: text}
	}
	m.chats = []*store.Chat{
		{JID: "ana@s.whatsapp.net", Name: "Ana Kelmendi", Unread: 2, Last: now.Add(41 * time.Minute), Msgs: []store.Msg{
			mk("ana@s.whatsapp.net", "Ana", false, -1500, "Yesterday's message"),
			mk("ana@s.whatsapp.net", "Ana", false, 0, "Morning! Are we still on for lunch?"),
			mk("ana@s.whatsapp.net", "", true, 1, "Yes, 13:00 at the usual place"),
			mk("ana@s.whatsapp.net", "Ana", false, 40, "Running 10 min late, sorry. This one is a deliberately long message so that it has to wrap onto a second line in the log column"),
		}},
		{JID: "fam@g.us", Name: "Family", Group: true, Members: []string{"Mom", "Dad", "You"}, Last: now, Msgs: []store.Msg{
			mk("fam@g.us", "Mom", false, -10, "Dinner at 8 tonight?"),
		}},
	}
	m.openJID, m.selJID = m.chats[0].JID, m.chats[0].JID
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 22})
	return m
}

func press(m *model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		m.Update(msg)
	}
}

func screen(m *model) string { return ansi.Strip(m.View()) }

func TestLayoutFitsWindow(t *testing.T) {
	m := testModel(t)
	lines := strings.Split(screen(m), "\n")
	if len(lines) != 22 {
		t.Fatalf("got %d lines, want 22", len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidthWc(l); w != 130 {
			t.Errorf("line %d is %d wide: %q", i, w, l)
		}
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + screen(m))
	}
}

func TestToggleListAndInfo(t *testing.T) {
	m := testModel(t)
	press(m, " ", "e")
	if m.cfg.ShowList || strings.Contains(screen(m), "  2 Family") {
		t.Fatal("chat list should be hidden")
	}
	press(m, " ", "i")
	if m.cfg.ShowInfo {
		t.Fatal("info panel should be hidden")
	}
	press(m, "h")
	if !m.cfg.ShowList || m.focusOn != "list" {
		t.Fatal("h should show and focus the chat list")
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + screen(m))
	}
}

func TestThemePickerPreviewAndCancel(t *testing.T) {
	m := testModel(t)
	press(m, " ", "t", "j")
	if m.mode != "THEME" || m.cfg.Theme != "tokyonight" {
		t.Fatalf("mode %s theme %s", m.mode, m.cfg.Theme)
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + screen(m))
	}
	press(m, "esc")
	if m.cfg.Theme != "whatsapp" {
		t.Fatal("Esc should restore the previous theme")
	}
	press(m, ":", "c", "o", "l", "o", " ", "n", "o", "r", "d", "enter")
	if m.cfg.Theme != "nord" {
		t.Fatalf(":colo nord gave %s", m.cfg.Theme)
	}
	saved, _ := os.ReadFile(m.cfg.Path)
	if !strings.Contains(string(saved), `"theme": "nord"`) {
		t.Fatalf("theme not saved: %s", saved)
	}
}

func TestNavigationAndDraft(t *testing.T) {
	m := testModel(t)
	press(m, "j", "l")
	if m.openJID != "fam@g.us" || m.focusOn != "chat" {
		t.Fatalf("open %s focus %s", m.openJID, m.focusOn)
	}
	press(m, "K")
	if m.openJID != "ana@s.whatsapp.net" {
		t.Fatal("K should go to the previous chat")
	}
	press(m, "i", "h", "i", " ", "j")
	if string(m.draft) != "hi j" || m.mode != "INSERT" {
		t.Fatalf("draft %q mode %s", string(m.draft), m.mode)
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + screen(m))
	}
}

func TestScrollWithTrickyTextKeepsFrameSize(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	c := m.chats[0]
	tricky := []string{
		"tab\there", "windows\r\nline", "family \U0001F468\u200d\U0001F469\u200d\U0001F467 emoji",
		"heart \u2764\ufe0f and thumbs \U0001F44D\U0001F3FD", "rtl \u202eevil\u202c text",
		"escape \x1b]0;pwned\x07 \x1b[31mred", "flag \U0001F1E6\U0001F1F1 and lone \U0001F1FD", "peace \u270c\U0001F3FB thumbs \U0001F44D\U0001F3FD england \U0001F3F4\U000E0067\U000E0062\U000E007F", strings.Repeat("\U0001F602", 80),
	}
	for i, txt := range tricky {
		c.Msgs = append(c.Msgs, store.Msg{Chat: c.JID, ID: "x" + string(rune('a'+i)), SenderName: text.CleanLine("Zoë \U0001F525"), TS: c.Last, Text: text.Clean(txt)})
	}
	for _, w := range []int{60, 100, 130} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 22})
		press(m, "l") // focus the chat so k scrolls
		for step := 0; step < 40; step++ {
			raw := m.View()
			if strings.Contains(raw, "pwned") && strings.Contains(raw, "\x1b]0;") {
				t.Fatal("escape sequence from a message reached the terminal")
			}
			lines := strings.Split(ansi.Strip(raw), "\n")
			if len(lines) != 22 {
				t.Fatalf("width %d step %d: %d lines", w, step, len(lines))
			}
			for i, l := range lines {
				// both ways of measuring must agree, or some terminal will draw the line wider than we think
				// measured three ways, including one character at a time as Alacritty draws it
				if wc, gr, tw := ansi.StringWidthWc(l), ansi.StringWidth(l), termWidth(l); wc != w || gr != w || tw != w {
					t.Fatalf("width %d step %d line %d: wc %d, grapheme %d, per-char %d: %q", w, step, i, wc, gr, tw, l)
				}
			}
			press(m, "k")
		}
		press(m, "G")
	}
}

// termWidth adds up each character's width separately, the way terminals without
// grapheme-cluster support (Alacritty, xterm) advance the cursor.
func termWidth(s string) int {
	n := 0
	for _, r := range s {
		n += ansi.StringWidthWc(string(r))
	}
	return n
}

func TestFailedSendKeepsTheText(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	m.Update(whatsapp.SentMsg{Chat: m.openJID, Text: "see you at 8", Err: errors.New("websocket not connected")})
	if string(m.draft) != "see you at 8" || m.mode != "NORMAL" {
		t.Fatalf("draft %q mode %s", string(m.draft), m.mode)
	}
	if !strings.Contains(screen(m), "send failed") {
		t.Fatal("the error should be visible")
	}
}

func TestPasteKeepsLineBreaks(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("line one\r\nline two\rline three"), Paste: true})
	if string(m.draft) != "line one\nline two\nline three" {
		t.Fatalf("draft %q", string(m.draft))
	}
}

func TestTinyTerminalDoesNotPanic(t *testing.T) {
	m := testModel(t)
	m.typing["ana@s.whatsapp.net"] = time.Now().Add(time.Minute)
	m.scroll = 3
	for h := 1; h <= 5; h++ {
		m.Update(tea.WindowSizeMsg{Width: 20, Height: h})
		_ = m.View()
	}
}

func TestUnreadSurvivesReloadOnlyUntilRead(t *testing.T) {
	m := testModel(t)
	if err := m.st.AddUnread("fam@g.us"); err != nil {
		t.Fatal(err)
	}
	m.chats[1].Unread = 1
	m.openChat("fam@g.us")
	if n, err := m.st.Unread("fam@g.us"); err != nil || n != 0 {
		t.Fatalf("stored unread %d err %v", n, err)
	}
}

func TestReadingOnThePhoneLowersTheCountInTheList(t *testing.T) {
	m := testModel(t)
	fam := m.chat("fam@g.us")
	for _, c := range []struct{ shown, left, want int }{{3, 0, 0}, {3, 1, 1}, {0, 2, 0}} { // the last: read here meanwhile
		fam.Unread = c.shown
		m.Update(whatsapp.ReadElsewhereMsg{Chat: "fam@g.us", Unread: c.left})
		if fam.Unread != c.want {
			t.Fatalf("%d shown, %d left: %d", c.shown, c.left, fam.Unread)
		}
	}
	m.Update(whatsapp.ReadElsewhereMsg{Chat: "nobody", Unread: 0})
}

func TestFailedSendAfterSwitchingChatsStaysWithItsChat(t *testing.T) {
	m := testModel(t)
	press(m, "j", "l") // now in Family
	m.Update(whatsapp.SentMsg{Chat: "ana@s.whatsapp.net", Text: "for Ana only", Err: errors.New("timeout")})
	if len(m.draft) != 0 {
		t.Fatalf("text landed in the wrong chat: %q", string(m.draft))
	}
	press(m, "K") // back to Ana
	if string(m.draft) != "for Ana only" {
		t.Fatalf("Ana's draft %q", string(m.draft))
	}
}

func TestFailedSendNeverOverwritesADraft(t *testing.T) {
	m := testModel(t)
	// a draft typed for Ana, parked when switching to Family
	press(m, "i", "h", "e", "y", "esc", "J")
	if m.openJID != "fam@g.us" {
		t.Fatalf("open %s", m.openJID)
	}
	m.Update(whatsapp.SentMsg{Chat: "ana@s.whatsapp.net", Text: "earlier", Err: errors.New("timeout")})
	// a failure for the open chat while a new draft is being typed
	press(m, "i", "o", "k")
	m.Update(whatsapp.SentMsg{Chat: "fam@g.us", Text: "dinner?", Err: errors.New("timeout")})
	if string(m.draft) != "dinner? ok" || m.mode != "INSERT" {
		t.Fatalf("family draft %q mode %s", string(m.draft), m.mode)
	}
	press(m, "esc", "K")
	if string(m.draft) != "hey earlier" {
		t.Fatalf("ana draft %q", string(m.draft))
	}
	press(m, "J")
	if string(m.draft) != "dinner? ok" {
		t.Fatalf("family draft after round trip %q", string(m.draft))
	}
}

// fakeBackend stands in for WhatsApp: commands do nothing, which is enough to see that
// the UI asked for them.
type fakeBackend struct{}

func noop() tea.Msg { return nil }

func (fakeBackend) LoadChats() ([]*store.Chat, error)        { return nil, nil }
func (fakeBackend) ChatName(context.Context, string) string  { return "" }
func (fakeBackend) Send(string, string) tea.Cmd              { return noop }
func (fakeBackend) SendFile(string, string, string) tea.Cmd  { return noop }
func (fakeBackend) MarkRead(string, []store.Msg) tea.Cmd     { return noop }
func (fakeBackend) Members(string) tea.Cmd                   { return noop }
func (fakeBackend) RequestHistory(string, store.Msg) tea.Cmd { return noop }

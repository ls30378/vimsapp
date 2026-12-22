package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

const ana, fam = "ana@s.whatsapp.net", "fam@g.us"

// outgoing records what the UI asks to send.
type outgoing struct {
	fakeBackend
	calls []string
}

func (o *outgoing) Send(chat, text string) tea.Cmd {
	o.calls = append(o.calls, chat+" text "+text)
	return noop
}

func (o *outgoing) SendFile(chat, path, caption string) tea.Cmd {
	o.calls = append(o.calls, strings.TrimSpace(chat+" "+filepath.Base(path)+" "+caption))
	return noop
}

func filesModel(t *testing.T) (*model, *outgoing, func(name string)) {
	m, out, dir := testModel(t), &outgoing{}, t.TempDir()
	m.wa = out
	return m, out, func(name string) {
		p := filepath.Join(dir, name)
		data := "plain text"
		if strings.HasSuffix(name, ".mp3") {
			data = "ID3 audio"
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(p + " "), Paste: true})
	}
}

func names(m *model) string {
	var out []string
	for _, f := range m.files {
		out = append(out, f.Name)
	}
	return strings.Join(out, ",")
}

func sent(chat, id string) whatsapp.FileSentMsg {
	return whatsapp.FileSentMsg{Chat: chat, M: store.Msg{Chat: chat, ID: id, FromMe: true, TS: time.Now(), Text: "[document] " + id}}
}

func want(t *testing.T, out *outgoing, calls ...string) {
	t.Helper()
	if !slices.Equal(out.calls, calls) {
		t.Fatalf("sent %q, want %q", out.calls, calls)
	}
}

func TestDroppedFilesWaitForEnterAndGoInOrder(t *testing.T) {
	m, out, drop := filesModel(t)
	drop("q quit :q.pdf") // in NORMAL, over the chat list: must not run as keys
	drop("b.pdf")
	typeText(m, "look")
	want(t, out)
	if m.mode != "INSERT" || names(m) != "q quit :q.pdf,b.pdf" || !strings.Contains(screen(m), "b.pdf 10 B") {
		t.Fatalf("mode %s files %q\n%s", m.mode, names(m), screen(m))
	}
	press(m, "enter")
	want(t, out, ana+" q quit :q.pdf look")
	if len(m.files) != 0 || len(m.draft) != 0 {
		t.Fatal("the input should be empty again")
	}
	m.Update(sent(ana, "1"))
	want(t, out, ana+" q quit :q.pdf look", ana+" b.pdf")
	m.Update(sent(ana, "2"))
	if len(out.calls) != 2 || m.status != "" || !strings.Contains(screen(m), "[document] 2") {
		t.Fatalf("calls %q status %q", out.calls, m.status)
	}
}

func TestADropGoesToTheOpenChatNotTheSelectedOne(t *testing.T) {
	m, out, drop := filesModel(t)
	press(m, "j") // selects Family; Ana is still open and named on the box
	drop("a.pdf")
	press(m, "enter")
	want(t, out, ana+" a.pdf")
}

func TestFilesStayWithTheirChat(t *testing.T) {
	m, out, drop := filesModel(t)
	press(m, "l")
	drop("a.pdf")
	press(m, "esc", "J")
	if m.openJID != fam || len(m.files) != 0 {
		t.Fatalf("open %s files %q", m.openJID, names(m))
	}
	press(m, "i", "enter")
	want(t, out)
	press(m, "esc", "K")
	if names(m) != "a.pdf" {
		t.Fatal("the file should be back with its chat")
	}
	press(m, "i", "enter", "esc", "J") // switch away while it uploads
	drop("b.pdf")
	press(m, "enter")
	m.Update(sent(ana, "1"))
	want(t, out, ana+" a.pdf", fam+" b.pdf")
}

func TestOnlyUnsentFilesComeBack(t *testing.T) {
	m, out, drop := filesModel(t)
	for _, n := range []string{"a.pdf", "b.pdf", "c.pdf"} {
		drop(n)
	}
	typeText(m, "caption")
	press(m, "enter")
	m.Update(sent(ana, "1"))
	typeText(m, "typed since")
	drop("d.pdf")
	m.Update(whatsapp.FileSentMsg{Chat: ana, Err: errorString("timeout")})
	if names(m) != "b.pdf,c.pdf,d.pdf" || string(m.draft) != "typed since" || m.mode != "INSERT" || len(m.outbox) != 0 {
		t.Fatalf("files %q draft %q mode %s", names(m), string(m.draft), m.mode)
	}
	if !strings.Contains(screen(m), "send failed: timeout") {
		t.Fatalf("the reason should show:\n%s", screen(m))
	}
	want(t, out, ana+" a.pdf caption", ana+" b.pdf")
}

func TestAFailureElsewhereStaysThereAndOthersGoOn(t *testing.T) {
	m, out, drop := filesModel(t)
	drop("a.pdf")
	typeText(m, "for ana")
	press(m, "enter", "esc", "J")
	drop("b.pdf")
	press(m, "enter")
	m.Update(whatsapp.FileSentMsg{Chat: ana, Err: errorString("timeout")})
	want(t, out, ana+" a.pdf for ana", fam+" b.pdf")
	if len(m.files) != 0 || len(m.draft) != 0 || !strings.Contains(m.status, "Ana Kelmendi") {
		t.Fatalf("files %q draft %q status %q", names(m), string(m.draft), m.status)
	}
	m.Update(sent(fam, "1"))
	m.Update(whatsapp.SentMsg{M: store.Msg{Chat: fam, ID: "2", FromMe: true}})
	if !strings.Contains(m.status, "Ana Kelmendi failed") {
		t.Fatalf("a later success must not hide the failure: %q", m.status)
	}
	press(m, "esc", "K")
	if names(m) != "a.pdf" || string(m.draft) != "for ana" {
		t.Fatalf("files %q draft %q", names(m), string(m.draft))
	}
}

func TestTextWithAnAudioFileIsSentOnItsOwn(t *testing.T) {
	m, out, drop := filesModel(t)
	drop("song.mp3")
	typeText(m, "listen")
	press(m, "enter")
	want(t, out, ana+" text listen", ana+" song.mp3")
}

func TestBackspaceRemovesTheLastFile(t *testing.T) {
	m, _, drop := filesModel(t)
	drop("a.pdf")
	drop("b.pdf")
	typeText(m, "x")
	key(m, tea.KeyBackspace)
	if names(m) != "a.pdf,b.pdf" {
		t.Fatal("text goes first")
	}
	key(m, tea.KeyBackspace)
	if names(m) != "a.pdf" {
		t.Fatalf("files %q", names(m))
	}
}

func TestRefusedAndOrdinaryPastes(t *testing.T) {
	m, _, drop := filesModel(t)
	press(m, "i")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/not/a/file"), Paste: true})
	if string(m.draft) != "/not/a/file" || len(m.files) != 0 {
		t.Fatalf("draft %q files %q", string(m.draft), names(m))
	}
	empty := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(empty), Paste: true})
	if len(m.files) != 0 || !strings.Contains(screen(m), "can't attach: empty.txt is empty") {
		t.Fatalf("status %q", m.status)
	}
	m.openJID = ""
	drop("a.pdf")
	if len(m.files) != 0 || !strings.Contains(m.status, "open a chat first") {
		t.Fatalf("status %q", m.status)
	}
}

func TestChipsFitAtAnySize(t *testing.T) {
	t.Parallel()
	m, _, drop := filesModel(t)
	for i := range 6 {
		drop(fmt.Sprintf("%d 漢字😂 a rather long file name.pdf", i))
	}
	typeText(m, strings.Repeat("long text ", 60))
	for _, mode := range []string{"INSERT", "NORMAL", "COMMAND"} {
		m.mode = mode
		for w := 20; w <= 130; w += 3 {
			for _, h := range []int{8, 12, 22} {
				m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				lines := strings.Split(screen(m), "\n")
				if len(lines) != h {
					t.Fatalf("%s %dx%d: %d lines", mode, w, h, len(lines))
				}
				for i, l := range lines {
					if got := ansi.StringWidthWc(l); got != w {
						t.Fatalf("%s %dx%d line %d is %d wide: %q", mode, w, h, i, got, l)
					}
				}
			}
		}
	}
}

func TestQuittingWaitsForFiles(t *testing.T) {
	m, _, drop := filesModel(t)
	drop("a.pdf")
	press(m, "enter", "esc")
	if m.exec("q") != nil || !strings.Contains(m.status, "still sending") {
		t.Fatalf("status %q", m.status)
	}
	if m.key(tea.KeyMsg{Type: tea.KeyCtrlC}) != nil {
		t.Fatal("Ctrl-c should wait too")
	}
	if m.exec("q!") == nil {
		t.Fatal(":q! should always quit")
	}
	m.Update(sent(ana, "1"))
	if m.exec("q") == nil || m.status != "" {
		t.Fatal("nothing left to wait for")
	}
}

func TestANarrowBoxStillCountsTheFiles(t *testing.T) {
	m, _, drop := filesModel(t)
	drop("a rather long file name.pdf")
	drop("b.pdf")
	for w := 30; w <= 40; w++ {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 22})
		if !strings.Contains(screen(m), "+1 more") {
			t.Fatalf("width %d:\n%s", w, screen(m))
		}
	}
}

func TestASmallTerminalSaysWhyAFileWasRefused(t *testing.T) {
	m, _, _ := filesModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 8})
	press(m, "i")
	m.status = "can't attach: x is empty"
	if !strings.Contains(screen(m), "x is empty") {
		t.Fatal(screen(m))
	}
}

func TestQuittingWaitsForTexts(t *testing.T) {
	waits := func(t *testing.T, m *model) {
		t.Helper()
		if m.exec("q") != nil || m.key(tea.KeyMsg{Type: tea.KeyCtrlC}) != nil || !strings.HasPrefix(m.status, "still sending") {
			t.Fatalf("it should wait, status %q", m.status)
		}
		if m.exec("q!") == nil {
			t.Fatal(":q! should always quit")
		}
	}
	ok := func(id string) whatsapp.SentMsg {
		return whatsapp.SentMsg{M: store.Msg{Chat: ana, ID: id, FromMe: true, TS: time.Now(), Text: id}}
	}

	t.Run("typed", func(t *testing.T) {
		m, _, _ := filesModel(t)
		for _, s := range []string{"one", "two"} {
			press(m, "i")
			typeText(m, s)
			press(m, "enter", "esc")
		}
		waits(t, m)
		m.Update(ok("one"))
		if m.status != "sending…" {
			t.Fatalf("one is still on its way, status %q", m.status)
		}
		waits(t, m)
		m.Update(ok("two"))
		if m.status != "" || m.exec("q") == nil {
			t.Fatalf("nothing left to wait for, status %q", m.status)
		}
	})
	t.Run("failed", func(t *testing.T) {
		m, _, _ := filesModel(t)
		press(m, "i")
		typeText(m, "one")
		press(m, "enter", "esc")
		waits(t, m)
		m.Update(whatsapp.SentMsg{Chat: ana, Text: "one", Err: errorString("timeout")})
		if string(m.draft) != "one" || !strings.Contains(m.status, "send failed: timeout") {
			t.Fatalf("draft %q, status %q", string(m.draft), m.status)
		}
		if m.exec("q") == nil {
			t.Fatal("nothing left to wait for")
		}
	})
	t.Run("next to a file without a caption", func(t *testing.T) {
		m, _, drop := filesModel(t)
		drop("a.mp3")
		typeText(m, "listen")
		press(m, "enter", "esc")
		m.Update(sent(ana, "1"))
		waits(t, m)
		m.Update(ok("listen"))
		if m.exec("q") == nil {
			t.Fatal("nothing left to wait for")
		}
	})
}

func TestNoAnswerIsNotAFailure(t *testing.T) {
	noAnswer := &whatsapp.MaybeSentError{Err: errorString("context deadline exceeded")}
	offline := errorString("websocket not connected")
	const mark = "May have arrived, check your phone"
	start := func(t *testing.T) (*model, func(string)) {
		m, _, drop := filesModel(t)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		return m, drop
	}
	shows := func(t *testing.T, m *model, want ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(screen(m), s) {
				t.Errorf("%q isn't on the screen:\n%s", s, screen(m))
			}
		}
		if strings.Contains(screen(m), "to retry") {
			t.Errorf("it shouldn't ask for a retry:\n%s", screen(m))
		}
	}
	text := func(chat, s string, err error) whatsapp.SentMsg {
		return whatsapp.SentMsg{Chat: chat, Text: s, Err: err}
	}

	t.Run("text", func(t *testing.T) {
		m, _ := start(t)
		m.Update(text(ana, "hello", noAnswer))
		shows(t, m, mark, "the text may have arrived: check your phone before resending")
		if string(m.draft) != "hello" {
			t.Errorf("draft %q", string(m.draft))
		}
		press(m, "i", "enter")
		if m.maybeSent[ana] || strings.Contains(screen(m), mark) {
			t.Error("it was sent again: nothing left to warn about")
		}
	})
	t.Run("then another one fails", func(t *testing.T) {
		m, _ := start(t)
		m.Update(text(ana, "one", noAnswer))
		m.Update(text(ana, "two", offline))
		shows(t, m, mark, "part of this may have arrived: check your phone before resending")
	})
	t.Run("in the other order", func(t *testing.T) {
		m, _ := start(t)
		m.Update(text(ana, "one", offline))
		m.Update(text(ana, "two", noAnswer))
		shows(t, m, mark, "check your phone before resending")
	})
	t.Run("another chat", func(t *testing.T) {
		m, _ := start(t)
		press(m, "J")
		m.Update(text(ana, "hello", noAnswer))
		if len(m.draft) != 0 || strings.Contains(screen(m), mark) {
			t.Errorf("this chat has nothing to do with it:\n%s", screen(m))
		}
		if !strings.HasPrefix(m.status, "to Ana Kelmendi: the text may have arrived, check your phone") {
			t.Errorf("status %q", m.status)
		}
		m.Update(text(fam, "dinner", offline)) // hides the status, but not the mark
		press(m, "K")
		if string(m.draft) != "hello" || !strings.Contains(screen(m), mark) {
			t.Errorf("draft %q, screen\n%s", string(m.draft), screen(m))
		}
		press(m, "J")
		if m.maybeSent[fam] || !m.maybeSent[ana] {
			t.Errorf("marks %v", m.maybeSent)
		}
	})
	t.Run("the first of two files", func(t *testing.T) {
		m, drop := start(t)
		drop("a.pdf")
		drop("b.pdf")
		press(m, "enter")
		m.Update(whatsapp.FileSentMsg{Chat: ana, Err: noAnswer})
		shows(t, m, mark, "the first file may have arrived: check your phone before resending")
		if names(m) != "a.pdf,b.pdf" || !strings.HasSuffix(m.status, "the others didn't go") {
			t.Errorf("files %q, status %q", names(m), m.status)
		}
	})
	t.Run("removed by hand", func(t *testing.T) {
		m, _ := start(t)
		m.Update(text(ana, "a", noAnswer))
		press(m, "i", "backspace")
		if m.maybeSent[ana] {
			t.Error("the text is gone, and what is typed next is new")
		}
	})
}

func TestSeveralFilesDroppedAtOnce(t *testing.T) {
	m, out, _ := filesModel(t)
	m.openChat(ana)
	dir := t.TempDir()
	var paths []string
	for _, n := range []string{"a.pdf", "empty.pdf", "my b.pdf"} {
		p := filepath.Join(dir, n)
		data := "text"
		if n == "empty.pdf" {
			data = ""
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, "'"+p+"'")
	}
	paste := func(s string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true}) }
	paste(strings.Join(paths, " "))
	if names(m) != "a.pdf,my b.pdf" || len(m.draft) != 0 || !strings.Contains(m.status, "empty.pdf is empty") {
		t.Fatalf("files %q, draft %q, status %q", names(m), string(m.draft), m.status)
	}
	typeText(m, "look")
	press(m, "enter")
	m.Update(sent(ana, "1"))
	want(t, out, ana+" a.pdf look", ana+" my b.pdf")

	press(m, "esc", "h") // in NORMAL, over the list, with a folder
	paste(paths[0] + " '" + dir + "' " + paths[2])
	if names(m) != "a.pdf,my b.pdf" || len(m.draft) != 0 || m.mode != "INSERT" || !strings.Contains(m.status, "is not a file") {
		t.Fatalf("files %q, draft %q, mode %s, status %q", names(m), string(m.draft), m.mode, m.status)
	}
	press(m, "backspace", "backspace")
	paste(paths[1] + " " + paths[1])
	if len(m.files) != 0 || len(m.draft) != 0 || !strings.Contains(m.status, "is empty") {
		t.Fatalf("all refused: files %q, draft %q, status %q", names(m), string(m.draft), m.status)
	}
	paste(paths[0] + " and " + paths[2])
	if len(m.files) != 0 || !strings.Contains(string(m.draft), " and ") {
		t.Fatalf("text stays text: files %q, draft %q", names(m), string(m.draft))
	}
}

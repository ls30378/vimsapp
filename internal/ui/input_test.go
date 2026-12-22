package ui

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

func TestInputBoxFitsInEveryMode(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{130, 22}, {60, 22}, {30, 12}, {29, 22}, {60, 11}} {
		for _, keys := range [][]string{{}, {"i"}, {"i", "hello"}, {"i", strings.Repeat("long 😂 ", 60)}, {":", "colo"}, {"/", "fam"}, {"i", "a\nb\n\nc\nd\ne"}} {
			m := testModel(t)
			m.chats[0].Name = "Ana " + strings.Repeat("Kelmendi ", 20)
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			press(m, keys...)
			lines := strings.Split(screen(m), "\n")
			if len(lines) != size[1] {
				t.Fatalf("%v %s: %d lines", size, m.mode, len(lines))
			}
			for i, l := range lines {
				if w := ansi.StringWidthWc(l); w != size[0] {
					t.Fatalf("%v %s line %d is %d wide: %q", size, m.mode, i, w, l)
				}
			}
			wantBox := size[0] >= 30 && size[1] >= 12
			if got := strings.HasPrefix(lines[len(lines)-1], "╰"); got != wantBox {
				t.Fatalf("%v: box %v, want %v", size, got, wantBox)
			}
		}
	}
}

// A wide character on the cut must not shift the borders, whichever way the widths fall.
func TestWideTextKeepsTheBordersStraight(t *testing.T) {
	t.Parallel()
	wide := strings.Repeat("😂", 100)
	for _, keys := range [][]string{{"i", wide}, {"i", wide, "esc"}, {":", wide}, {"/", wide}} {
		m := testModel(t)
		m.cfg.ShowInfo = false
		m.chats[0].Msgs[0].Text = strings.Repeat("漢字", 60)
		press(m, keys...)
		for w := 57; w <= 131; w++ {
			m.Update(tea.WindowSizeMsg{Width: w, Height: 22})
			for i, l := range strings.Split(screen(m), "\n") {
				if got := ansi.StringWidthWc(l); got != w {
					t.Fatalf("width %d %s line %d is %d wide: %q", w, m.mode, i, got, l)
				}
			}
		}
	}
}

func TestInputBoxSaysWhatIsTyped(t *testing.T) {
	m := testModel(t)
	for _, step := range []struct{ key, want string }{
		{"", "press i to write a message"}, {"i", "Message to Ana Kelmendi"}, {"hey", "› hey"},
		{"esc", "› hey"}, {":", "Command"}, {"esc", "Message to"}, {"/", "Search chats"},
	} {
		if step.key != "" {
			press(m, step.key)
		}
		lines := strings.Split(screen(m), "\n")
		box := strings.Join(lines[len(lines)-3:], "\n") // these all fit one row
		if !strings.Contains(box, step.want) {
			t.Fatalf("after %q want %q in:\n%s", step.key, step.want, box)
		}
		if os.Getenv("SHOW") != "" {
			t.Log("\n" + box)
		}
	}
}

func TestWrapDraft(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"", []string{""}},
		{"hello big world", []string{"hello ", "big ", "world"}},
		{"abcdefghij", []string{"abcdefgh", "ij"}},
		{"a\n\nb\n", []string{"a", "", "b", ""}},
		{"12345678 9", []string{"12345678", " 9"}},
		{"漢字漢字漢", []string{"漢字漢字", "漢"}},
		{" 漢漢漢a漢", []string{" ", "漢漢漢a", "漢"}},
	} {
		got := wrapDraft(c.in, 8)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
		for _, row := range got {
			if ansi.StringWidthWc(row) > 8 {
				t.Errorf("%q: row %q is too wide", c.in, row)
			}
		}
		if joined := strings.Join(got, ""); joined != strings.ReplaceAll(c.in, "\n", "") {
			t.Errorf("%q lost text: %q", c.in, joined)
		}
	}
}

func TestInputGrowsWithTheDraftAndSendsLineBreaks(t *testing.T) {
	m := testModel(t)
	sent := &sentText{}
	m.wa = sent
	press(m, "l", "i")
	base := m.logHeight()
	for lines := 2; lines <= 6; lines++ {
		m.Update(tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
		press(m, "row")
		if want := base - (min(lines, maxInputRows) - 1); m.logHeight() != want {
			t.Fatalf("%d lines: %d message rows, want %d", lines, m.logHeight(), want)
		}
		screenRows := strings.Split(screen(m), "\n")
		if len(screenRows) != m.h || !strings.Contains(screenRows[m.h-2], "row") {
			t.Fatalf("%d lines: the last row should show:\n%s", lines, screen(m))
		}
	}
	press(m, "enter")
	if sent.text != strings.TrimPrefix(strings.Repeat("\nrow", 5), "\n") || m.logHeight() != base {
		t.Fatalf("sent %q, %d message rows", sent.text, m.logHeight())
	}
}

func TestEmojiSuggestionsOpenOnANewLine(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, "hi")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	typeText(m, ":sm")
	if string(m.draft) != "hi\n:sm" || len(m.emoMatches) == 0 {
		t.Fatalf("draft %q, %d suggestions", string(m.draft), len(m.emoMatches))
	}
}

type sentText struct {
	fakeBackend
	text string
}

func (s *sentText) Send(_, text string) tea.Cmd { s.text = text; return noop }

func TestAFailedSendShowsNextToALongDraft(t *testing.T) {
	m := testModel(t)
	m.Update(whatsapp.SentMsg{Chat: m.openJID, Text: strings.Repeat("long text ", 60), Err: errorString("timeout")})
	if !strings.Contains(screen(m), "send failed: timeout") {
		t.Fatalf("the reason should be visible:\n%s", screen(m))
	}
}

func TestCtrlWGoesBackAcrossLines(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	m.draft = []rune("hello world\nfoo")
	for _, want := range []string{"hello world\n", "hello world", "hello ", ""} {
		key(m, tea.KeyCtrlW)
		if string(m.draft) != want {
			t.Fatalf("draft %q, want %q", string(m.draft), want)
		}
	}
}

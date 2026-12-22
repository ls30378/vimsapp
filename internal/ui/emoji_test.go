package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

func typeText(m *model, s string) {
	for _, r := range s {
		if r == ' ' {
			m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			continue
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func key(m *model, t tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: t})
	return cmd
}

func TestEmojiPickerOpensAndInsertsWithoutSending(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, "lunch :smi")
	if len(m.emoMatches) == 0 {
		t.Fatal("suggestions should open after :smi")
	}
	if !strings.Contains(screen(m), ":"+m.emoMatches[0].name+":") {
		t.Fatal("the emoji row should show the highlighted name")
	}
	key(m, tea.KeyTab)
	if m.emoSel != 1 {
		t.Fatalf("Tab should move to the next suggestion, sel %d", m.emoSel)
	}
	want := m.emoMatches[1].char
	if cmd := key(m, tea.KeyEnter); cmd != nil {
		t.Fatal("Enter on a suggestion must not send")
	}
	if string(m.draft) != "lunch "+want || m.mode != "INSERT" || len(m.emoMatches) != 0 {
		t.Fatalf("draft %q mode %s open %d", string(m.draft), m.mode, len(m.emoMatches))
	}
}

func TestEmojiFullCodeIsReplaced(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, "ok :thumbsup:")
	if string(m.draft) != "ok \U0001F44D" {
		t.Fatalf("draft %q", string(m.draft))
	}
}

func TestEmojiPickerIgnoresTimesAndLinks(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	for _, s := range []string{"at 12:30", " https://x", " a:bc", " :s"} {
		typeText(m, s)
		if len(m.emoMatches) != 0 {
			t.Fatalf("picker opened for %q", string(m.draft))
		}
	}
}

func TestEmojiEscClosesThenStaysClosedForThatWord(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, ":hea")
	key(m, tea.KeyEsc)
	if m.mode != "INSERT" || len(m.emoMatches) != 0 {
		t.Fatalf("Esc should only close the row: mode %s", m.mode)
	}
	typeText(m, "r")
	if len(m.emoMatches) != 0 {
		t.Fatal("a closed word should stay closed while typing on")
	}
	typeText(m, " :joy")
	if len(m.emoMatches) == 0 {
		t.Fatal("a new :word should open the row again")
	}
	key(m, tea.KeyEsc)
	key(m, tea.KeyEsc)
	if m.mode != "NORMAL" {
		t.Fatal("a second Esc goes back to NORMAL")
	}
}

func TestEmojiRanking(t *testing.T) {
	got := matchEmoji("joy")
	if len(got) == 0 || got[0].char != "\U0001F602" {
		t.Fatalf("joy first: %+v", got)
	}
	if len(matchEmoji("zzzz")) != 0 {
		t.Fatal("no match expected")
	}
}

// Every offered emoji must measure the same however it's measured, or the screen breaks.
func TestEveryPickableEmojiHasOneWidth(t *testing.T) {
	if len(emojis()) < 500 {
		t.Fatalf("only %d emoji", len(emojis()))
	}
	for _, e := range emojis() {
		wc, gr, per := ansi.StringWidthWc(e.shown), ansi.StringWidth(e.shown), termWidth(e.shown)
		if wc != gr || wc != per || text.Clean(e.char) != e.shown {
			t.Fatalf(":%s: %q widths wc=%d grapheme=%d per-char=%d", e.name, e.shown, wc, gr, per)
		}
	}
}

func TestEmojiBarFitsAtAnyWidth(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	press(m, "i")
	typeText(m, ":sm")
	for _, w := range []int{30, 60, 95, 130} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 22})
		for i := 0; i < len(m.emoMatches); i++ {
			lines := strings.Split(screen(m), "\n")
			if len(lines) != 22 {
				t.Fatalf("width %d: %d lines", w, len(lines))
			}
			for n, l := range lines {
				if wc, per := ansi.StringWidthWc(l), termWidth(l); wc != w || per != w {
					t.Fatalf("width %d sel %d line %d: wc %d per-char %d", w, m.emoSel, n, wc, per)
				}
			}
			key(m, tea.KeyTab)
		}
	}
}

func TestEmojiSuggestionsHaveNoDuplicates(t *testing.T) {
	for _, q := range []string{"thu", "hea", "smi", "han"} {
		seen := map[string]bool{}
		for _, e := range matchEmoji(q) {
			if seen[e.shown] {
				t.Fatalf("%q shows %q twice", q, e.shown)
			}
			seen[e.shown] = true
		}
	}
}

func TestFailedSendWhilePickingKeepsTheText(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, "see :smil")
	m.Update(whatsapp.SentMsg{Chat: m.openJID, Text: "failed text", Err: errorString("timeout")})
	key(m, tea.KeyEnter)
	if !strings.HasPrefix(string(m.draft), "failed text see ") {
		t.Fatalf("draft %q", string(m.draft))
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

func TestEmojiSelectionResetsWhenTheWordChanges(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, ":sm")
	key(m, tea.KeyTab)
	key(m, tea.KeyTab)
	typeText(m, "i")
	if m.emoSel != 0 {
		t.Fatalf("selection %d after typing on", m.emoSel)
	}
}

func TestEmojiBarShowsEmojiFirstWhenNarrow(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, ":smi")
	for _, w := range []int{20, 40, 50, 60} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 22})
		bar := ansi.Strip(m.emojiBar())
		if !strings.Contains(bar, m.emoMatches[0].shown) {
			t.Fatalf("width %d: highlighted emoji missing: %q", w, bar)
		}
		if w >= 50 && strings.Count(bar, " ") < 6 {
			t.Fatalf("width %d: too few emoji: %q", w, bar)
		}
	}
}

func TestNarrowTerminalShowsTheListAlone(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 22})
	m.focusOn = "list"
	if !strings.Contains(screen(m), "Family") {
		t.Fatal("the chat list should fill a narrow terminal")
	}
	press(m, "j", "l")
	if m.openJID != "fam@g.us" || strings.Contains(screen(m), "Ana Kelmendi   ") {
		t.Fatal("opening a chat should switch to the messages")
	}
	press(m, "h")
	if !strings.Contains(screen(m), "Ana Kelmendi") {
		t.Fatal("h should bring the list back")
	}
}

func TestHelpShowsInTheNarrowListView(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 45, Height: 30})
	m.focusOn = "list"
	press(m, "?")
	if !strings.Contains(screen(m), "Keys · press ? to close") {
		t.Fatal("help should show in a narrow terminal")
	}
}

func TestFailedSendInNormalLeavesNoPicker(t *testing.T) {
	m := testModel(t)
	m.Update(whatsapp.SentMsg{Chat: m.openJID, Text: "see you :ok", Err: errorString("timeout")})
	press(m, "i")
	if len(m.emoMatches) != 0 {
		t.Fatal("no picker should be waiting to grab the retry Enter")
	}
}

func TestBackspaceRemovesAWholeEmoji(t *testing.T) {
	m := testModel(t)
	press(m, "i")
	typeText(m, "a :heart:")
	if string(m.draft) != "a \u2764\ufe0f" {
		t.Fatalf("draft %q", string(m.draft))
	}
	key(m, tea.KeyBackspace)
	if string(m.draft) != "a " {
		t.Fatalf("after backspace %q", string(m.draft))
	}
}

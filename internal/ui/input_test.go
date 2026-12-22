package ui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestInputBoxFitsInEveryMode(t *testing.T) {
	for _, size := range [][2]int{{130, 22}, {60, 22}, {30, 12}, {29, 22}, {60, 11}} {
		for _, keys := range [][]string{{}, {"i"}, {"i", "hello"}, {"i", strings.Repeat("long 😂 ", 60)}, {":", "colo"}, {"/", "fam"}} {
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
	wide := strings.Repeat("😂", 100)
	for w := 57; w <= 131; w++ {
		for _, keys := range [][]string{{"i", wide}, {"i", wide, "esc"}, {":", wide}, {"/", wide}} {
			m := testModel(t)
			m.cfg.ShowInfo = false
			m.chats[0].Msgs[0].Text = strings.Repeat("漢字", 60)
			m.Update(tea.WindowSizeMsg{Width: w, Height: 22})
			press(m, keys...)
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
		box := strings.Join(lines[len(lines)-3:], "\n")
		if !strings.Contains(box, step.want) {
			t.Fatalf("after %q want %q in:\n%s", step.key, step.want, box)
		}
		if os.Getenv("SHOW") != "" {
			t.Log("\n" + box)
		}
	}
}

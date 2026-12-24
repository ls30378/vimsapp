package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The focused pane, and only that one, has its right edge in the active colour.
func TestFocusedPaneHasALitEdge(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(0) // true colour; tests have no terminal, so colours are off by default
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })

	for _, info := range []bool{true, false} {
		m := testModel(t)
		m.cfg.ShowInfo = info
		lit := m.sty(m.th().Active, m.th().Bg).Render("│")
		msgEdge := m.w - 1
		if info {
			msgEdge = m.w - infoW - 1
		}
		for focus, want := range map[string]int{"list": listW, "chat": msgEdge} {
			m.focusOn = focus
			for i, l := range strings.Split(m.View(), "\n")[1 : 1+m.logHeight()] {
				l = strings.ReplaceAll(l, "┃", "│") // the scrollbar is part of the edge
				before, _, found := strings.Cut(l, lit)
				if got := ansi.StringWidthWc(before); !found || got != want || strings.Count(l, lit) != 1 {
					t.Fatalf("info %v, focus %s, row %d: lit edge at %d (found %v), want only one at %d", info, focus, i, got, found, want)
				}
			}
			for i, l := range strings.Split(m.View(), "\n") {
				if w := ansi.StringWidthWc(l); w != m.w {
					t.Fatalf("info %v, focus %s: line %d is %d wide, want %d", info, focus, i, w, m.w)
				}
			}
		}
	}
}

func TestFocusStartsOnTheMessagesWhenTheListIsHidden(t *testing.T) {
	for _, show := range []bool{true, false} {
		m := testModel(t)
		m.cfg.ShowList = show
		m = newModel(m.wa, m.st, m.cfg, m.themes, m.themeIDs, false)
		if got := m.focusOn == "list"; got != show {
			t.Fatalf("list shown %v, but focus starts on %q", show, m.focusOn)
		}
	}
}

func TestScrollbarFollowsTheScroll(t *testing.T) {
	m := testModel(t)
	press(m, "l")
	thumb := func() string { // one letter per row: the bar or the line
		var b strings.Builder
		for _, l := range strings.Split(screen(m), "\n")[1 : 1+m.logHeight()] {
			if strings.Contains(l, "┃") {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		return b.String()
	}
	if got := thumb(); strings.Contains(got, "#") {
		t.Fatalf("everything fits, yet there is a bar: %s", got)
	}
	for i := range 40 {
		msg := m.chats[0].Msgs[0]
		msg.ID = fmt.Sprint("extra", i)
		m.chats[0].Msgs = append(m.chats[0].Msgs, msg)
	}
	bottom := thumb()
	press(m, "g", "g")
	top := thumb()
	if !strings.HasSuffix(bottom, "#") || strings.HasPrefix(bottom, "#") || !strings.HasPrefix(top, "#") || strings.HasSuffix(top, "#") {
		t.Fatalf("bottom %s top %s", bottom, top)
	}
	press(m, "?")
	if got := thumb(); strings.Contains(got, "#") {
		t.Fatal("the help has no scrollbar")
	}
}

func TestStatusBarCountsUnreadChats(t *testing.T) {
	m := testModel(t)
	if bar := ansi.Strip(m.statusBar()); !strings.Contains(bar, "● 1 unread chat") || strings.Contains(bar, "chats") { // Ana, with 2 messages
		t.Fatalf("%q", bar)
	}
	m.chats[1].Unread = 5
	if bar := ansi.Strip(m.statusBar()); !strings.Contains(bar, "● 2 unread chats") {
		t.Fatalf("%q", bar)
	}
	m.chats[1].Unread = 0
	m.chats[0].Unread = 0
	if bar := ansi.Strip(m.statusBar()); strings.Contains(bar, "unread") {
		t.Fatalf("%q", bar)
	}
}

package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

func TestTheCommandListShowsAndSearches(t *testing.T) {
	m := testModel(t)
	press(m, ":")
	s := screen(m)
	for _, c := range m.commands() {
		if !strings.Contains(s, ":"+c.cmd) || !strings.Contains(s, c.desc) {
			t.Fatalf("%q is missing:\n%s", c.cmd, s)
		}
	}
	typeText(m, "bubb") // not a command, but it finds one
	press(m, "enter")
	if !m.cfg.Bubbles || m.mode != "NORMAL" {
		t.Fatalf("bubbles %v mode %s status %q", m.cfg.Bubbles, m.mode, m.status)
	}
	press(m, ":")
	if !strings.Contains(screen(m), ":set nobubbles") {
		t.Fatal("a setting that is on should offer to turn it off")
	}
	press(m, "esc")
	if strings.Contains(screen(m), ":set nobubbles") {
		t.Fatal("the list should close")
	}
}

func TestChoosingFromTheCommandList(t *testing.T) {
	m := testModel(t)
	press(m, ":")
	key(m, tea.KeyTab) // :b needs a name, so its chats come next
	press(m, "enter")
	if m.mode != "COMMAND" || string(m.cmd) != "b " || !strings.Contains(screen(m), "Family") {
		t.Fatalf("mode %s cmd %q", m.mode, string(m.cmd))
	}
	key(m, tea.KeyDown)
	key(m, tea.KeyDown)
	press(m, "enter")
	if m.openJID != fam {
		t.Fatalf("opened %s", m.openJID)
	}
	press(m, ":")
	typeText(m, "colo nor")
	press(m, "enter")
	if m.cfg.Theme != "nord" {
		t.Fatalf("theme %s", m.cfg.Theme)
	}
	press(m, ":")
	key(m, tea.KeyUp) // from nothing up to the last row, then type: the choice is gone
	typeText(m, "1")
	press(m, "enter")
	if m.openJID != m.chats[0].JID {
		t.Fatalf("opened %s", m.openJID)
	}
}

func TestTypedCommandsStillRunAsTyped(t *testing.T) {
	m := testModel(t)
	for _, c := range []string{"q", "read", "set nolist", "set list", "2", "help", "nothing like this", "",
		"file", "sent", "while", "be", "Q!", "q !", "exit", "ts", "clear"} {
		press(m, ":")
		typeText(m, c)
		if got := m.chosen(); got != (command{cmd: c}) {
			t.Errorf("%q would run %+v", c, got)
		}
		press(m, "esc")
	}
}

func TestANewMessageDoesNotMoveTheChoice(t *testing.T) {
	m := testModel(t)
	press(m, "j", "l", ":")
	typeText(m, "b ")
	key(m, tea.KeyTab) // Ana, the most recent chat
	m.Update(whatsapp.NewMsg{M: store.Msg{Chat: fam, ID: "new", SenderName: "Mom", TS: time.Now().Add(time.Hour), Text: "hi"}})
	if m.chats[0].JID != fam {
		t.Fatal("the message should have moved Family to the top")
	}
	if row := m.chosen(); row.cmd != "2" {
		t.Fatalf("Ana is chat 2 now, the list says %s", row.cmd)
	}
	press(m, "enter")
	if m.openJID != ana || m.mode != "NORMAL" {
		t.Fatalf("opened %s", m.openJID)
	}
}

func TestSearchingChatsLooksAtNamesOnly(t *testing.T) {
	m := testModel(t)
	press(m, ":")
	typeText(m, "b 1")
	if rows := m.menu(); len(rows) != 0 {
		t.Fatalf("no name has a 1: %+v", rows)
	}
}

func TestEveryListedCommandExists(t *testing.T) {
	m := testModel(t)
	for range 2 { // the second round has every setting flipped
		for _, c := range m.commands() {
			cmd := c.cmd
			if c.arg {
				cmd += map[string]string{"b": " ana", "colo": " nord"}[c.cmd]
			}
			m.status = ""
			m.exec(cmd)
			if strings.HasPrefix(m.status, "E") {
				t.Errorf("%q: %s", cmd, m.status)
			}
			if !c.arg && !m.known(cmd) {
				t.Errorf("%q is not known", cmd)
			}
		}
	}
}

func TestTheCommandListFitsAnySize(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	for i := range 30 {
		m.chats = append(m.chats, &store.Chat{JID: fmt.Sprint(i), Name: strings.Repeat("漢字😂", 20)})
	}
	for _, typed := range []string{"", "b "} {
		press(m, "esc", ":")
		typeText(m, typed)
		for w := 10; w <= 130; w += 8 {
			for _, h := range []int{4, 8, 12, 22, 40} {
				m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				for sel := -1; sel < len(m.menu()); sel += 11 {
					m.cmdSel = sel
					lines := strings.Split(screen(m), "\n")
					if len(lines) != h {
						t.Fatalf("%dx%d: %d lines", w, h, len(lines))
					}
					for i, l := range lines {
						if got := ansi.StringWidthWc(l); got != w {
							t.Fatalf("%dx%d line %d is %d wide: %q", w, h, i, got, l)
						}
					}
					if sel >= 0 && w > 30 && !strings.Contains(strings.Join(lines, "\n"), ":"+m.menu()[sel].cmd) {
						t.Fatalf("%dx%d: choice %d is not on screen", w, h, sel)
					}
				}
			}
		}
	}
}

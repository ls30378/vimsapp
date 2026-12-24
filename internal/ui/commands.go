package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/text"
)

// command is a row of the list that opens with ":".
type command struct {
	cmd  string
	desc string
	arg  bool   // needs something typed after it
	also string // other words that find it
	jid  string // the chat it opens, for a row that is a chat
	care bool   // runs only when typed in full or highlighted, never because a search found it
}

// commands lists what can be run now.
func (m *model) commands() []command {
	rows := m.builtinCommands()
	if m.plug != nil {
		rows = append(rows, m.plug.rows...)
	}
	return rows
}

// builtinCommands are vimsapp's own. A setting appears once, as the command that flips it.
func (m *model) builtinCommands() []command {
	flip := func(name, desc string, on bool) command {
		if on {
			return command{cmd: "set no" + name, desc: desc + " · now on", also: "set " + name}
		}
		return command{cmd: "set " + name, desc: desc + " · now off", also: "set no" + name}
	}
	quit := "quit"
	if m.cfg.Background {
		quit = "quit, and go on in the background"
	}
	rows := []command{
		{cmd: "b", desc: "open a chat by name, as in :b ana", arg: true, also: "buffer"},
		{cmd: "history", desc: "load older messages from your phone", also: "older"},
		{cmd: "read", desc: "clear all unread counts here", also: "unread", care: true},
		flip("bubbles", "messages as chat bubbles", m.cfg.Bubbles),
		flip("preview", "last message under each chat", m.cfg.Preview),
		flip("notify", "desktop notifications and blinking", m.cfg.Notify),
		flip("background", "go on receiving messages after :q", m.cfg.Background),
		flip("list", "chat list", m.cfg.ShowList),
		flip("info", "info panel", m.cfg.ShowInfo),
		{cmd: "colo", desc: "change the colour theme", arg: true, also: "colorscheme"},
		{cmd: "help", desc: "all keys"},
		{cmd: "q", desc: quit, also: "exit", care: true},
		{cmd: "q!", desc: "quit even while something is being sent", also: "exit", care: true},
		{cmd: "plugin", desc: "plugins: list, install, turn on and off, logs", also: "extension addon"},
	}
	if m.cfg.Background {
		rows = append(rows, command{cmd: "quit all", desc: "stop vimsapp completely", also: "exit qa", care: true})
	}
	return rows
}

// menu is the rows that fit what is typed: commands, or chats after ":b", themes after ":colo".
func (m *model) menu() []command {
	typed := strings.ToLower(strings.TrimLeft(string(m.cmd), " "))
	rows, find := m.commands(), typed
	if name, rest, ok := strings.Cut(typed, " "); ok {
		switch name {
		case "b", "buffer":
			rows, find = nil, rest
			for _, c := range m.cmdChats { // in a fixed order, but with the numbers ":3" would use now
				rows = append(rows, command{cmd: strconv.Itoa(m.indexOf(c.JID) + 1), desc: text.CleanLine(c.Name), jid: c.JID})
			}
		case "plugin":
			rows, find = nil, rest
			if m.plug != nil {
				rows = slices.Clone(m.plug.subRows)
			}
		case "colo", "colorscheme":
			rows, find = nil, rest
			for _, id := range m.themeIDs {
				rows = append(rows, command{cmd: "colo " + id, desc: m.themes[id].Label})
			}
		}
	}
	words := strings.Fields(find)
	rows = slices.DeleteFunc(rows, func(c command) bool {
		all := strings.ToLower(c.cmd + " " + c.also + " " + c.desc)
		if c.jid != "" {
			all = strings.ToLower(c.desc) // the name only: ":b 1" may be looking for a phone number
		}
		return slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(all, w) })
	})
	slices.SortStableFunc(rows, func(a, b command) int { // what starts with the typed text first
		first := func(c command) int {
			if strings.HasPrefix(c.cmd, typed) {
				return 0
			}
			return 1
		}
		return first(a) - first(b)
	})
	return rows
}

// known reports whether typed is a command as it stands.
func (m *model) known(typed string) bool {
	if _, err := strconv.Atoi(typed); err == nil {
		return true
	}
	if _, _, ok := m.pluginCommand(typed); ok {
		return true
	}
	name, rest, _ := strings.Cut(typed, " ")
	switch name {
	case "plugin", "plugins":
		return true // execPlugin says what is missing
	case "colo", "colorscheme":
		_, ok := m.themes[strings.TrimSpace(rest)]
		return ok || rest == ""
	case "set":
		return slices.ContainsFunc([]string{"list", "info", "bubbles", "preview", "notify", "background"}, func(s string) bool { return rest == s || rest == "no"+s })
	}
	return slices.Contains([]string{"q", "q!", "qa", "qa!", "wq", "quit", "quit!", "quit all", "quit all!", "read", "history", "older", "help", "h"}, typed)
}

// chosen is what Enter runs: the highlighted row, or what is typed. If that is no command but
// finds exactly one, that one.
func (m *model) chosen() command {
	typed := strings.TrimSpace(string(m.cmd))
	rows, i := m.menu(), m.cmdSel
	if i < 0 && typed != "" && !m.known(typed) && len(rows) == 1 && !rows[0].care {
		i = 0
	}
	if i < 0 || i >= len(rows) {
		return command{cmd: typed}
	}
	return rows[i]
}

// menuLines draws the list, at most h rows, with the highlighted one in view.
func (m *model) menuLines(h int) []string {
	t := m.th()
	rows := m.menu()
	start := 0
	if m.cmdSel >= h {
		start = m.cmdSel - h + 1
	}
	var out []string
	for i := start; i < len(rows) && len(out) < h; i++ {
		bg := t.Bar
		if i == m.cmdSel {
			bg = t.SelBg
		}
		name := ":" + rows[i].cmd
		pad := strings.Repeat(" ", max(1, 18-ansi.StringWidthWc(name)))
		out = append(out, m.fit(m.sty(t.Me, bg).Render("  "+name+pad)+m.sty(t.Fg, bg).Render(rows[i].desc), m.w, bg))
	}
	if hidden := len(rows) - start - len(out); hidden > 0 && len(out) > 1 && m.cmdSel < start+len(out)-1 {
		out[len(out)-1] = m.fit(m.sty(t.Dim, t.Bar).Render(fmt.Sprintf("  … %d more, type to search", hidden+1)), m.w, t.Bar)
	}
	return out
}

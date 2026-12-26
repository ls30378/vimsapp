package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/store"
)

// Drawing the messages of the open chat, as a log or as bubbles.

// readingPlace is the row at the top of the messages while scrolled up. The next draw goes by
// it, so that what arrives below doesn't move the text.
type readingPlace struct {
	id     string // the message the row is part of, or right above; "" if there is none
	off    int    // rows from that message's first own row, which a sender's name is above
	scroll int    // m.scroll as drawn: any other value means the user has scrolled since
	short  int    // rows m.scroll counts as newer that would fit, as when the typing row went
}

func (m *model) logLines(w, h int) []string {
	m.maxScroll = 0
	t := m.th()
	c := m.openChatPtr()
	out := make([]string, h)
	if c == nil {
		hint := "no chats yet · they appear after the phone syncs"
		if len(m.chats) > 0 {
			hint = "no chat open · j/k and Enter open one"
			if !m.cfg.ShowList || m.focusOn != "list" {
				hint = "no chat open · h shows your chats"
			}
		}
		return m.welcome(hint, w, h)
	}
	var lines []string
	first, end := make([]int, len(c.Msgs)), make([]int, len(c.Msgs)) // each message's rows
	var lastDay string
	newRow := -1 // the "new messages" line
	rule := func(label, color string) {
		label = " " + label + " "
		side := max(2, (w-2-ansi.StringWidthWc(label))/2)
		lines = append(lines, m.sty(color, t.Bg).Render(" "+strings.Repeat("─", side)+label+strings.Repeat("─", side)))
	}
	for i, msg := range c.Msgs {
		grouped := i > 0 && sameRun(c.Msgs[i-1], msg)
		ruled := false
		day := msg.TS.Format("Mon 2 Jan 2006")
		if day != lastDay {
			lastDay, grouped, ruled = day, false, true
			rule(day, t.Faint)
		}
		if msg.ID == m.newFrom && m.newFrom != "" {
			grouped, ruled = false, true
			newRow = len(lines)
			rule("new messages", t.Unread)
		}
		if m.cfg.Bubbles {
			if !ruled {
				lines = append(lines, "") // bubbles without a gap would look like one
			}
			named := c.Group && !msg.FromMe && !grouped
			first[i] = len(lines)
			if named { // older messages can take the name away: the text is what has to stay
				first[i]++
			}
			lines = append(lines, m.bubble(msg, named, w)...)
		} else {
			first[i] = len(lines)
			lines = append(lines, m.logMsg(msg, grouped, w)...)
		}
		end[i] = len(lines)
	}
	// above the oldest message: how to get older ones, or that they're on the way
	top := " -- k here loads older messages from your phone --"
	if _, waiting := m.histAsk[c.JID]; waiting {
		top = " -- loading older messages from your phone… --"
	} else if m.histDone[c.JID] {
		top = " -- start of the chat --"
	}
	lines = append([]string{m.sty(t.Dim, t.Bg).Render(top)}, lines...)
	for i := range c.Msgs { // the line above the oldest message moved them all down
		first[i], end[i] = first[i]+1, end[i]+1
	}
	if newRow >= 0 {
		newRow++
	}
	var footer []string
	if until, ok := m.typing[c.JID]; ok && time.Now().Before(until) {
		footer = append(footer, m.sty(t.Dim, t.Bg).Render(" -!- typing…"))
	}
	maxScroll := max(0, len(lines)-(h-len(footer)))
	if maxScroll > 0 { // the row that says how much is newer below takes a line too
		maxScroll = min(maxScroll+1, len(lines))
	}
	// Scrolled up, the remembered row stays at the top and m.scroll follows from it. Without
	// that message, or with rows to spare as in a taller window, m.scroll is kept as it is.
	// A chat just opened starts at the "new messages" line if what follows it doesn't fit.
	start, short, held := 0, 0, false
	row := -1 // the row to hold at the top
	if p := m.place; m.toNew {
		if m.toNew = false; newRow >= 0 && len(lines)-newRow > h-len(footer) {
			row = newRow
		}
	} else if m.scroll > 0 && p.id != "" {
		if m.scroll > p.scroll { // scrolled up: from what was on the screen
			m.scroll = max(1, m.scroll-p.short)
		} else if i := slices.IndexFunc(c.Msgs, func(o store.Msg) bool { return o.ID == p.id }); m.scroll == p.scroll && i >= 0 {
			row = min(max(first[i]+p.off, 0), len(lines)-1)
		}
	}
	if row >= 0 {
		room := max(0, h-len(footer)-1) // beside the row about newer lines
		if below := len(lines) - row - room; below >= 0 {
			// at least 1: one line above the bottom, losing the typing row mustn't start following
			start, short, held = row, max(1, below)-below, true
			m.scroll = max(1, below)
			if row == 0 {
				maxScroll = m.scroll
			} else {
				maxScroll = max(maxScroll, m.scroll+1)
			}
		}
	}
	if m.scroll > maxScroll {
		m.scroll = maxScroll
	}
	m.atTop, m.maxScroll = m.scroll >= maxScroll, maxScroll
	if m.scroll > 0 {
		footer = append(footer, m.sty(t.Warn, t.Bg).Render(fmt.Sprintf(" -- %d lines newer below · G to jump --", m.scroll)))
	}
	if len(footer) > h {
		footer = footer[:h]
	}
	room := h - len(footer)
	last := len(lines) - m.scroll
	pad := 0
	if !held { // the newest rows sit at the bottom; a held row stays at the top
		start = max(0, last-room)
		pad = room - (last - start)
	}
	copy(out[pad:], lines[start:last])
	copy(out[room:], footer)
	m.place = readingPlace{}
	if i := sort.SearchInts(end, start+1); m.scroll > 0 && i < len(c.Msgs) {
		m.place = readingPlace{id: c.Msgs[i].ID, off: start - first[i], scroll: m.scroll, short: short}
	}
	return out
}

// wrap breaks a message into rows of at most w cells. WrapWc can go over, at a hyphen for one,
// and cutting such a row would hide text, so what is still too wide is broken again.
func wrap(s string, w int) []string {
	return strings.Split(ansi.HardwrapWc(ansi.WrapWc(s, w, ""), w, true), "\n")
}

// logMsg draws a message as in a chat log: time and name in columns, then the text.
func (m *model) logMsg(msg store.Msg, grouped bool, w int) []string {
	t := m.th()
	indent := m.sty("", t.Bg).Render(strings.Repeat(" ", 1+5+1+nickW+1))
	bar := m.sty(t.Faint, t.Bg).Render("│ ")
	who, color := msg.SenderName, m.nick(msg.SenderName)
	if msg.FromMe {
		who, color = "you", t.Me
	}
	who = cut(who, nickW)
	if grouped {
		who = ""
	}
	mark := ticks(msg.Status)
	head := m.sty(t.Dim, t.Bg).Render(" "+msg.TS.Format("15:04")+" ") + m.sty(m.tickColor(msg.Status), t.Bg).Render(mark) +
		m.sty(color, t.Bg).Render(strings.Repeat(" ", max(0, nickW-ansi.StringWidthWc(mark)-ansi.StringWidthWc(who)))+who) + m.sty("", t.Bg).Render(" ") + bar
	color = m.textColor(msg)
	var lines []string
	for i, part := range wrap(msg.Text, max(10, w-2-5-1-nickW-3)) {
		if i > 0 {
			head = indent + bar
		}
		lines = append(lines, head+m.sty(color, t.Bg).Render(part))
	}
	return lines
}

// bubble draws a message on its own background, mine on the right, with the time and ticks in
// the last row. named puts the sender above it, for groups.
func (m *model) bubble(msg store.Msg, named bool, w int) []string {
	t := m.th()
	bg := t.Bar
	if msg.FromMe {
		bg = t.MyBubble()
	}
	room := max(10, min(w*3/4, w-4)) - 2 // for the text, without the padding
	rows := wrap(msg.Text, room)
	at, mark := msg.TS.Format("15:04"), ticks(msg.Status)
	if mark != "" {
		at += " "
	}
	metaW := ansi.StringWidthWc(at + mark)
	width := 0
	for i := range rows {
		rows[i] = cut(rows[i], room)
		width = max(width, ansi.StringWidthWc(rows[i]))
	}
	if last := ansi.StringWidthWc(rows[len(rows)-1]); last+2+metaW <= room {
		width = max(width, last+2+metaW)
	} else { // no room next to the text
		rows = append(rows, "")
		width = max(width, metaW)
	}
	left := m.sty("", t.Bg).Render(" ")
	if msg.FromMe {
		left = m.sty("", t.Bg).Render(strings.Repeat(" ", max(0, w-1-width-2)))
	}
	var lines []string
	if named {
		lines = append(lines, left+m.sty(m.nick(msg.SenderName), t.Bg).Bold(true).Render(cut(msg.SenderName, room)))
	}
	color := m.textColor(msg)
	for i, row := range rows {
		gap, meta := width-ansi.StringWidthWc(row), ""
		if i == len(rows)-1 {
			gap -= metaW
			meta = m.sty(t.Dim, bg).Render(at) + m.sty(m.tickColor(msg.Status), bg).Render(mark)
		}
		lines = append(lines, left+m.sty(color, bg).Render(" "+row+strings.Repeat(" ", max(0, gap)))+meta+m.sty("", bg).Render(" "))
	}
	return lines
}

func (m *model) tickColor(s store.Status) string {
	if s == store.Read {
		return m.th().Search
	}
	return m.th().Dim
}

// ticks shows how far a message of mine got.
func ticks(s store.Status) string {
	switch s {
	case store.Sent:
		return "✓"
	case store.Delivered, store.Read:
		return "✓✓"
	}
	return ""
}

// runGap is how long a pause may be before a sender's name is shown again.
const runGap = 5 * time.Minute

// sameRun reports whether b carries on from a: same sender, shortly after.
func sameRun(a, b store.Msg) bool {
	return a.FromMe == b.FromMe && a.Sender == b.Sender && a.SenderName == b.SenderName && !b.TS.Before(a.TS) && b.TS.Sub(a.TS) <= runGap
}

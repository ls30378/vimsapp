package ui

import (
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/text"
	"github.com/ls30378/vimsapp/internal/theme"
)

// Rendering: the frame is built line by line so every line is exactly the terminal width.

func (m *model) sty(fg, bg string) lipgloss.Style {
	s := lipgloss.NewStyle()
	if fg != "" {
		s = s.Foreground(lipgloss.Color(fg))
	}
	if bg != "" {
		s = s.Background(lipgloss.Color(bg))
	}
	return s
}

// cut shortens s to at most w cells. TruncateWc alone isn't enough: with some mixes of
// combining characters what it returns is wider than asked, so cut further until it fits.
func cut(s string, w int) string {
	short := s
	for n := w; ansi.StringWidthWc(short) > w; n-- {
		if n < 0 {
			return ""
		}
		short = ansi.TruncateWc(s, n, "…")
	}
	return short
}

// fit pads or cuts s to exactly w cells, painting the padding with bg.
func (m *model) fit(s string, w int, bg string) string {
	if w <= 0 {
		return ""
	}
	s = cut(s, w) // may come out a cell short, when a wide character is on the cut
	return s + m.sty("", bg).Render(strings.Repeat(" ", w-ansi.StringWidthWc(s)))
}

func (m *model) nick(name string) string {
	h := fnv.New32a()
	h.Write([]byte(name))
	n := m.th().Nicks
	if len(n) == 0 {
		return m.th().Fg
	}
	return n[h.Sum32()%uint32(len(n))]
}

// boxed says whether there is room to draw a border around the input; a small terminal
// gets a single line instead, so the messages keep the space.
func (m *model) boxed() bool { return m.h >= 12 && m.w >= 30 }

func (m *model) logHeight() int {
	if m.boxed() {
		return m.h - 4 - len(m.inputRows()) - m.chipRows()
	}
	return max(1, m.h-3)
}

// maxInputRows is how tall the input grows before it scrolls.
const maxInputRows = 4

// inputRows is the text in the box, one entry per row: a long draft wraps, and past
// maxInputRows only its end shows, where the typing happens.
func (m *model) inputRows() []string {
	if m.mode == "COMMAND" || m.mode == "SEARCH" {
		return []string{""} // one row; inputLine draws it
	}
	rows := m.draftRows()
	return rows[max(0, len(rows)-m.inputLimit()):]
}

func (m *model) draftRows() []string {
	return wrapDraft(text.Clean(string(m.draft)), m.w-4-2-1) // borders and padding, prompt, cursor
}

// inputLimit is maxInputRows, or most of the window for a text the user has to check because a
// plugin wrote some of it.
func (m *model) inputLimit() int {
	if m.changedBy() == "" {
		return maxInputRows
	}
	return max(maxInputRows, m.h-7-m.chipRows())
}

// wrapDraft breaks s into rows of at most w cells, at spaces where it can. Unlike the wrapping
// of messages it keeps every space, so the cursor moves with each key.
func wrapDraft(s string, w int) []string {
	var rows []string
	for _, line := range strings.Split(s, "\n") {
		row, width, space := []rune{}, 0, 0 // space: where the word being added starts
		for _, r := range line {
			rw := ansi.StringWidthWc(string(r))
			for width+rw > w && len(row) > 0 { // again if the word carried over still leaves no room
				cut := len(row)
				if r != ' ' && space > 0 {
					cut = space
				}
				rows = append(rows, string(row[:cut]))
				row = append([]rune{}, row[cut:]...)
				width, space = ansi.StringWidthWc(string(row)), 0
			}
			row, width = append(row, r), width+rw
			if r == ' ' {
				space = len(row)
			}
		}
		rows = append(rows, string(row))
	}
	return rows
}

func (m *model) View() string {
	out := m.render()
	debugFrame(m, out)
	return out
}

func (m *model) render() string {
	m.atTop = false // set again only if the message log is actually drawn
	if m.w == 0 {
		return ""
	}
	if m.login {
		return m.loginView()
	}
	t := m.th()
	showList := m.cfg.ShowList && m.w >= listW+1+30
	showInfo := (m.cfg.ShowInfo || m.mode == "THEME") && m.w >= 90
	midH := m.logHeight()
	if page := m.pluginPage(midH); page != nil {
		return m.frame([][]string{page}, []int{m.w}, midH)
	}
	if m.cfg.ShowList && !showList && m.focusOn == "list" {
		// too narrow for list and messages side by side: show the list alone, like a phone,
		// until a chat is opened (h brings it back)
		if m.help {
			return m.frame([][]string{m.helpLines(midH)}, []int{m.w}, midH)
		}
		return m.frame([][]string{m.listLines(m.w, midH, true)}, []int{m.w}, midH)
	}
	lw, iw := 0, 0
	if showList {
		lw = listW
	}
	if showInfo {
		iw = infoW
	}
	seps := 0
	if showList {
		seps++
	}
	if showInfo || showList {
		seps++ // the messages' right edge, which lights up when they have the focus
	}
	cw := max(1, m.w-lw-iw-seps)

	var cols [][]string
	var widths []int
	listFocus := m.focusOn == "list" && showList
	edge := func(focus bool) []string {
		if focus {
			return m.sepLines(midH, t.Active)
		}
		return m.sepLines(midH, t.Border)
	}
	if showList {
		cols = append(cols, m.listLines(lw, midH, listFocus))
		widths = append(widths, lw)
		cols = append(cols, edge(listFocus))
		widths = append(widths, 1)
	}
	if m.help {
		cols = append(cols, m.helpLines(midH))
	} else {
		cols = append(cols, m.logLines(cw, midH))
	}
	widths = append(widths, cw)
	if showInfo || showList {
		cols = append(cols, m.scrollEdge(midH, m.focusOn == "chat"))
		widths = append(widths, 1)
	}
	if showInfo {
		if m.mode == "THEME" {
			cols = append(cols, m.pickerLines(iw, midH))
		} else {
			cols = append(cols, m.infoLines(midH))
		}
		widths = append(widths, iw)
	}

	return m.frame(cols, widths, midH)
}

// frame stacks the top bar, the columns side by side, the status bar and the input line.
func (m *model) frame(cols [][]string, widths []int, midH int) string {
	t := m.th()
	var b strings.Builder
	b.WriteString(m.topBar())
	var menu []string // over the bottom rows, right above what is typed
	if m.mode == "COMMAND" {
		menu = m.menuLines(midH)
	}
	for row := 0; row < midH; row++ {
		b.WriteByte('\n')
		if i := row - (midH - len(menu)); i >= 0 {
			b.WriteString(menu[i])
			continue
		}
		for i, col := range cols {
			b.WriteString(m.fit(col[row], widths[i], t.Bg))
		}
	}
	b.WriteByte('\n')
	if m.mode == "INSERT" && len(m.emoMatches) > 0 {
		b.WriteString(m.emojiBar())
	} else {
		b.WriteString(m.statusBar())
	}
	b.WriteByte('\n')
	if m.boxed() {
		b.WriteString(m.inputBox())
	} else {
		b.WriteString(m.inputLine(m.w, false))
	}
	return b.String()
}

func (m *model) openChatPtr() *store.Chat { return m.chat(m.openJID) }

func (m *model) kindLabel(c *store.Chat) string {
	if c == nil {
		return ""
	}
	if c.Group {
		if c.Members != nil {
			return fmt.Sprintf("group · %d members", len(c.Members))
		}
		return "group"
	}
	return "direct chat"
}

func (m *model) topBar() string {
	t := m.th()
	if c := m.chat(m.newJID); c != nil && m.lit(c.JID) {
		return m.fit(m.sty(t.ModeFg, t.Unread).Bold(true).Render(fmt.Sprintf(" ● new message · %d:%s ", m.indexOf(c.JID)+1, c.Name)), m.w, t.Unread)
	}
	c := m.openChatPtr()
	left := m.sty(t.Active, t.Panel).Bold(true).Render(" vimsapp ")
	if c != nil {
		left = m.sty(t.Active, t.Panel).Bold(true).Render(fmt.Sprintf(" %d:%s ", m.indexOf(c.JID)+1, c.Name)) +
			m.sty(t.Dim, t.Panel).Render(" "+m.kindLabel(c))
	}
	conn := "connecting…"
	if m.connected {
		conn = "connected"
	}
	right := m.sty(t.Dim, t.Panel).Render(fmt.Sprintf("%s · %s ", conn, t.Label))
	gap := m.w - ansi.StringWidthWc(left) - ansi.StringWidthWc(right)
	if gap < 1 {
		return m.fit(left, m.w, t.Panel)
	}
	return left + m.sty("", t.Panel).Render(strings.Repeat(" ", gap)) + right
}

func (m *model) listLines(w, h int, focus bool) []string {
	t := m.th()
	lines := make([]string, h)
	list := m.visible()
	row := 0
	if m.filter != "" && h > 1 { // a single row is for the chat
		lines[row] = m.sty(t.Search, t.Bg).Render(" /" + m.filter)
		row++
	}
	if len(list) == 0 {
		msg := " no chats yet"
		if m.filter != "" {
			msg = " no match"
		}
		lines[row] = m.sty(t.Dim, t.Bg).Render(msg)
		return lines
	}
	sel := m.selIndex(list)
	// keep the selection on screen
	per := 1
	if m.cfg.Preview {
		per = 2
	}
	room := max(1, (h-row)/per)
	start := 0
	if sel >= room {
		start = sel - room + 1
	}
	for i := start; i < len(list) && row < h; i++ {
		c := list[i]
		bg := t.Bg
		if focus && i == sel {
			bg = t.SelBg
		} else if c.JID == m.openJID {
			bg = t.OpenBg
		}
		fg := t.Dim
		bold := false
		if c.Unread > 0 || (focus && i == sel) {
			fg = t.Fg
		}
		if c.Unread > 0 {
			bold = true
		}
		numFg, badgeFg := t.Dim, t.Unread
		if m.lit(c.JID) {
			bg, fg, numFg, badgeFg = t.Unread, t.ModeFg, t.ModeFg, t.ModeFg
		}
		num := m.sty(numFg, bg).Render(fmt.Sprintf("%3d ", m.indexOf(c.JID)+1))
		badge := ""
		if c.Unread > 0 {
			badge = m.sty(badgeFg, bg).Bold(true).Render(fmt.Sprintf(" %d ", c.Unread))
		}
		nameW := w - 4 - ansi.StringWidthWc(badge)
		name := m.fit(m.sty(fg, bg).Bold(bold).Render(ansi.TruncateWc(c.Name, nameW, "…")), nameW, bg)
		lines[row] = num + name + badge
		row++
		if m.cfg.Preview && row < h {
			lines[row] = m.sty(numFg, bg).Render(previewLine(c, w, time.Now()))
			row++
		}
	}
	return lines
}

// previewLine is a chat's last message on one line, w cells wide, with its time at the end.
func previewLine(c *store.Chat, w int, now time.Time) string {
	if len(c.Msgs) == 0 {
		return strings.Repeat(" ", w)
	}
	last := c.Msgs[len(c.Msgs)-1]
	when := last.TS.Format("15:04")
	if y, d := last.TS.Year(), last.TS.YearDay(); y != now.Year() {
		when = last.TS.Format("2 Jan 06")
	} else if d != now.YearDay() {
		when = last.TS.Format("2 Jan")
	}
	msg := text.CleanLine(last.Text)
	if last.FromMe {
		msg = "you: " + msg
	} else if c.Group {
		msg = last.SenderName + ": " + msg
	}
	room := w - 4 - len(when) - 2 // the number's column, a space before the time and one after
	if room < 1 {
		return strings.Repeat(" ", w)
	}
	msg = cut(msg, room)
	return "    " + msg + strings.Repeat(" ", room-ansi.StringWidthWc(msg)+1) + when + " "
}

func (m *model) sepLines(h int, color string) []string {
	s := m.sty(color, m.th().Bg).Render("│")
	out := make([]string, h)
	for i := range out {
		out[i] = s
	}
	return out
}

// scrollEdge is the messages' right edge, with a heavier part showing which stretch of the
// loaded messages is on screen. Without messages, or when all of them fit, it is a plain line.
func (m *model) scrollEdge(h int, focus bool) []string {
	t := m.th()
	line, thumb := t.Border, t.Dim
	if focus {
		line, thumb = t.Active, t.Active
	}
	out := m.sepLines(h, line)
	if m.help || m.maxScroll <= 0 {
		return out
	}
	size := max(1, h*h/(h+m.maxScroll))
	top := (h - size) * (m.maxScroll - m.scroll) / m.maxScroll
	for i := top; i < top+size; i++ {
		out[i] = m.sty(thumb, t.Bg).Render("┃")
	}
	return out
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
	var lastDay string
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
			rule("new messages", t.Unread)
		}
		if m.cfg.Bubbles {
			if !ruled {
				lines = append(lines, "") // bubbles without a gap would look like one
			}
			lines = append(lines, m.bubble(msg, c.Group && !msg.FromMe && !grouped, w)...)
		} else {
			lines = append(lines, m.logMsg(msg, grouped, w)...)
		}
	}
	// above the oldest message: how to get older ones, or that they're on the way
	top := " -- k here loads older messages from your phone --"
	if _, waiting := m.histAsk[c.JID]; waiting {
		top = " -- loading older messages from your phone… --"
	} else if m.histDone[c.JID] {
		top = " -- start of the chat --"
	}
	lines = append([]string{m.sty(t.Dim, t.Bg).Render(top)}, lines...)
	var footer []string
	if until, ok := m.typing[c.JID]; ok && time.Now().Before(until) {
		footer = append(footer, m.sty(t.Dim, t.Bg).Render(" -!- typing…"))
	}
	maxScroll := max(0, len(lines)-(h-len(footer)))
	if maxScroll > 0 { // the row that says how much is newer below takes a line too
		maxScroll = min(maxScroll+1, len(lines))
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
	end := len(lines) - m.scroll
	start := max(0, end-room)
	shown := lines[start:end]
	pad := room - len(shown)
	copy(out[pad:], shown)
	copy(out[room:], footer)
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

func (m *model) infoLines(h int) []string {
	t := m.th()
	c := m.openChatPtr()
	var lines []string
	add := func(s string) { lines = append(lines, s) }
	if c != nil {
		add(m.sty(t.Active, t.Bg).Bold(true).Render(" " + c.Name))
		add(m.sty(t.Dim, t.Bg).Render(" " + m.kindLabel(c)))
		add("")
		if c.Group {
			add(m.sty(t.Dim, t.Bg).Render(" members"))
			if c.Members == nil {
				add(m.sty(t.Dim, t.Bg).Render("  loading…"))
			}
			for _, p := range c.Members {
				color := m.nick(p)
				if p == "You" {
					color = t.Me
				}
				add(m.sty(color, t.Bg).Render(" · " + p))
			}
			add("")
		}
	}
	add(m.sty(t.Dim, t.Bg).Render(" keys"))
	for _, k := range keymap {
		add(m.sty(t.Me, t.Bg).Render(fmt.Sprintf(" %-11s", k[0])) + m.sty(t.Dim, t.Bg).Render(k[1]))
	}
	out := make([]string, h)
	copy(out, lines)
	return out
}

func (m *model) pickerLines(w, h int) []string {
	t := m.th()
	lines := []string{
		m.sty(t.Active, t.Bg).Bold(true).Render(" Colour theme"),
		m.sty(t.Dim, t.Bg).Render(" j/k preview · Enter keep · Esc"),
		"",
	}
	for i, id := range m.themeIDs {
		th := m.themes[id]
		bg := t.Bg
		if i == m.pick {
			bg = t.SelBg
		}
		mark := "  "
		if id == m.prevTh {
			mark = " ●"
		}
		sw := ""
		for _, col := range []string{th.Bg, th.Active, th.Me, th.Unread} {
			sw += m.sty(col, bg).Render("█")
		}
		label := m.fit(m.sty(t.Fg, bg).Render(mark+" "+th.Label), w-6, bg)
		lines = append(lines, label+sw+m.sty("", bg).Render("  "))
	}
	out := make([]string, h)
	copy(out, lines)
	return out
}

func (m *model) helpLines(h int) []string {
	t := m.th()
	lines := []string{"", m.sty(t.Active, t.Bg).Bold(true).Render("  Keys · press ? to close"), ""}
	for _, k := range keymap {
		lines = append(lines, m.sty(t.Me, t.Bg).Render(fmt.Sprintf("  %-14s", k[0]))+m.sty(t.Fg, t.Bg).Render(k[1]))
	}
	lines = append(lines, "", m.sty(t.Dim, t.Bg).Render("  config: "+theme.ConfigPath()))
	out := make([]string, h)
	copy(out, lines)
	return out
}

func (m *model) statusBar() string {
	t := m.th()
	c := m.openChatPtr()
	unread := 0
	for _, ch := range m.chats {
		if ch.Unread > 0 {
			unread++
		}
	}
	d := m.sty(t.Dim, t.Bar)
	left := d.Render(" ["+time.Now().Format("15:04")+"] [") + m.sty(t.Me, t.Bar).Render("you") + d.Render("] ")
	if c != nil {
		left += d.Render(fmt.Sprintf("[%d:", m.indexOf(c.JID)+1)) + m.sty(t.Fg, t.Bar).Render(c.Name) + d.Render("] ")
	}
	if unread > 0 {
		chats := "chats"
		if unread == 1 {
			chats = "chat"
		}
		left += m.sty(t.Unread, t.Bar).Render(fmt.Sprintf("● %d unread %s", unread, chats))
	}
	mode := m.sty(t.ModeFg, t.Modes[m.mode]).Bold(true).Render(" " + m.mode + " ")
	left += m.pluginStatusBar(m.w - ansi.StringWidthWc(left) - ansi.StringWidthWc(mode))
	gap := m.w - ansi.StringWidthWc(left) - ansi.StringWidthWc(mode)
	if gap < 1 {
		return m.fit(left, m.w-ansi.StringWidthWc(mode), t.Bar) + mode
	}
	return left + m.sty("", t.Bar).Render(strings.Repeat(" ", gap)) + mode
}

// inputBox is the input line in a rounded border: what is being typed in the top edge, the
// keys that work in the bottom one, lit in the mode's colour while typing.
func (m *model) inputBox() string {
	t := m.th()
	title, hint, color := "Message", "i write · : commands · ? keys", t.Border
	if c := m.openChatPtr(); c != nil {
		title = "Message to " + c.Name
	} else if m.focusOn != "list" {
		hint = "h chats · : commands · ? keys"
	}
	if by := m.changedBy(); by != "" {
		title = "Changed by the plugin " + by + " · " + title
	}
	if m.maybeSent[m.openJID] {
		title = "May have arrived, check your phone · " + title
	}
	switch m.mode {
	case "INSERT":
		hint, color = "Enter send · Alt-Enter new line · Esc stop writing", t.Modes[m.mode]
	case "COMMAND":
		title, hint, color = "Command", "Tab choose · Enter run · Esc cancel", t.Modes[m.mode]
	case "SEARCH":
		title, hint, color = "Search chats", "Enter select · Esc cancel", t.Modes[m.mode]
	}
	// a draft or files fill the box, so what happened (a failed send, say) goes in the bottom edge
	hintColor := t.Dim
	if m.status != "" && (m.mode == "INSERT" || (m.mode == "NORMAL" && len(m.draft)+len(m.files) > 0)) {
		hint, hintColor = cut(m.status, m.w-6), t.Warn
	}
	line := m.sty(color, t.Bg)
	label := t.Dim
	if color != t.Border {
		label = color
	}
	title = " " + cut(title, m.w-6) + " "
	top := line.Render("╭─") + m.sty(label, t.Bg).Bold(true).Render(title) +
		line.Render(strings.Repeat("─", m.w-4-ansi.StringWidthWc(title))+"─╮")
	bottom := line.Render("╰" + strings.Repeat("─", m.w-2) + "╯")
	if hint != "" && ansi.StringWidthWc(hint) <= m.w-6 {
		hint = " " + hint + " "
		bottom = line.Render("╰"+strings.Repeat("─", m.w-3-ansi.StringWidthWc(hint))) +
			m.sty(hintColor, t.Bg).Render(hint) + line.Render("─╯")
	}
	side := line.Render("│")
	pad := m.sty("", t.Bg).Render(" ")
	var b strings.Builder
	b.WriteString(top)
	for _, row := range m.boxRows() {
		b.WriteString("\n" + side + pad + m.fit(row, m.w-4, t.Bg) + pad + side)
	}
	b.WriteString("\n" + bottom)
	return b.String()
}

// boxRows is what goes inside the box: the draft, or one line for anything else.
func (m *model) boxRows() []string {
	t := m.th()
	var chips []string
	if m.chipRows() > 0 {
		chips = []string{m.chips(m.w - 4)}
	}
	if m.mode == "COMMAND" || m.mode == "SEARCH" || (m.mode != "INSERT" && len(m.draft) == 0) {
		return append(chips, m.inputLine(m.w-4, true))
	}
	rows := m.inputRows()
	for i, row := range rows {
		prompt := "  "
		if i == 0 {
			prompt = "› "
		}
		rows[i] = m.sty(t.Active, t.Bg).Bold(true).Render(prompt) + m.sty(t.Fg, t.Bg).Render(row)
	}
	if m.mode == "INSERT" {
		rows[len(rows)-1] += m.sty(t.Bg, t.Fg).Render(" ")
	}
	return append(chips, rows...)
}

// chipRows is how many rows of the box the attached files take.
func (m *model) chipRows() int {
	if len(m.files) == 0 || m.mode == "COMMAND" || m.mode == "SEARCH" {
		return 0
	}
	return 1
}

// chips shows the attached files on one row; those that don't fit are counted.
func (m *model) chips(w int) string {
	t := m.th()
	out, used := "", 0
	for i, f := range m.files {
		more := ""
		if left := len(m.files) - i - 1; left > 0 {
			more = fmt.Sprintf("+%d more", left)
		}
		size := " " + attach.Size(f.Size) + " "
		chip := " " + cut(text.CleanLine(f.Name), max(1, min(24, w-len(size)-len(more)-2))) + size
		cw := ansi.StringWidthWc(chip) + 1
		if i > 0 && used+cw+len(more) > w {
			return out + m.sty(t.Dim, t.Bg).Render(fmt.Sprintf("+%d more", len(m.files)-i))
		}
		out += m.sty(t.Fg, t.SelBg).Render(chip) + m.sty("", t.Bg).Render(" ")
		used += cw
	}
	return out
}

// inputLine is the input on one line, exactly w cells wide: all of it in a small terminal,
// and in the box everything but a draft. There the chat's name is in the border, so the
// prompt is just an arrow.
func (m *model) inputLine(w int, inBox bool) string {
	t := m.th()
	cursor := m.sty(t.Bg, t.Fg).Render(" ")
	var s string
	switch m.mode {
	case "COMMAND":
		s = m.sty(t.Fg, t.Bg).Render(":"+text.CleanLine(string(m.cmd))) + cursor
	case "SEARCH":
		s = m.sty(t.Search, t.Bg).Render("/"+text.CleanLine(string(m.cmd))) + cursor
	default:
		s = m.sty("", t.Bg).Render(" ")
		if c := m.openChatPtr(); c != nil {
			s = m.sty(t.Active, t.Bg).Render(" [" + c.Name + "] ")
		}
		if inBox {
			s = m.sty(t.Active, t.Bg).Bold(true).Render("› ")
		} else if n := len(m.files); n > 0 {
			s += m.sty(t.Fg, t.SelBg).Render(fmt.Sprintf(" %d attached ", n)) + m.sty("", t.Bg).Render(" ")
		}
		switch {
		case m.mode == "INSERT":
			// show the tail of a long draft so the cursor stays visible
			d := text.CleanLine(string(m.draft))
			room := w - ansi.StringWidthWc(s) - 2
			if dw := ansi.StringWidthWc(d); dw > room {
				d = ansi.TruncateLeftWc(d, dw-room, "…")
			}
			s += m.sty(t.Fg, t.Bg).Render(d) + cursor
			if d == "" && m.status != "" {
				s += m.sty(t.Warn, t.Bg).Render(" " + m.status) // the box has room for it in its edge
			}
		case len(m.draft) > 0 && m.status != "":
			s += m.sty(t.Fg, t.Bg).Render(text.CleanLine(string(m.draft))) + m.sty(t.Warn, t.Bg).Render("  "+m.status)
		case len(m.draft) > 0:
			s += m.sty(t.Fg, t.Bg).Render(text.CleanLine(string(m.draft)))
		case inBox && len(m.files) > 0:
			s += m.sty(t.Dim, t.Bg).Render("press i, then Enter to send")
		case inBox && m.status == "" && m.openChatPtr() != nil:
			s += m.sty(t.Dim, t.Bg).Render("press i to write a message")
		case !inBox && m.status == "":
			s += m.sty(t.Dim, t.Bg).Render("? for keys")
		default:
			s += m.sty(t.Dim, t.Bg).Render(m.status)
		}
	}
	return m.fit(s, w, t.Bg)
}

func (m *model) loginView() string {
	t := m.th()
	var b strings.Builder
	b.WriteString(m.sty(t.Active, "").Bold(true).Render("vimsapp · link this terminal to WhatsApp") + "\n\n")
	b.WriteString("On your phone: WhatsApp → Settings → Linked devices → Link a device, then scan:\n\n")
	if m.pairCode != "" {
		b.WriteString("Or choose “Link with phone number instead” and enter: " + m.sty(t.Warn, "").Bold(true).Render(m.pairCode) + "\n\n")
	}
	if m.qr == "" {
		b.WriteString(m.sty(t.Dim, "").Render("waiting for a QR code…") + "\n")
	} else {
		b.WriteString(m.qr)
	}
	b.WriteString("\n" + m.sty(t.Dim, "").Render(m.status+"  ·  q to quit"))
	return b.String()
}

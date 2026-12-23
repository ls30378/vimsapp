package ui

import (
	"cmp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The logo is a chat bubble with a prompt and a cursor in it. Each character is one pixel:
// '#' the bubble, '>' the prompt (a hole in the bubble), '|' the cursor.
// docs/logo-*.svg are the same drawing.
var logoMark = []string{
	"................",
	".##############.",
	"################",
	"###>>####||||###",
	"####>>###||||###",
	"#####>>##||||###",
	"######>>#||||###",
	"#####>>##||||###",
	"####>>###||||###",
	"###>>####||||###",
	"################",
	".##############.",
	"..####..........",
	"..###...........",
	"..##............",
	"..#.............",
}

// The name: 'v' the pixels of "vim", 's' those of "sapp".
var logoName = []string{
	".......v...................................",
	"...........................................",
	"v...v..v..vvvv....ssss...sss...ssss...ssss.",
	"v...v..v..v.v.v..s..........s..s...s..s...s",
	"v...v..v..v.v.v...sss....ssss..s...s..s...s",
	".v.v...v..v.v.v......s..s...s..s...s..s...s",
	"..v....v..v.v.v..ssss....ssss..ssss...ssss.",
	"...............................s......s....",
	"...............................s......s....",
}

// pixels draws a picture with two pixels in each cell, one above the other. A pixel whose
// character has no colour shows bg.
func (m *model) pixels(pic []string, colors map[byte]string, bg string) []string {
	at := func(x, y int) string {
		if y < len(pic) {
			if c := colors[pic[y][x]]; c != "" {
				return c
			}
		}
		return bg
	}
	var out []string
	for y := 0; y < len(pic); y += 2 {
		var b strings.Builder
		for x := range len(pic[y]) {
			up, down := at(x, y), at(x, y+1)
			switch {
			case up == bg && down == bg:
				b.WriteString(m.sty("", bg).Render(" "))
			case up == bg:
				b.WriteString(m.sty(down, bg).Render("▄"))
			case up == down: // a full block, so the shape also shows without colours
				b.WriteString(m.sty(up, bg).Render("█"))
			default:
				b.WriteString(m.sty(up, down).Render("▀"))
			}
		}
		out = append(out, b.String())
	}
	return out
}

// welcome fills the messages' place while no chat is open: the logo with hint under it.
// What doesn't fit is left out: in a low window the bubble goes first, in a narrow one the name.
func (m *model) welcome(hint string, w, h int) []string {
	t := m.th()
	color := t.Modes["NORMAL"]
	fg := cmp.Or(t.Fg, color) // a theme may leave fg to the terminal
	mark := m.pixels(logoMark, map[byte]string{'#': color, '|': fg}, t.Bg)
	name := m.pixels(logoName, map[byte]string{'v': fg, 's': color}, t.Bg)

	var rows []string
	add := func(lines []string, width int) {
		pad := m.sty("", t.Bg).Render(strings.Repeat(" ", (w-width)/2))
		for _, l := range lines {
			rows = append(rows, pad+l)
		}
		rows = append(rows, "")
	}
	markW, nameW := len(logoMark[0]), len(logoName[0])
	left := h - 4 // the hint, the gap above it and some air
	showName := w >= nameW+2 && left >= len(name)
	if showName {
		left -= len(name) + 1
	}
	if w >= markW+2 && left >= len(mark) {
		add(mark, markW)
	}
	if showName {
		add(name, nameW)
	}
	hint = cut(hint, w)
	add([]string{m.sty(t.Dim, t.Bg).Render(hint)}, ansi.StringWidthWc(hint))
	rows = rows[:len(rows)-1]

	out := make([]string, h)
	copy(out[(h-len(rows))/2:], rows)
	return out
}

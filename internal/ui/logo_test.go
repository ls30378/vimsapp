package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWelcomeFitsAnySize(t *testing.T) {
	m, _ := startModel(t)
	for _, w := range []int{1, 2, 12, 17, 18, 44, 45, 100} {
		for _, h := range []int{1, 2, 8, 9, 11, 12, 17, 18, 40} {
			rows := m.welcome("no chat open", w, h)
			if len(rows) != h {
				t.Fatalf("%dx%d: %d rows", w, h, len(rows))
			}
			for _, r := range rows {
				if ansi.StringWidthWc(r) > w {
					t.Fatalf("%dx%d: too wide: %q", w, h, ansi.Strip(r))
				}
			}
			if w >= 12 && !strings.Contains(ansi.Strip(strings.Join(rows, "\n")), "no chat open") {
				t.Fatalf("%dx%d: the hint is missing", w, h)
			}
		}
	}
}

func TestWelcomeLeavesOutWhatDoesNotFit(t *testing.T) {
	m, _ := startModel(t)
	for _, c := range []struct{ w, h, rows int }{
		{60, 30, 16}, // bubble, name, hint and the gaps
		{60, 12, 7},  // no bubble
		{60, 6, 1},   // the hint alone
		{30, 30, 10}, // no name
		{15, 30, 1},
	} {
		first, last := -1, -1
		for i, r := range m.welcome("no chat open", c.w, c.h) {
			if strings.TrimSpace(ansi.Strip(r)) != "" {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if last-first+1 != c.rows {
			t.Errorf("%dx%d: %d rows drawn, want %d", c.w, c.h, last-first+1, c.rows)
		}
	}
}

func TestLogoShowsWithoutColours(t *testing.T) {
	m, _ := startModel(t)
	th := m.th()
	rows := m.pixels(logoMark, map[byte]string{'#': th.Active, '|': th.Fg}, th.Bg)
	if got := ansi.Strip(rows[5]); got != "▀██████████████▀" {
		t.Fatalf("the bottom of the bubble came out as %q", got)
	}
}

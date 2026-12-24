package ui

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// With VIMSAPP_DEBUG=<file>, every key, resize and frame is logged there: sizes and the
// code points of unusual characters on screen. Keys pressed while typing a message,
// command or search are logged as <text>, so no message text is recorded.
var dbg struct {
	sync.Mutex
	f    *os.File
	seen map[rune]bool
}

func init() {
	if p := os.Getenv("VIMSAPP_DEBUG"); p != "" {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			dbg.f, dbg.seen = f, map[rune]bool{}
		}
	}
}

func dlog(format string, args ...any) {
	if dbg.f == nil {
		return
	}
	dbg.Lock()
	defer dbg.Unlock()
	_, _ = fmt.Fprintf(dbg.f, time.Now().Format("15:04:05.000 ")+format+"\n", args...)
}

func debugMsg(m *model, msg tea.Msg) {
	if dbg.f == nil {
		return
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.Paste {
			dlog("key <paste> mode=%s", m.mode) // may be a message or a dropped file's name
		} else if msg.Type == tea.KeyRunes && m.mode != "NORMAL" && m.mode != "THEME" {
			dlog("key <text> mode=%s", m.mode) // typed text is never logged
		} else {
			dlog("key %q type=%d", msg.String(), msg.Type)
		}
	case tea.MouseMsg:
		dlog("mouse %v", msg)
	case tea.WindowSizeMsg:
		dlog("size %dx%d", msg.Width, msg.Height)
	case tickMsg, blinkMsg:
	default:
		dlog("msg %T", msg)
	}
}

func debugFrame(m *model, out string) {
	if dbg.f == nil || m.w == 0 {
		return
	}
	lines := strings.Split(out, "\n")
	var bad []string
	var newRunes []string
	for i, l := range lines {
		p := ansi.Strip(l)
		wc, gr := ansi.StringWidthWc(p), ansi.StringWidth(p)
		if wc != m.w || gr != m.w || strings.ContainsAny(p, "\r\t\x1b") {
			bad = append(bad, fmt.Sprintf("line %d wc=%d g=%d", i, wc, gr))
		}
		for _, r := range p {
			if r >= 0x2000 && r != 0x2502 && r != 0x2500 && r != 0x2026 && r != 0x2588 && !dbg.seen[r] {
				dbg.seen[r] = true
				newRunes = append(newRunes, fmt.Sprintf("U+%04X(wc=%d,g=%d)", r, ansi.StringWidthWc(string(r)), ansi.StringWidth(string(r))))
			}
		}
	}
	sort.Strings(newRunes)
	c := m.openChatPtr()
	group := c != nil && c.Group
	dlog("frame %dx%d lines=%d group=%v scroll=%d mode=%s list=%v info=%v bad=%v new=%v",
		m.w, m.h, len(lines), group, m.scroll, m.mode, m.cfg.ShowList, m.cfg.ShowInfo, bad, newRunes)
}

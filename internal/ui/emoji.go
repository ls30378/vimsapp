package ui

import (
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/kyokomi/emoji/v2"
	"github.com/ls30378/vimsapp/internal/text"
)

// emojiEntry is one pickable emoji: its shortcode name, the text that is sent, and the
// text that is shown (text.Clean(char), which drops the invisible emoji-style selector).
type emojiEntry struct {
	name  string
	char  string
	shown string
}

const emojiLimit = 12

var (
	emojiOnce   sync.Once
	emojiIndex  []emojiEntry
	emojiByName map[string]emojiEntry
)

// emojis lists the emoji the picker offers: only those that are a single character once
// cleaned. Sequences (skin tones, families, flags, keycaps) are left out because terminals
// disagree on their width, which is what broke the screen before (see text.go).
func emojis() []emojiEntry {
	emojiOnce.Do(func() {
		emojiByName = map[string]emojiEntry{}
		for code, ch := range emoji.CodeMap() {
			shown := text.Clean(ch)
			// only the emoji-style selector may be dropped; a version that loses a skin
			// tone or a joined part would look like a duplicate of the plain one
			if shown != strings.ReplaceAll(ch, "\ufe0f", "") {
				continue
			}
			// one character, and a width every table agrees on: brand-new emoji missing
			// from a width table would be measured 1 and drawn 2
			if utf8.RuneCountInString(shown) != 1 || ansi.StringWidthWc(shown) == 0 ||
				ansi.StringWidthWc(shown) != ansi.StringWidth(shown) {
				continue
			}
			e := emojiEntry{name: strings.Trim(code, ":"), char: ch, shown: shown}
			emojiIndex = append(emojiIndex, e)
			emojiByName[e.name] = e
		}
		sort.Slice(emojiIndex, func(i, j int) bool { return emojiIndex[i].name < emojiIndex[j].name })
	})
	return emojiIndex
}

func isEmojiNameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '+' || r == '-'
}

// emojiQuery finds a ":name" being typed at the end of the draft. Like WhatsApp it needs
// two characters after the colon, and the colon must start a word, so times (12:30) and
// links (https://) don't open the picker.
func emojiQuery(draft []rune) (start int, query string, ok bool) {
	i := len(draft) - 1
	for i >= 0 && isEmojiNameRune(draft[i]) {
		i--
	}
	if i < 0 || draft[i] != ':' || (i > 0 && draft[i-1] != ' ' && draft[i-1] != '\n') {
		return 0, "", false
	}
	q := string(draft[i+1:])
	if len(q) < 2 {
		return 0, "", false
	}
	return i, strings.ToLower(q), true
}

// matchEmoji ranks emoji for a query: exact name, then names starting with it, then a word
// inside the name starting with it (thumbs_up for "up"), then names containing it.
// Each emoji appears once, under its best-ranked name, in its emoji-style form.
func matchEmoji(q string) []emojiEntry {
	type scored struct {
		e     emojiEntry
		score int
	}
	best := map[string]scored{}
	for _, e := range emojis() {
		score := -1
		switch {
		case e.name == q:
			score = 0
		case strings.HasPrefix(e.name, q):
			score = 1
		case strings.Contains(e.name, "_"+q):
			score = 2
		case strings.Contains(e.name, q):
			score = 3
		}
		if score < 0 {
			continue
		}
		// one entry per emoji as it looks; between ❤ and ❤️ keep the emoji-style one,
		// which phones draw in colour
		b, ok := best[e.shown]
		switch {
		case !ok, score < b.score:
		case score == b.score && len(e.char) > len(b.e.char):
		case score == b.score && len(e.char) == len(b.e.char) && len(e.name) < len(b.e.name):
		default:
			continue
		}
		best[e.shown] = scored{e, score}
	}
	list := make([]scored, 0, len(best))
	for _, s := range best {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.score != b.score {
			return a.score < b.score
		}
		if len(a.e.name) != len(b.e.name) {
			return len(a.e.name) < len(b.e.name)
		}
		return a.e.name < b.e.name
	})
	out := make([]emojiEntry, 0, emojiLimit)
	for i := 0; i < len(list) && i < emojiLimit; i++ {
		out = append(out, list[i].e)
	}
	return out
}

// updateEmoji runs after every change to the draft in INSERT mode: a complete ":name:"
// is replaced at once, and a ":na" being typed opens or narrows the suggestions.
func (m *model) updateEmoji() {
	m.emoMatches = nil
	if n := len(m.draft); n > 0 && m.draft[n-1] == ':' {
		if start, q, ok := emojiQuery(m.draft[:n-1]); ok {
			emojis()
			if e, found := emojiByName[q]; found {
				m.draft = append(m.draft[:start], []rune(e.char)...)
				return
			}
		}
	}
	start, q, ok := emojiQuery(m.draft)
	if !ok || start == m.emoClosed {
		if !ok {
			m.emoClosed = -1 // the dismissed word is gone, so the next one may open again
		}
		m.emoSel, m.emoQuery = 0, ""
		return
	}
	if q != m.emoQuery || start != m.emoStart {
		m.emoSel = 0 // a new or longer word starts from the best match, like WhatsApp
	}
	m.emoMatches, m.emoStart, m.emoQuery = matchEmoji(q), start, q
	if m.emoSel >= len(m.emoMatches) {
		m.emoSel = 0
	}
}

// keyEmoji handles keys while suggestions are showing; it reports whether it used the key.
func (m *model) keyEmoji(s string) bool {
	n := len(m.emoMatches)
	if n == 0 {
		return false
	}
	switch s {
	case "tab", "right", "ctrl+n":
		m.emoSel = (m.emoSel + 1) % n
	case "shift+tab", "left", "ctrl+p":
		m.emoSel = (m.emoSel - 1 + n) % n
	case "enter":
		// make sure the ":" is still where the suggestions were made for
		if start, _, ok := emojiQuery(m.draft); !ok || start != m.emoStart {
			m.updateEmoji()
			return true
		}
		e := m.emoMatches[m.emoSel]
		m.draft = append(m.draft[:m.emoStart], []rune(e.char)...)
		m.emoMatches, m.emoSel, m.emoQuery = nil, 0, ""
	case "esc":
		m.emoClosed, m.emoMatches, m.emoSel, m.emoQuery = m.emoStart, nil, 0, ""
	default:
		return false
	}
	return true
}

// emojiBar draws the suggestions in place of the status bar, WhatsApp style: a row of
// emoji, then the highlighted one's :name:, then a key hint. When space is short the
// hint goes first, then the name; the highlighted emoji is always shown.
func (m *model) emojiBar() string {
	t := m.th()
	cellW := func(e emojiEntry) int { return ansi.StringWidthWc(e.shown) + 2 }
	room := m.w - 1
	first := 0 // scroll the row so the highlighted emoji is in view
	for first < m.emoSel {
		used := 0
		for i := first; i <= m.emoSel; i++ {
			used += cellW(m.emoMatches[i])
		}
		if used <= room {
			break
		}
		first++
	}
	s := m.sty("", t.Bar).Render(" ")
	used := 1
	for i := first; i < len(m.emoMatches); i++ {
		e := m.emoMatches[i]
		if used+cellW(e) > m.w && i != m.emoSel {
			break
		}
		bg := t.Bar
		if i == m.emoSel {
			bg = t.SelBg
		}
		s += m.sty(t.Fg, bg).Render(" " + e.shown + " ")
		used += cellW(e)
	}
	label := "  :" + m.emoMatches[m.emoSel].name + ":"
	if used+ansi.StringWidthWc(label) <= m.w {
		s += m.sty(t.Dim, t.Bar).Render(label)
		used += ansi.StringWidthWc(label)
	}
	hint := "Tab next · Enter insert · Esc close "
	if gap := m.w - used - ansi.StringWidthWc(hint); gap >= 2 {
		s += m.sty("", t.Bar).Render(strings.Repeat(" ", gap)) + m.sty(t.Dim, t.Bar).Render(hint)
	}
	return m.fit(s, m.w, t.Bar)
}

package main

import "strings"

// clean makes message text safe and predictable to draw in a terminal.
//
// Terminals and width libraries disagree on some characters, and a line the terminal
// draws wider than we measured wraps and pushes the status bars off screen. So: tabs
// become spaces, carriage returns go, and invisible characters whose width depends on
// the terminal (zero-width joiners, variation selectors, skin-tone modifiers, tags, bidi
// controls) are dropped: many terminals draw each character of an emoji sequence
// separately, while width libraries measure the sequence as one.
// Control characters are dropped too, which also stops a message from carrying escape
// sequences that the terminal would run. Flags become their country code, [AL].
func clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(s))
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case isRegional(r): // flags: terminals draw them 2 to 4 cells wide, so show the country code
			if i+1 < len(rs) && isRegional(rs[i+1]) {
				b.WriteString("[" + string(regionalLetter(r)) + string(regionalLetter(rs[i+1])) + "]")
				i++
			} else {
				b.WriteRune(regionalLetter(r))
			}
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f: // C0/C1 controls, ESC included
		case r >= 0x200b && r <= 0x200f: // zero-width space/joiners, LRM/RLM
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069: // bidi embeddings and isolates
		case r == 0x2060, r == 0xfeff: // word joiner, BOM
		case r >= 0xfe00 && r <= 0xfe0f: // variation selectors
		case r >= 0x1f3fb && r <= 0x1f3ff: // skin-tone modifiers: ✌🏻 is drawn 3 cells wide but measured as 1
		case r >= 0xe0000 && r <= 0xe007f: // tag characters (subdivision flags)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func regionalLetter(r rune) rune { return 'A' + (r - 0x1f1e6) }

// cleanLine is clean for text that must stay on one line, such as names.
func cleanLine(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(clean(s), "\n", " "))
}

package ui

import (
	"math/rand"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Messages come from other people: no mix of characters may crash the drawing or bend a line.
func TestFitSurvivesAnyMixOfCharacters(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	odd := []rune("a 漢😂\u094d\u0915\u0937\u1100\u1161\u11a8\u0301\u20e3\u0e33")
	rng := rand.New(rand.NewSource(1))
	for range 3000 {
		s := make([]rune, 1+rng.Intn(40))
		for i := range s {
			s[i] = odd[rng.Intn(len(odd))]
		}
		w := 1 + rng.Intn(20)
		if got := ansi.StringWidthWc(m.fit(string(s), w, "")); got != w {
			t.Fatalf("%q in %d cells came out %d wide", string(s), w, got)
		}
		m.w, m.chats[0].Name = 30+w, string(s)
		_ = m.inputBox() // the name is in the border
	}
}

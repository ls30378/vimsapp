package theme

import (
	"encoding/json"
	"testing"
)

func TestCustomThemeFromConfig(t *testing.T) {
	cfg := &Config{Themes: map[string]json.RawMessage{}}
	cfg.Themes["mine"] = []byte(`{"base":"gruvbox","active":"#ff0000"}`)
	themes, order, err := cfg.LoadThemes()
	if err != nil {
		t.Fatal(err)
	}
	if themes["mine"].Active != "#ff0000" || themes["mine"].Bg != Builtin["gruvbox"].Bg || order[len(order)-1] != "mine" {
		t.Fatalf("custom theme not merged: %+v", themes["mine"])
	}
}

func TestCustomThemeWithoutNickColours(t *testing.T) {
	cfg := &Config{Themes: map[string]json.RawMessage{"bare": []byte(`{"nicks":[]}`)}}
	themes, _, err := cfg.LoadThemes()
	if err != nil {
		t.Fatal(err)
	}
	if len(themes["bare"].Nicks) == 0 {
		t.Fatal("empty nicks should fall back to the base theme")
	}
}

func TestMyBubble(t *testing.T) {
	for id, th := range Builtin {
		if got := th.MyBubble(); len(got) != 7 || got == th.Bg || got == th.Bar {
			t.Errorf("%s: %q", id, got)
		}
	}
	if got := (Theme{Me: "#ff0000", Bg: "#000000"}).MyBubble(); got != "#3f0000" {
		t.Errorf("got %q", got)
	}
	for _, me := range []string{"", "2", "#zzzzzz"} {
		if got := (Theme{Me: me, Bg: "#000000", SelBg: "#111111"}).MyBubble(); got != "#111111" {
			t.Errorf("%q gave %q", me, got)
		}
	}
}

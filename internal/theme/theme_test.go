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

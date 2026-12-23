package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Theme is a colour scheme. Every field is a hex colour except Label.
type Theme struct {
	Label  string            `json:"label"`
	Bg     string            `json:"bg"`
	Panel  string            `json:"panel"`
	Bar    string            `json:"bar"`
	Fg     string            `json:"fg"`
	Dim    string            `json:"dim"`
	Faint  string            `json:"faint"`
	Border string            `json:"border"`
	Active string            `json:"active"`
	SelBg  string            `json:"sel_bg"`
	OpenBg string            `json:"open_bg"`
	Me     string            `json:"me"`
	Unread string            `json:"unread"`
	Warn   string            `json:"warn"`
	Search string            `json:"search"`
	Modes  map[string]string `json:"modes"`
	ModeFg string            `json:"mode_fg"`
	Nicks  []string          `json:"nicks"`
}

func modes(normal, insert, command, search, theme string) map[string]string {
	return map[string]string{"NORMAL": normal, "INSERT": insert, "COMMAND": command, "SEARCH": search, "THEME": theme}
}

var Builtin = map[string]Theme{
	"whatsapp":   {Label: "WhatsApp dark", Bg: "#0b141a", Panel: "#111b21", Bar: "#202c33", Fg: "#e9edef", Dim: "#8696a0", Faint: "#3b4a54", Border: "#2a3942", Active: "#25d366", SelBg: "#2a3942", OpenBg: "#16222a", Me: "#25d366", Unread: "#25d366", Warn: "#ffd279", Search: "#53bdeb", Modes: modes("#53bdeb", "#25d366", "#ffd279", "#a5b2f7", "#ff8a8c"), ModeFg: "#0b141a", Nicks: []string{"#53bdeb", "#ff8a8c", "#ffd279", "#a5b2f7", "#e26ab6", "#7ddfc3"}},
	"tokyonight": {Label: "Tokyo Night", Bg: "#1a1b26", Panel: "#16161e", Bar: "#24283b", Fg: "#c0caf5", Dim: "#8b93c4", Faint: "#565f89", Border: "#3b4261", Active: "#7aa2f7", SelBg: "#283457", OpenBg: "#1f2335", Me: "#9ece6a", Unread: "#9ece6a", Warn: "#e0af68", Search: "#bb9af7", Modes: modes("#7aa2f7", "#9ece6a", "#e0af68", "#bb9af7", "#f7768e"), ModeFg: "#1a1b26", Nicks: []string{"#7dcfff", "#ff9e64", "#bb9af7", "#e0af68", "#f7768e", "#73daca"}},
	"gruvbox":    {Label: "Gruvbox", Bg: "#282828", Panel: "#1d2021", Bar: "#3c3836", Fg: "#ebdbb2", Dim: "#a89984", Faint: "#665c54", Border: "#504945", Active: "#fabd2f", SelBg: "#504945", OpenBg: "#32302f", Me: "#b8bb26", Unread: "#fe8019", Warn: "#fabd2f", Search: "#d3869b", Modes: modes("#83a598", "#b8bb26", "#fabd2f", "#d3869b", "#fe8019"), ModeFg: "#1d2021", Nicks: []string{"#83a598", "#fe8019", "#d3869b", "#8ec07c", "#fabd2f", "#fb4934"}},
	"nord":       {Label: "Nord", Bg: "#2e3440", Panel: "#272c36", Bar: "#3b4252", Fg: "#eceff4", Dim: "#a7b1c2", Faint: "#4c566a", Border: "#434c5e", Active: "#88c0d0", SelBg: "#434c5e", OpenBg: "#353c4a", Me: "#a3be8c", Unread: "#ebcb8b", Warn: "#ebcb8b", Search: "#b48ead", Modes: modes("#81a1c1", "#a3be8c", "#ebcb8b", "#b48ead", "#d08770"), ModeFg: "#2e3440", Nicks: []string{"#88c0d0", "#d08770", "#b48ead", "#ebcb8b", "#bf616a", "#8fbcbb"}},
	"rosepine":   {Label: "Rosé Pine", Bg: "#191724", Panel: "#1f1d2e", Bar: "#26233a", Fg: "#e0def4", Dim: "#908caa", Faint: "#403d52", Border: "#403d52", Active: "#c4a7e7", SelBg: "#403d52", OpenBg: "#21202e", Me: "#9ccfd8", Unread: "#f6c177", Warn: "#f6c177", Search: "#ebbcba", Modes: modes("#c4a7e7", "#9ccfd8", "#f6c177", "#ebbcba", "#eb6f92"), ModeFg: "#191724", Nicks: []string{"#ebbcba", "#f6c177", "#eb6f92", "#c4a7e7"}},
	"catppuccin": {Label: "Catppuccin Mocha", Bg: "#1e1e2e", Panel: "#181825", Bar: "#313244", Fg: "#cdd6f4", Dim: "#a6adc8", Faint: "#6c7086", Border: "#45475a", Active: "#cba6f7", SelBg: "#45475a", OpenBg: "#2a2b3d", Me: "#a6e3a1", Unread: "#fab387", Warn: "#f9e2af", Search: "#f5c2e7", Modes: modes("#89b4fa", "#a6e3a1", "#f9e2af", "#f5c2e7", "#fab387"), ModeFg: "#11111b", Nicks: []string{"#89b4fa", "#fab387", "#f5c2e7", "#94e2d5", "#f9e2af", "#f38ba8"}},
	"latte":      {Label: "Latte (light)", Bg: "#eff1f5", Panel: "#e6e9ef", Bar: "#dce0e8", Fg: "#4c4f69", Dim: "#5c5f77", Faint: "#9ca0b0", Border: "#bcc0cc", Active: "#7029d6", SelBg: "#ccd0da", OpenBg: "#e6e9ef", Me: "#2f7d1f", Unread: "#c2410c", Warn: "#a35a00", Search: "#b4237a", Modes: modes("#1e66f5", "#2f7d1f", "#a35a00", "#b4237a", "#7029d6"), ModeFg: "#ffffff", Nicks: []string{"#1e66f5", "#c2410c", "#b4237a", "#0e7490", "#7029d6", "#a35a00"}},
}

// Order is the order T and the picker cycle through; custom themes follow, sorted.
var Order = []string{"whatsapp", "tokyonight", "gruvbox", "nord", "rosepine", "catppuccin", "latte"}

// Config lives at ~/.config/vimsapp/config.json and is rewritten when the theme or panels change.
type Config struct {
	Theme    string `json:"theme"`
	ShowList bool   `json:"show_list"`
	ShowInfo bool   `json:"show_info"`
	Bubbles  bool   `json:"bubbles"` // messages as bubbles, mine on the right
	Preview  bool   `json:"preview"` // the last message under each chat's name
	Notify   bool   `json:"notify"`  // desktop notifications for new messages
	// after quitting, go on without a screen: receive messages and notify
	Background bool                       `json:"background"`
	Themes     map[string]json.RawMessage `json:"themes,omitempty"`

	Path string `json:"-"` // where the config is read from and saved to
}

func ConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "vimsapp", "config.json")
}

func LoadConfig() (*Config, error) {
	c := &Config{Theme: "whatsapp", ShowList: true, ShowInfo: true, Notify: true, Path: ConfigPath()}
	b, err := os.ReadFile(c.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, c.Save()
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	// write then rename, so a crash mid-write can't leave a config that stops startup
	tmp := c.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.Path)
}

// Themes returns built-in themes plus the user's own. A custom theme starts as a copy of
// its "base" (default whatsapp), so it only needs the colours it changes.
func (c *Config) LoadThemes() (map[string]Theme, []string, error) {
	out := map[string]Theme{}
	for k, v := range Builtin {
		out[k] = v
	}
	order := append([]string{}, Order...)
	var custom []string
	for id, raw := range c.Themes {
		t, err := Custom(raw)
		if err != nil {
			return nil, nil, err
		}
		if t.Label == "" {
			t.Label = id
		}
		if _, exists := Builtin[id]; !exists {
			custom = append(custom, id)
		}
		out[id] = t
	}
	sort.Strings(custom)
	return out, append(order, custom...), nil
}

// Custom reads a theme that lists only what differs from its "base".
func Custom(raw json.RawMessage) (Theme, error) {
	var head struct {
		Base string `json:"base"`
	}
	_ = json.Unmarshal(raw, &head)
	base, ok := Builtin[head.Base]
	if !ok {
		base = Builtin["whatsapp"]
	}
	t := base
	t.Label, t.Nicks, t.Modes = "", nil, map[string]string{} // not shared with the base
	if err := json.Unmarshal(raw, &t); err != nil {
		return t, err
	}
	if len(t.Nicks) == 0 {
		t.Nicks = base.Nicks
	}
	if t.Modes == nil { // the theme says null
		t.Modes = map[string]string{}
	}
	for k, v := range base.Modes {
		if t.Modes[k] == "" {
			t.Modes[k] = v
		}
	}
	return t, nil
}

var hexRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Check reports a colour that isn't written as #rrggbb.
func (t Theme) Check() error {
	all := append([]string{t.Bg, t.Panel, t.Bar, t.Fg, t.Dim, t.Faint, t.Border, t.Active, t.SelBg, t.OpenBg, t.Me, t.Unread, t.Warn, t.Search, t.ModeFg}, t.Nicks...)
	for _, c := range t.Modes {
		all = append(all, c)
	}
	if len(all) > 100 {
		return errors.New("too many colours")
	}
	for _, c := range all {
		if !hexRE.MatchString(c) {
			return fmt.Errorf("a colour is written as #rrggbb, not %.20q", c)
		}
	}
	return nil
}

// MyBubble is the background of my messages: a hint of the colour my name has. A theme with
// colours not written as #rrggbb gets its selection background.
func (t Theme) MyBubble() string {
	var me, bg [3]int
	if len(t.Me) != 7 || len(t.Bg) != 7 {
		return t.SelBg
	}
	for s, c := range map[string]*[3]int{t.Me: &me, t.Bg: &bg} {
		if _, err := fmt.Sscanf(s, "#%02x%02x%02x", &c[0], &c[1], &c[2]); err != nil {
			return t.SelBg
		}
	}
	for i := range bg {
		bg[i] += (me[i] - bg[i]) / 4
	}
	return fmt.Sprintf("#%02x%02x%02x", bg[0], bg[1], bg[2])
}

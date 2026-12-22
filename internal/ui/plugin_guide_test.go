package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/theme"
)

// guide returns docs/plugins.md and the code in it, in one language.
func guide(t *testing.T, lang string) (all string, code []string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "plugins.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile("(?s)```"+lang+"\n(.*?)```").FindAllStringSubmatch(string(b), -1) {
		code = append(code, m[1])
	}
	return string(b), code
}

func TestTheFirstPluginOfTheGuide(t *testing.T) {
	t.Parallel()
	_, manifests := guide(t, "json")
	_, code := guide(t, "lua")
	if n := strings.Count(code[0], "\n"); n > 10 {
		t.Errorf("it has %d lines", n)
	}
	dir := t.TempDir()
	d := filepath.Join(dir, "plugins", "hello")
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	for f, s := range map[string]string{"plugin.json": manifests[0], "init.lua": code[0]} {
		if err := os.WriteFile(filepath.Join(d, f), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := newPluginModel(t, dir)
	p.command("plugin enable hello")
	p.press("y")
	p.until("the command", func() bool { return len(p.plug.cmds) == 1 })
	p.command("hello")
	p.until("the greeting", p.says("hello you, number 1"))
	p.command("hello Ana")
	p.until("the greeting", p.says("hello Ana, number 2"))
}

func TestTheExamplesOfTheGuide(t *testing.T) {
	t.Parallel()
	_, code := guide(t, "lua")
	dir := t.TempDir()
	addPlugin(t, dir, "my-themes", `"messages.read","net:api.github.com"`, strings.Join(code[1:], "\n"))
	setSettings(t, dir, "my-themes", `{"greeting":"good day"}`)
	p := newPluginModel(t, dir)
	p.command("plugin enable my-themes")
	p.press("y")
	p.until("all of them", func() bool { return len(p.plug.cmds) == 3 && len(p.plug.keys) == 1 && len(p.plug.events) == 1 })
	p.command("colo my-themes/mint")
	if p.th().Active != "#7fc8a0" {
		t.Fatal(p.status)
	}
	p.command("greeting")
	p.until("the greeting", p.says("good day"))
	setSettings(t, dir, "my-themes", `{`)
	p.command("greeting")
	p.until("the problem", p.says("my settings can't be read: "))
	p.press("esc", " ", "p", "c")
	p.until("the count", p.says("my-themes: 1"))
	p.press("esc", " ", "p", "c")
	p.until("the count", p.says("my-themes: 2"))
	p.chats[0].Msgs[1].Text = "WHERE ARE YOU?"
	p.command("shout")
	p.until("the mark", func() bool { return len(p.plug.marks) == 1 })
	p.press("esc", "i")
	typeText(p.model, "no idea (shrug)")
	p.press("enter")
	p.until("the change", p.says("changed by the plugin"))
	if s := string(p.draft); s != `no idea ¯\_(ツ)_/¯` {
		t.Fatal(s)
	}
	if s, _ := p.plug.mgr.Status("my-themes"); s.State != plugin.Running {
		t.Fatal(s)
	}
}

func TestTheGuideHasAllFunctionsAndEvents(t *testing.T) {
	t.Parallel()
	all, _ := guide(t, "lua")
	var got []string
	for _, m := range regexp.MustCompile("(?m)^#### `vimsapp\\.([a-z.]+)\\(").FindAllStringSubmatch(all, -1) {
		got = append(got, m[1])
	}
	slices.Sort(got)
	p := newPluginModel(t, t.TempDir())
	if want := p.plug.mgr.Funcs(); !slices.Equal(got, want) {
		t.Errorf("the guide has %v, plugins have %v", got, want)
	}
	for _, e := range []string{evStarted, evChatOpened, evMessage, evDraft, evQuitting} {
		if !strings.Contains(all, "\n| `"+e+"` |") {
			t.Errorf("the event %s is missing", e)
		}
	}
	for _, id := range theme.Order {
		if !strings.Contains(all, "`"+id+"`") {
			t.Errorf("the theme %s is missing", id)
		}
	}
	for _, c := range markColors {
		if !strings.Contains(all, "`"+c+"`") {
			t.Errorf("the colour %s is missing", c)
		}
	}
	for _, m := range regexp.MustCompile(`\]\(#([a-z-]+)\)`).FindAllStringSubmatch(all, -1) {
		if !slices.ContainsFunc(strings.Split(all, "\n"), func(l string) bool {
			h, ok := strings.CutPrefix(l, "## ")
			return ok && strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(h), ".", ""), " ", "-") == m[1]
		}) {
			t.Errorf("no heading for #%s", m[1])
		}
	}
	if p.commandFree("not") == nil {
		t.Error(":not is free, unlike the guide says")
	}
}

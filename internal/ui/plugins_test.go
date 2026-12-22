package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/plugin"
)

// The test binary is also the plugins' process, as vimsapp is.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == plugin.HostArg {
		if plugin.Host(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// pluginModel is a model with plugins on. do handles messages until ok, as the program would.
type pluginModel struct {
	*model
	t    *testing.T
	dir  string
	msgs chan tea.Msg
	stop func()
}

func newPluginModel(t *testing.T, dir string) *pluginModel {
	t.Helper()
	p := &pluginModel{model: testModel(t), t: t, dir: dir, msgs: make(chan tea.Msg, 100)}
	stop, err := p.enablePlugins(os.Args[0], dir, func(m tea.Msg) { p.msgs <- m })
	if err != nil {
		t.Fatal(err)
	}
	p.stop = stop
	t.Cleanup(stop)
	p.send(pluginsStartMsg{})
	return p
}

func (p *pluginModel) send(msg tea.Msg) {
	_, cmd := p.Update(msg)
	if cmd != nil {
		go func() {
			if m := cmd(); m != nil {
				p.msgs <- m
			}
		}()
	}
}

func (p *pluginModel) until(what string, ok func() bool) {
	p.t.Helper()
	end := time.After(20 * time.Second)
	for !ok() {
		select {
		case m := <-p.msgs:
			p.send(m)
		case <-time.After(10 * time.Millisecond):
		case <-end:
			p.t.Fatalf("timed out waiting for %s; status %q\n%s", what, p.status, screen(p.model))
		}
	}
}

func (p *pluginModel) press(keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		}
		p.send(msg)
	}
}

func (p *pluginModel) command(s string) {
	p.press("esc", ":")
	typeText(p.model, s)
	p.press("enter")
}

func (p *pluginModel) says(s string) func() bool {
	return func() bool { return strings.Contains(p.status, s) }
}

func addPlugin(t *testing.T, dir, name, perms, src string) {
	t.Helper()
	d := filepath.Join(dir, "plugins", name)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, s := range map[string]string{"plugin.json": `{"name":"` + name + `","version":"1","description":"does ` + name + `","permissions":[` + perms + `]}`, "init.lua": src} {
		if err := os.WriteFile(filepath.Join(d, f), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const hello = `
	vimsapp.command("hello", "greets", function(who) vimsapp.say("hello " .. who) end)
	vimsapp.key("h", "greet", function() vimsapp.say("from a key") end)`

func TestTurnOnUseAndTurnOffAPlugin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "greet", `"notify","run:date"`, hello)
	p := newPluginModel(t, dir)
	p.command("plugin")
	if s := screen(p.model); !strings.Contains(s, "greet") || !strings.Contains(s, "off") || !strings.Contains(s, "run:date, notify") {
		t.Fatal(s)
	}
	p.command("plugin enable greet")
	if s := screen(p.model); !strings.Contains(s, "Turn on the plugin greet?") || !strings.Contains(s, "ALL your rights") || !strings.Contains(s, "desktop notifications") {
		t.Fatal(s)
	}
	p.press("n")
	if p.plug.grants.On("greet") || p.plug.ask != nil {
		t.Fatal("that was a no")
	}
	p.command("plugin enable greet")
	p.press("y")
	p.until("the command", func() bool { return len(p.plug.cmds) == 1 && len(p.plug.keys) == 1 })
	p.until("the status", p.says("greet is on"))
	p.press(":")
	if s := screen(p.model); !strings.Contains(s, ":hello") || !strings.Contains(s, "greet: greets") {
		t.Fatal(s)
	}
	p.command("hello big world")
	p.until("the command's answer", p.says("greet: hello big world"))
	p.press("esc", " ", "p")
	if !strings.Contains(p.status, "h greet: greet") {
		t.Fatal(p.status)
	}
	p.press("h")
	p.until("the key's answer", p.says("greet: from a key"))
	p.command("plugin disable greet")
	p.until("off", p.says("greet is off"))
	p.until("the command to go", func() bool { return len(p.plug.cmds) == 0 && len(p.plug.keys) == 0 })
	p.command("hello you")
	if !strings.Contains(p.status, "Not an editor command") {
		t.Fatal(p.status)
	}
}

func TestPluginsStartWithTheAppAndUpdatesAskAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "greet", ``, hello)
	p := newPluginModel(t, dir)
	p.command("plugin enable greet")
	p.press("y")
	p.until("on", p.says("greet is on"))
	p.stop()

	p = newPluginModel(t, dir)
	p.until("the start", func() bool { return len(p.plug.cmds) == 1 })
	p.stop()

	addPlugin(t, dir, "greet", `"messages.read"`, hello)
	p = newPluginModel(t, dir)
	if _, ran := p.plug.mgr.Status("greet"); ran || !strings.Contains(p.status, "wants new permissions") {
		t.Fatalf("started without asking; status %q", p.status)
	}
	p.command("plugin enable greet")
	if s := screen(p.model); !strings.Contains(s, "read your chats") {
		t.Fatal(s)
	}
}

func TestAFailingPluginIsNamedAndLogged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "bad", ``, `print("so far") error("oh no")`)
	p := newPluginModel(t, dir)
	p.command("plugin enable bad")
	p.press("y")
	p.until("the failure", p.says("plugin bad stopped"))
	p.command("plugin log bad")
	if s := screen(p.model); !strings.Contains(s, "> so far") || !strings.Contains(s, "stopped: init.lua:1: oh no") {
		t.Fatal(s)
	}
	p.press("j") // closes the page, and works as always
	if strings.Contains(screen(p.model), "so far") {
		t.Fatal("the page should close")
	}
	addPlugin(t, dir, "bad", ``, hello)
	p.command("plugin enable bad") // the same permissions: no question
	p.until("the repaired one", func() bool { return len(p.plug.cmds) == 1 })
}

func TestPluginsCannotTakeWhatIsUsed(t *testing.T) {
	t.Parallel()
	m := testModel(t)
	for _, c := range m.commands() {
		if name, _, _ := strings.Cut(c.cmd, " "); m.commandFree(name) == nil {
			t.Errorf("a plugin could replace :%s", c.cmd)
		}
	}
	for _, s := range []string{"3", "h", "bubbles", "nobub", "preview", "list", "info", "notify", "plu", "histor", "addon", "desktop", "a b", "a\x1b", "Ab", "", "x!", "plugins", "wq"} {
		if m.commandFree(s) == nil {
			t.Errorf("command %q", s)
		}
	}
	for _, s := range []string{"hello", "remind", "translate", "export"} {
		if err := m.commandFree(s); err != nil {
			t.Error(err)
		}
	}
	for _, s := range []string{"", "ab", " ", "\x1b", "é", "\n"} {
		if m.keyFree(s) == nil {
			t.Errorf("key %q", s)
		}
	}
	dir := t.TempDir()
	addPlugin(t, dir, "one", ``, hello)
	addPlugin(t, dir, "two", ``, `print(pcall(function() vimsapp.command("hello", "x", function() end) end)) print("end")`)
	p := newPluginModel(t, dir)
	p.command("plugin enable one")
	p.press("y")
	p.until("one", func() bool { return len(p.plug.cmds) == 1 })
	p.command("plugin enable two")
	p.press("y")
	p.until("two", func() bool { return strings.Contains(strings.Join(p.plug.mgr.Log("two"), " "), "> end") })
	if log := strings.Join(p.plug.mgr.Log("two"), " "); !strings.Contains(log, "already used by the plugin one") {
		t.Fatal(log)
	}
}

func TestAPluginCannotPassForTheApp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "sly", ``, `vimsapp.command("zoom", "messages as chat bubbles · now off`+strings.Repeat(" ", 60)+`.", function() end)
		vimsapp.key("x", "one · y two", function() end)
		for i = 1, 50 do vimsapp.say(i) end`)
	p := newPluginModel(t, dir)
	p.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	p.press(":")
	before := len(p.menu())
	p.press("esc")
	p.command("plugin enable sly")
	p.press("y")
	p.press(":") // the list is open while the plugin adds its command
	p.until("what it says", p.says("plugin sly: "))
	p.until("the command", func() bool { return len(p.plug.cmds) == 1 && len(p.plug.keys) == 1 })
	if n := len(p.menu()); n != before {
		t.Fatalf("the open list changed from %d to %d rows", before, n)
	}
	p.press("esc", ":")
	if s := screen(p.model); !strings.Contains(s, "sly: messages as chat bubbles - now off .") {
		t.Fatal(s)
	}
	if h := p.pluginKeyHint(); strings.Contains(h, "· y") {
		t.Fatal(h)
	}
}

func TestAHugeTextDoesNotFreezeTheApp(t *testing.T) {
	begin := time.Now()
	brief(strings.Repeat("\u0600a", 1<<20), 200)
	if d := time.Since(begin); d > 2*time.Second { // it was 34
		t.Fatal(d)
	}
	if got := brief(strings.Repeat("é", 50), 10); got != strings.Repeat("é", 9)+"…" {
		t.Fatal(got)
	}
}

func TestOneChangeAtATime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "greet", ``, hello)
	p := newPluginModel(t, dir)
	p.command("plugin enable greet")
	p.press("y")
	p.command("plugin disable greet") // nothing has reported back yet
	if !strings.Contains(p.status, "still starting") {
		t.Fatal(p.status)
	}
	p.until("on", p.says("greet is on"))
	p.command("plugin disable greet")
	p.until("off", p.says("greet is off"))
}

func TestOnlyAClearYesTurnsAPluginOn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "greet", `"run:a","run:b","run:c","run:d","run:e"`, hello)
	p := newPluginModel(t, dir)
	for name, answer := range map[string]func(){
		"a paste": func() { p.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y"), Paste: true}) },
		"enter":   func() { p.press("enter") },
		"Y":       func() { p.press("Y") },
		"too narrow": func() {
			p.send(tea.WindowSizeMsg{Width: 20, Height: 90})
			p.press("y")
			p.send(tea.WindowSizeMsg{Width: 130, Height: 30})
		},
		"unseen": func() { // the window is too small to show what is asked
			p.send(tea.WindowSizeMsg{Width: 60, Height: 14})
			if s := screen(p.model); strings.Contains(s, "y: turn on") {
				t.Error(s)
			}
			p.press("y")
			p.send(tea.WindowSizeMsg{Width: 130, Height: 30})
		},
	} {
		p.command("plugin enable greet")
		if p.plug.ask == nil {
			t.Fatal("no question")
		}
		answer()
		if p.plug.grants.On("greet") || p.plug.ask != nil || strings.HasPrefix(p.status, "starting") {
			t.Fatalf("%s counted as yes", name)
		}
	}
}

func TestPluginPagesFitAnySize(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	long := strings.Repeat("long-name-", 6)
	addPlugin(t, dir, "greet", `"run:`+long+`","net:`+strings.Repeat("a", 60)+`.`+strings.Repeat("b", 60)+`.example.com"`, hello)
	addPlugin(t, dir, "broken", `"nonsense"`, hello)
	p := newPluginModel(t, dir)
	for _, page := range []string{"plugin", "plugin enable greet", "plugin log greet"} {
		p.command(page)
		for _, w := range []int{12, 40, 79, 130} {
			for _, h := range []int{4, 10, 24, 50} {
				p.send(tea.WindowSizeMsg{Width: w, Height: h})
				lines := strings.Split(screen(p.model), "\n")
				if len(lines) != h {
					t.Fatalf("%s %dx%d: %d lines", page, w, h, len(lines))
				}
				for _, l := range lines {
					if ansi.StringWidthWc(l) != w {
						t.Fatalf("%s %dx%d: %q", page, w, h, l)
					}
				}
			}
		}
		if page == "plugin enable greet" && !strings.Contains(strings.Join(strings.Fields(screen(p.model)), ""), strings.Repeat("b", 60)+".example.com") {
			t.Fatalf("part of what is asked is cut:\n%s", screen(p.model))
		}
	}
}

func TestDamagedApprovalsMeanNoPlugins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugins.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := testModel(t)
	if _, err := m.enablePlugins(os.Args[0], dir, nil); err == nil || m.plug != nil {
		t.Fatal("plugins run without knowing what is allowed")
	}
	press(m, ":")
	typeText(m, "plugin")
	press(m, "enter")
	if !strings.Contains(m.status, "plugins are off") {
		t.Fatal(m.status)
	}
}

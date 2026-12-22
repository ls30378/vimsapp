package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ls30378/vimsapp/internal/plugin"
)

// newExample is a model with one of the plugins in /plugins, and with settings for it.
func newExample(t *testing.T, name, settings string) (p *pluginModel, dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "plugins", name), os.DirFS(filepath.Join("..", "..", "plugins", name))); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		setSettings(t, dir, name, settings)
	}
	p = newPluginModel(t, dir)
	if _, ran := p.plug.mgr.Status(name); ran || p.plug.grants.On(name) {
		t.Fatal("it is on without a yes")
	}
	p.command("plugin enable " + name)
	p.press("y")
	p.until("the plugin", p.says(name+" is on"))
	return p, dir
}

func setSettings(t *testing.T, dir, name, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "plugin-settings"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-settings", name+".json"), []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestThereAreNoOtherExamples(t *testing.T) {
	good, bad := plugin.Find(filepath.Join("..", "..", "plugins"))
	if len(good) != 2 || len(bad) != 0 { // a new one needs a test here
		t.Fatal(good, bad)
	}
}

func TestThemeExample(t *testing.T) {
	t.Parallel()
	p, _ := newExample(t, "theme-example", "")
	p.until("the theme", func() bool { return len(p.plug.themes) == 1 })
	p.command("colo theme-example/evergreen")
	if th := p.th(); th.Bg != "#1b2420" || th.Modes["THEME"] != "#7fb4c8" || len(th.Nicks) != 6 {
		t.Fatalf("%s: %+v", p.status, th)
	}
	if s, _ := p.plug.mgr.Status("theme-example"); s.State != plugin.Running {
		t.Fatal(s)
	}
}

func TestQuickReplies(t *testing.T) {
	t.Parallel()
	p, dir := newExample(t, "quick-replies", `{"replies":{"omw":"On my way!","pct":"100% %1","bad":7,"on my way":"x"}}`)
	p.until("it to listen", func() bool { return len(p.plug.events) == 1 && len(p.plug.cmds) == 1 })
	expand := func(typed, want string) {
		t.Helper()
		p.press("esc", "i")
		p.setDraft("")
		p.draftEdited() // as after Ctrl-u
		typeText(p.model, typed)
		p.press("enter")
		p.until("the answer", func() bool { return p.plug.asking == nil })
		if want == typed { // it goes out as it is
			if len(p.draft) != 0 || p.changedBy() != "" {
				t.Fatalf("%q became %q", typed, string(p.draft))
			}
			return
		}
		if string(p.draft) != want || !strings.Contains(p.status, "changed by the plugin quick-replies · Enter sends it") {
			t.Fatalf("%q became %q: %s", typed, string(p.draft), p.status)
		}
	}
	expand(";omw", "On my way!")
	expand("ok ;omw ;omw, see you", "ok On my way! On my way!, see you")
	expand(";pct", "100% %1")
	expand(";nobody knows ;bad", ";nobody knows ;bad")
	expand("https://example.com/a;omw", "https://example.com/a;omw")
	expand(";nobody and ;omw", ";nobody and On my way!")
	p.command("replies")
	p.until("the names", p.says(": ;omw ;pct"))
	setSettings(t, dir, "quick-replies", `{"replies":{"omw":"Soon"}}`)
	expand(";omw", "Soon")
	setSettings(t, dir, "quick-replies", `{}`)
	expand(";omw", ";omw")
	p.command("replies")
	p.until("the hint", p.says("none yet"))

	setSettings(t, dir, "quick-replies", `{`)
	p.press("esc", "i")
	p.setDraft("")
	p.draftEdited()
	typeText(p.model, ";omw")
	p.press("enter")
	p.until("the reason", p.says("not sent: plugin quick-replies"))
	if string(p.draft) != ";omw" {
		t.Fatalf("the text became %q", string(p.draft))
	}
}

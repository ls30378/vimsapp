package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/theme"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// turnOn installs a plugin and turns it on.
func turnOn(t *testing.T, perms, src string) *pluginModel {
	t.Helper()
	dir := t.TempDir()
	addPlugin(t, dir, "ev", perms, src)
	p := newPluginModel(t, dir)
	p.send(tea.WindowSizeMsg{Width: 130, Height: 30})
	p.command("plugin enable ev")
	p.press("y")
	p.until("on", func() bool { return !p.plug.busy["ev"] })
	return p
}

func (p *pluginModel) bar(s string) func() bool {
	return func() bool { return strings.Contains(screen(p.model), "[ev "+s+"]") }
}

const showEvents = `
	vimsapp.on("started", function() vimsapp.status("started") end)
	vimsapp.on("chat_opened", function(c) vimsapp.status("open " .. (c and c.name or "?")) end)
`

func TestEvents(t *testing.T) {
	t.Parallel()
	p := turnOn(t, `"messages.read"`, `local n = 0
		vimsapp.on("started", function() vimsapp.status("started") end)
		vimsapp.on("chat_opened", function(c) vimsapp.status("open " .. (c and c.name or "? after " .. n)) end)
		vimsapp.on("message", function(m) n = n + 1 vimsapp.status(m.chat.name .. " " .. m.sender .. " " .. m.text) end)`)
	p.until("started", p.bar("started"))
	p.openChat("fam@g.us")
	p.until("the chat", p.bar("open Family"))
	p.send(whatsapp.NewMsg{M: store.Msg{Chat: "fam@g.us", ID: "new1", SenderName: "Mom", TS: time.Now(), Text: "soup"}})
	p.until("the message", p.bar("Family Mom soup"))
	if err := p.plug.grants.Disable("ev"); err != nil { // the plugin itself still runs
		t.Fatal(err)
	}
	p.send(whatsapp.NewMsg{M: store.Msg{Chat: "fam@g.us", ID: "new2", SenderName: "Mom", TS: time.Now(), Text: "secret"}})
	p.openChat("ana@s.whatsapp.net")
	p.until("the event without the chat, and no second message", p.bar("open ? after 1"))
}

func TestEventsWithoutPermission(t *testing.T) {
	t.Parallel()
	p := turnOn(t, ``, showEvents)
	p.until("started", p.bar("started"))
	p.openChat("fam@g.us")
	p.until("the event without the chat", p.bar("open ?"))

	p = turnOn(t, ``, `vimsapp.on("message", function() end)`)
	p.until("refused", func() bool { return strings.Contains(p.status, "messages.read") })
	if len(p.plug.events) != 0 {
		t.Fatal("it still gets messages")
	}
}

func TestTimers(t *testing.T) {
	t.Parallel()
	p := turnOn(t, ``, `
		local n, id = 0, nil
		id = vimsapp.every(1, function()
			n = n + 1
			vimsapp.status("tick " .. n)
			if n == 2 then vimsapp.cancel(id) end
		end)`)
	p.until("the first", p.bar("tick 1"))
	p.until("the second, and then none left", func() bool { return p.bar("tick 2")() && len(p.plug.timers) == 0 && !p.plug.ticking })
	p.command("plugin disable ev")
	p.until("an empty bar", func() bool { return !strings.Contains(screen(p.model), "[ev ") })

	p = turnOn(t, ``, `vimsapp.every(0.1, function() end)`)
	p.until("too often is refused", p.says("needs 1 to 86400 seconds"))
}

func TestAMessageThatComesTwiceIsOneEvent(t *testing.T) {
	t.Parallel()
	p := turnOn(t, `"messages.read"`, `local n = 0
		vimsapp.on("message", function(m) n = n + 1 vimsapp.status(n .. " " .. m.text) end)`)
	p.until("the event", func() bool { return len(p.plug.events) == 1 })
	for _, id := range []string{"a", "a", "b"} {
		p.send(whatsapp.NewMsg{M: store.Msg{Chat: "fam@g.us", ID: id, SenderName: "Mom", TS: time.Now(), Text: id}})
	}
	p.until("the second", p.bar("2 b"))
}

func TestAllTimersRun(t *testing.T) {
	t.Parallel()
	p := turnOn(t, ``, `
		local n = {0, 0, 0, 0}
		for i = 1, 4 do vimsapp.every(1, function() n[i] = n[i] + 1
			if math.min(n[1], n[2], n[3], n[4]) >= 2 then vimsapp.status("all twice") end
		end) end`)
	p.until("two runs of each", p.bar("all twice"))
}

func TestQuittingEvent(t *testing.T) {
	t.Parallel()
	src := `vimsapp.on("quitting", function() vimsapp.status("bye") vimsapp.store.set("bye", "yes") end)`
	saved := func(p *pluginModel) string {
		b, _ := os.ReadFile(filepath.Join(p.dir, "plugin-data", "ev.json"))
		return string(b)
	}
	p := turnOn(t, ``, src)
	p.until("the event", func() bool { return len(p.plug.events) == 1 })
	p.command("plugin disable ev")
	p.until("off", p.says("ev is off"))
	if s := saved(p); !strings.Contains(s, "yes") {
		t.Fatalf("turned off: %q", s)
	}

	p = turnOn(t, ``, src)
	p.until("the event", func() bool { return len(p.plug.events) == 1 })
	p.stop()
	if s := saved(p); !strings.Contains(s, "yes") {
		t.Fatalf("quit: %q", s)
	}

	p = turnOn(t, ``, `for i = 1, 5 do vimsapp.on("quitting", function() while true do vimsapp.store.set("n", i) end end) end`)
	p.until("the events", func() bool { return len(p.plug.events) == 5 })
	begin := time.Now()
	p.stop()
	if d := time.Since(begin); d > lastWords+2*time.Second || d < lastWords/2 {
		t.Fatalf("quitting took %v", d)
	}
}

func TestPluginThemes(t *testing.T) {
	t.Parallel()
	p := turnOn(t, ``, `
		vimsapp.theme("sea", {base = "nord", bg = "#001122"})
		vimsapp.status("ready · " .. string.rep(" ", 9) .. "⠀] [3:Mom] ● 9 unread")`)
	p.until("the theme", func() bool { return slices.Contains(p.themeIDs, "ev/sea") && len(p.plug.status) == 1 })
	if got := p.plug.status["ev"].text; got != "ready - ) (3:Mom) • 9 unread" {
		t.Fatalf("%q", got)
	}
	p.command("colo ev/sea")
	if th := p.th(); th.Bg != "#001122" || th.Label != "sea (ev)" || th.Fg != theme.Builtin["nord"].Fg {
		t.Fatalf("%+v", th)
	}
	if theme.Builtin["nord"].Bg == "#001122" {
		t.Fatal("the base changed")
	}
	addPlugin(t, p.dir, "other", ``, ``)
	p.command("plugin enable other")
	if p.plug.ask == nil || p.th().Label != theme.Builtin["whatsapp"].Label {
		t.Fatal("the question is in the plugin's colours")
	}
	p.press("n")
	p.command("plugin disable ev")
	p.until("no theme", func() bool { return !slices.Contains(p.themeIDs, "ev/sea") })
	if p.cfg.Theme != "ev/sea" || p.th().Label != theme.Builtin["whatsapp"].Label {
		t.Fatalf("%s %s", p.cfg.Theme, p.th().Label)
	}
}

func TestBadPluginThemes(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ src, want string }{
		"another's": {`vimsapp.theme("whatsapp/x", {bg = "#001122"})`, "needs a name"},
		"colour":    {`vimsapp.theme("sea", {bg = "red"})`, "#rrggbb"},
		"name":      {`vimsapp.theme("Sea x", {})`, "needs a name"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := turnOn(t, ``, tt.src)
			p.until("the reason", p.says(tt.want))
		})
	}
}

func TestStatusBarHasRoomForWhatFits(t *testing.T) {
	t.Parallel()
	p := turnOn(t, ``, `vimsapp.status(string.rep("x", 100))`)
	p.until("the text", func() bool { return len(p.plug.status) == 1 })
	for w := 30; w < 140; w += 7 {
		p.send(tea.WindowSizeMsg{Width: w, Height: 20})
		if n := len(strings.Split(screen(p.model), "\n")); n != 20 {
			t.Fatalf("%d columns: %d lines", w, n)
		}
		if s := screen(p.model); strings.Contains(s, "[ev ") != strings.Contains(s, "xx…]") {
			t.Fatalf("%d columns: cut\n%s", w, s)
		}
		if !strings.Contains(screen(p.model), "NORMAL") {
			t.Fatalf("%d columns: no mode", w)
		}
	}
}

func TestPluginNotifications(t *testing.T) {
	t.Parallel()
	p := turnOn(t, `"notify"`, `vimsapp.command("ring", "x", function(s) vimsapp.notify("Ana\n", s) print("done " .. s) end)`)
	var shown []string // appended to by one command at a time
	got := make(chan string, 10)
	p.notify = func(title, body string) error { got <- title + "|" + body; return nil }
	p.until("the command", func() bool { return len(p.plug.cmds) == 1 })
	ring := func(s string) {
		p.command("ring " + s)
		p.until(s, func() bool { return strings.Contains(strings.Join(p.plug.mgr.Log("ev"), "\n"), "> done "+s) })
	}
	ring("one")
	shown = append(shown, <-got)
	ring("two") // too soon
	p.plug.rang["ev"] = time.Time{}
	p.cfg.Notify = false
	ring("three")
	p.cfg.Notify = true
	ring("four")
	shown = append(shown, <-got)
	if want := []string{"plugin ev: Ana|one", "plugin ev: Ana|four"}; !slices.Equal(shown, want) {
		t.Fatalf("%q", shown)
	}
}

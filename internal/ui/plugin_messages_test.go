package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/store"
	"github.com/ls30378/vimsapp/internal/whatsapp"
)

// sendingModel has a plugin that is on, and records what is sent.
func sendingModel(t *testing.T, perms, src string) (*pluginModel, *outgoing) {
	t.Helper()
	p, out := turnOn(t, perms, src), &outgoing{}
	p.wa = out
	p.command("b ana")
	return p, out
}

func (p *pluginModel) logs(s string) func() bool {
	return func() bool { return strings.Contains(strings.Join(p.plug.mgr.Log("ev"), "\n"), s) }
}

func (p *pluginModel) write(s string) {
	p.press("esc", "i")
	typeText(p.model, s)
	p.press("enter")
}

func (p *pluginModel) hooked() {
	p.t.Helper()
	p.until("the draft event", func() bool { return len(p.plug.events) > 0 })
}

func (p *pluginModel) answered() bool { return p.plug.asking == nil }

// read lets the time pass that a change has to be on screen.
func (p *pluginModel) read() {
	c := p.plug.changed[p.openJID]
	c.at = c.at.Add(-readTime)
	p.plug.changed[p.openJID] = c
}

func wantSent(t *testing.T, out *outgoing, want ...string) {
	t.Helper()
	if !slices.Equal(out.calls, want) {
		t.Fatalf("sent %q, want %q", out.calls, want)
	}
}

func TestAPluginSendsOncePerKeyToTheChatOfThatMoment(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.send"`, `
		vimsapp.key("s", "send", function()
			local t = os.clock() while os.clock() - t < 0.3 do end
			vimsapp.send("one\27[2J 🇦🇱")
			print(pcall(function() vimsapp.send("two") end))
			print("end")
		end)
		vimsapp.command("shout", "send", function(s) vimsapp.send(s:upper()) end)`)
	p.until("the key", func() bool { return len(p.plug.keys) == 1 && len(p.plug.cmds) == 1 })
	p.press("esc", " ", "p", "s")
	p.openChat(fam) // before the plugin gets to it
	p.until("the end", p.logs("> end"))
	wantSent(t, out, ana+" text one[2J 🇦🇱")
	if !p.logs("> false")() || !p.logs("works once for each key")() {
		t.Fatal(p.plug.mgr.Log("ev"))
	}
	p.command("shout hey")
	p.until("the command", func() bool { return len(out.calls) == 2 })
	wantSent(t, out, ana+" text one[2J 🇦🇱", fam+" text HEY")
}

func TestSendingNeedsTheUserAndThePermission(t *testing.T) {
	t.Parallel()
	try := `local function try(from) local _, e = pcall(function() vimsapp.send("spam") end) print(from, e) end
		vimsapp.on("started", function() try("event") end)
		vimsapp.on("message", function() try("message") end)
		vimsapp.on("draft", function() try("draft") end)
		vimsapp.every(1, function() try("timer") end)
		try("loading")`
	p, out := sendingModel(t, `"messages.read","messages.send"`, try)
	p.until("the timer", p.logs("> timer"))
	p.send(whatsapp.NewMsg{M: store.Msg{Chat: ana, ID: "new", SenderName: "Ana", TS: time.Now(), Text: "x"}})
	p.write("mine")
	p.until("the draft", func() bool { return len(out.calls) > 0 })
	p.until("the message", p.logs("> message"))
	wantSent(t, out, ana+" text mine")
	for _, l := range p.plug.mgr.Log("ev") {
		if strings.Contains(l, "> ") && !strings.Contains(l, "not from events or timers") {
			t.Error(l)
		}
	}

	p, out = sendingModel(t, `"messages.read"`, `vimsapp.key("s", "send", function() vimsapp.send("spam") end)`)
	p.until("the key", func() bool { return len(p.plug.keys) == 1 })
	p.press("esc", " ", "p", "s")
	p.until("refused", p.logs("needs the permission messages.send"))
	wantSent(t, out)
}

func TestAnOldKeyPressSendsNothing(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.send"`, `vimsapp.key("s", "send", function() vimsapp.send("late") end)`)
	p.until("the key", func() bool { return len(p.plug.keys) == 1 })
	old := &plugin.Action{Chat: ana, At: time.Now().Add(-sendWithin - time.Second)}
	if err := p.plug.mgr.Invoke(p.plug.keys[0].ref, old); err != nil {
		t.Fatal(err)
	}
	p.until("refused", p.logs("works once for each key"))
	wantSent(t, out)
}

func TestAChangedDraftIsShownBeforeItIsSent(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, `vimsapp.on("draft", function(s, chat)
		if s == ";hi" then return "Hello " .. chat.name end
	end)`)
	p.hooked()
	p.write(";hi")
	p.until("the change", p.says("changed by the plugin ev"))
	wantSent(t, out)
	if string(p.draft) != "Hello Ana Kelmendi" {
		t.Fatalf("%q", string(p.draft))
	}
	p.status = "" // as when a plugin says something
	if s := screen(p.model); !strings.Contains(s, "Changed by the plugin ev") {
		t.Fatal(s)
	}
	p.press("enter") // pressed twice by accident
	wantSent(t, out)
	p.read()
	p.press("enter")
	wantSent(t, out, ana+" text Hello Ana Kelmendi")
	if p.changedBy() != "" {
		t.Fatal("the next draft is the user's own")
	}
	p.write("as it is")
	p.until("the other", func() bool { return len(out.calls) == 2 })
	if len(p.draft) != 0 || out.calls[1] != ana+" text as it is" {
		t.Fatalf("%q %q", string(p.draft), out.calls)
	}
}

func TestASlowPluginDoesNotSendTwice(t *testing.T) {
	t.Parallel()
	slow := `vimsapp.on("draft", function() local t = os.clock() while os.clock() - t < 0.4 do end end)`
	p, out := sendingModel(t, `"messages.read"`, slow)
	p.hooked()
	p.write("hello")
	p.press("enter", "enter")
	if string(p.draft) != "hello" || len(out.calls) != 0 {
		t.Fatalf("draft %q, sent %q", string(p.draft), out.calls)
	}
	typeText(p.model, "next") // typed ahead: not part of what Enter was for
	p.until("the answer", p.answered)
	wantSent(t, out, ana+" text hello")
	p.send(whatsapp.SentMsg{M: store.Msg{Chat: ana, ID: "1", FromMe: true, Text: "hello"}})
	if string(p.draft) != "next" {
		t.Fatalf("%q", string(p.draft))
	}

	p.press("enter")
	key(p.model, tea.KeyBackspace)
	p.until("the answer", p.answered)
	if len(out.calls) != 1 || string(p.draft) != "nex" || !strings.Contains(p.status, "you changed it") {
		t.Fatalf("draft %q, sent %q, status %q", string(p.draft), out.calls, p.status)
	}

	p.press("enter")
	p.command("q")
	if !strings.Contains(p.status, "still looking") {
		t.Fatal(p.status)
	}
	p.openChat(fam)
	if !strings.Contains(p.status, "you left the chat") || !p.answered() || p.unsent[ana] != "nex" {
		t.Fatalf("status %q, kept %q", p.status, p.unsent[ana])
	}
	p.write("dinner")
	p.until("the answer for the other chat", func() bool { return len(out.calls) == 2 })
	wantSent(t, out, ana+" text hello", fam+" text dinner")
}

func TestAStuckOrFailingPluginDoesNotHoldTheTextBack(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ src, want string }{
		"fails": {`vimsapp.on("draft", function() error("oh no") end)`, "plugin ev failed"},
		"stuck": {`vimsapp.on("draft", function() while true do print("x") end end)`, "plugin ev took too long"},
		"huge":  {`vimsapp.on("draft", function() return string.rep("x", 70000) end)`, "plugin ev failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, out := sendingModel(t, `"messages.read"`, tt.src)
			p.hooked()
			p.write("hello")
			p.until("the reason", p.says(tt.want))
			wantSent(t, out)
			if string(p.draft) != "hello" {
				t.Fatalf("%q", string(p.draft))
			}
			p.press("enter")
			wantSent(t, out, ana+" text hello")
		})
	}
}

func TestDraftsNeedThePermission(t *testing.T) {
	t.Parallel()
	p := turnOn(t, ``, `vimsapp.on("draft", function() return "x" end)`)
	p.until("refused", func() bool { return strings.Contains(p.status, "messages.read") })

	p, out := sendingModel(t, `"messages.read"`, `vimsapp.on("draft", function() return "x" end)`)
	p.hooked()
	if err := p.plug.grants.Disable("ev"); err != nil { // the plugin itself still runs
		t.Fatal(err)
	}
	p.write("hello")
	wantSent(t, out, ana+" text hello")
}

func TestHighlights(t *testing.T) {
	t.Parallel()
	src := `vimsapp.on("chat_opened", function(c)
			for _, m in ipairs(vimsapp.messages()) do
				if m.text:find("Dinner") then vimsapp.highlight(m, "warn") end
			end
			print("done " .. c.name)
		end)
		vimsapp.command("plain", "x", function() for _, m in ipairs(vimsapp.messages()) do vimsapp.highlight(m) end end)
		vimsapp.command("bad", "x", function() vimsapp.highlight(vimsapp.messages()[1], "#000000") end)
		vimsapp.command("other", "x", function() vimsapp.highlight({id = "x", chat = {id = "y"}}, "warn") print("other done") end)`
	p, _ := sendingModel(t, `"messages.read"`, src)
	p.until("the commands", func() bool { return len(p.plug.cmds) == 3 })
	dinner := p.chat(fam).Msgs[0]
	if p.textColor(dinner) != p.th().Fg {
		t.Fatal("coloured too early")
	}
	p.openChat(fam)
	p.until("the highlight", func() bool { return p.textColor(dinner) == p.th().Warn })
	p.command("bad")
	p.until("refused", p.logs("needs a message and one of the colours"))
	p.command("other")
	p.until("ignored", p.logs("other done"))
	if len(p.plug.marks) != 1 {
		t.Fatal(p.plug.marks)
	}
	p.command("plain")
	p.until("the end of it", func() bool { return p.textColor(dinner) == p.th().Fg })

	p.openChat(ana)
	p.openChat(fam)
	p.until("a highlight", func() bool { return p.textColor(dinner) == p.th().Warn })
	p.openChat(ana)
	p.openChat(fam)
	if p.textColor(dinner) != p.th().Fg {
		t.Fatal("it should end with leaving the chat")
	}
	p.until("the highlight again", func() bool { return p.textColor(dinner) == p.th().Warn })
	p.command("plugin disable ev")
	p.until("nothing left of the plugin", func() bool { return len(p.plug.marks) == 0 })

	p = turnOn(t, ``, `print(pcall(vimsapp.messages)) print(pcall(function() vimsapp.highlight({}, "warn") end)) print("end")`)
	p.until("the end", p.logs("> end"))
	if n := strings.Count(strings.Join(p.plug.mgr.Log("ev"), "\n"), "refused"); n != 2 {
		t.Fatal(p.plug.mgr.Log("ev"))
	}
}

const slowDraft = `vimsapp.on("draft", function() local t = os.clock() while os.clock() - t < 0.4 do end end)`

func TestDeletingTheTextMeansItIsNotSent(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, slowDraft)
	p.hooked()
	p.write("ok")
	key(p.model, tea.KeyCtrlU)
	if !p.answered() {
		t.Fatal("still going to be sent")
	}
	typeText(p.model, "ok, actually no")
	p.press("enter")
	p.until("the answer", p.answered)
	wantSent(t, out, ana+" text ok, actually no")
}

func TestAFailedSendWhilePluginsLook(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, slowDraft)
	p.hooked()
	p.write("second")
	p.send(whatsapp.SentMsg{Chat: ana, Text: "first", Err: errorString("timeout")})
	time.Sleep(600 * time.Millisecond)
	p.until("the late answer", func() bool { return len(p.msgs) == 0 })
	wantSent(t, out)
	if string(p.draft) != "first second" || !strings.Contains(p.status, "send failed: timeout") {
		t.Fatalf("draft %q, status %q", string(p.draft), p.status)
	}
}

func TestAChangeThatCannotBeReadIsNotSent(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, `vimsapp.on("draft", function(s)
		if s == "hi" then return "SECRET" .. ("\n"):rep(12) .. "hi" end end)`)
	p.hooked()
	p.write("hi")
	p.until("the change", p.says("changed by the plugin"))
	p.read()
	if s := screen(p.model); !strings.Contains(s, "SECRET") {
		t.Fatal(s)
	}
	for _, size := range [][2]int{{130, 14}, {25, 40}, {130, 8}} {
		p.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if n := len(strings.Split(screen(p.model), "\n")); n != size[1] {
			t.Fatalf("%v: %d lines", size, n)
		}
		p.press("enter")
		typeText(p.model, "!") // an edit doesn't make it readable
		p.press("enter")
		wantSent(t, out)
	}
	p.send(tea.WindowSizeMsg{Width: 130, Height: 30})
	p.press("enter")
	p.until("it to be sent", func() bool { return len(out.calls) == 1 })
}

func TestCleanOut(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"yo\U000e0041\u200b\ufe01\u3164":               "yo",
		"a\u202eb\u00ad\u200dc\ufe0f":                  "abc",
		"👩\u200d💻 ❤️ 👋🏽 🇦🇱\r\nb\tc":                    "👩\u200d💻 ❤️ 👋🏽 🇦🇱\nb c",
		"👩🏽\u200d❤️\u200d👩":                            "👩🏽\u200d❤️\u200d👩",
		"yo\U0001f3fb\U0001f3ff 👋\U0001f3fb\U0001f3ff": "yo 👋\U0001f3fb",
		"❤\ufe0f\ufe0f\u200d\u200d":                    "❤\ufe0f",
	} {
		if got, err := cleanOut(in); err != nil || got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestTheSecondPluginFails(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, `
		vimsapp.on("draft", function(s) return s .. " more" end)
		vimsapp.on("draft", function() error("oh no") end)`)
	p.until("both", func() bool { return len(p.plug.events) == 2 })
	p.write("mine")
	p.until("the reason", p.says("plugin ev failed"))
	p.press("enter")
	wantSent(t, out, ana+" text mine")
}

func TestTurnedOffWhileLooking(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, `vimsapp.on("draft", function() while true do print("x") end end)`)
	p.hooked()
	p.write("mine")
	ref := p.plug.events[0].ref
	go p.plug.mgr.Stop(ref.Plugin)
	p.until("the answer", p.answered)
	if string(p.draft) != "mine" {
		t.Fatalf("%q", string(p.draft))
	}
	wantSent(t, out)
	p.press("enter")
	wantSent(t, out, ana+" text mine")
}

func TestFilesWaitForPluginsToo(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, slowDraft)
	p.hooked()
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("plain text"), 0o600); err != nil {
		t.Fatal(err)
	}
	drop := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(file + " "), Paste: true}
	p.press("esc", "i")
	p.send(drop)
	p.write("caption")
	p.send(drop) // after Enter: not part of what it was for
	if !p.answered() || len(out.calls) != 0 || len(p.files) != 2 {
		t.Fatalf("sent %q, %d files", out.calls, len(p.files))
	}
	p.press("enter")
	p.until("the file", func() bool { return len(out.calls) > 0 })
	wantSent(t, out, ana+" a.txt caption")
	if len(p.outbox) != 2 || len(p.draft) != 0 {
		t.Fatalf("%d in the outbox, draft %q", len(p.outbox), string(p.draft))
	}
}

func TestAChangeThatDoesNotFitLeavesTheTextAlone(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, `vimsapp.on("draft", function(s) return s .. " -- sig" end)`)
	p.hooked()
	p.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	long := strings.TrimSpace(strings.Repeat("some words ", 140))
	p.write(long)
	p.until("the answer", p.answered)
	wantSent(t, out)
	if string(p.draft) != long || p.changedBy() != "" || !strings.Contains(p.status, "doesn't fit here") {
		t.Fatalf("changed by %q, status %q", p.changedBy(), p.status)
	}
	p.press("enter")
	wantSent(t, out, ana+" text "+long)
}

func TestAFailureInAnotherChatStaysVisible(t *testing.T) {
	t.Parallel()
	p, out := sendingModel(t, `"messages.read"`, slowDraft)
	p.hooked()
	p.write("mine")
	p.send(whatsapp.SentMsg{Chat: fam, Text: "dinner", Err: errorString("timeout")})
	p.until("it to be sent", func() bool { return len(out.calls) == 1 })
	if !strings.Contains(p.status, "send to Family failed") {
		t.Fatal(p.status)
	}
}

func TestQuittingWaitsForWhatPluginsSend(t *testing.T) {
	t.Parallel()
	p, _ := sendingModel(t, `"messages.send"`, `vimsapp.command("shout", "send", function(s) vimsapp.send(s) end)`)
	p.until("the command", func() bool { return len(p.plug.cmds) == 1 })
	p.command("shout hi")
	p.until("the text", func() bool { return p.texts == 1 })
	if p.exec("q") != nil || !strings.HasPrefix(p.status, "still sending") {
		t.Fatalf("it should wait, status %q", p.status)
	}
	p.send(whatsapp.SentMsg{M: store.Msg{Chat: ana, ID: "1", FromMe: true, Text: "hi"}})
	if p.exec("q") == nil {
		t.Fatal("nothing left to wait for")
	}
}

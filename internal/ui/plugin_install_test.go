package ui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// hub is a GitHub with one repository, ana/greet.
type hub struct {
	mu     sync.Mutex
	n      int
	files  map[string]string
	hold   chan struct{} // if not nil, answers wait for it
	server *httptest.Server
}

func newHub(t *testing.T, p *pluginModel) *hub {
	h := &hub{}
	h.server = httptest.NewServer(h)
	t.Cleanup(h.server.Close)
	p.plug.inst.Web, p.plug.inst.Archives = h.server.URL, h.server.URL
	return h
}

func (h *hub) push(perms, src string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.n++
	h.files = map[string]string{"plugin.json": fmt.Sprintf(`{"name":"greet","version":"%d.0","permissions":[%s]}`, h.n, perms), "init.lua": src}
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	hold := h.hold
	h.mu.Unlock()
	if hold != nil {
		<-hold
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	commit := fmt.Sprintf("%040d", h.n)
	switch r.URL.Path {
	case "/ana/greet/info/refs":
		fmt.Fprintf(w, "001e# service=git-upload-pack\n00000100%s HEAD\x00caps\n0000", commit)
	case "/ana/greet/tar.gz/" + commit:
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		for name, s := range h.files {
			_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "greet-1/" + name, Mode: 0o644, Size: int64(len(s))})
			_, _ = tw.Write([]byte(s))
		}
		_ = tw.Close()
		_ = gz.Close()
		_, _ = w.Write(b.Bytes())
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// asked waits for the question and for the time it takes no answer.
func (p *pluginModel) asked() string {
	p.t.Helper()
	p.until("the question", func() bool { return p.plug.ask != nil })
	p.plug.ask.appear = time.Time{}
	return strings.Join(strings.Fields(screen(p.model)), " ")
}

func hasAll(t *testing.T, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Fatalf("no %q in %s", w, s)
		}
	}
}

func TestAddUpdateAndRemoveAPlugin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := newPluginModel(t, dir)
	h := newHub(t, p)
	h.push(`"notify"`, hello+` vimsapp.store.set("a", 1)`)
	folder := filepath.Join(dir, "plugins", "greet")
	exists := func() bool { _, err := os.Stat(folder); return err == nil }

	p.command("plugin add ana/greet")
	hasAll(t, p.asked(), "Install the plugin greet and turn it on?", "github.com/ana/greet, version 1.0 (0000000)", "desktop notifications", "y: install")
	p.press("n")
	if exists() || p.plug.grants.On("greet") || !strings.Contains(p.status, "was not installed") {
		t.Fatal(p.status)
	}
	p.command("plugin add ana/greet")
	p.asked()
	p.press("y")
	p.until("the plugin", func() bool { return p.says("installed and on")() && len(p.plug.cmds) == 1 })
	p.command("plugin")
	hasAll(t, screen(p.model), "github.com/ana/greet (0000000)")
	p.press("esc", ":")
	typeText(p.model, "plugin ")
	hasAll(t, screen(p.model), ":plugin update greet", ":plugin remove greet", ":plugin add")

	p.command("plugin add ana/greet")
	p.until("no second one", p.says("already a plugin greet"))
	p.command("plugin update greet")
	p.until("nothing new", p.says("greet is up to date"))

	h.push(`"notify","messages.read"`, `vimsapp.command("howdy", "x", function() end)`)
	p.command("plugin update greet")
	hasAll(t, p.asked(), "Update the plugin greet?", "From version 1.0 (0000000) to 2.0 (0000000)", "init.lua +1 -3", "before you send it (new)", "compare/")
	if s := screen(p.model); strings.Contains(s, "notifications (new)") {
		t.Fatal(s)
	}
	p.press("n")
	if p.plug.cmds[0].name != "hello" || !strings.Contains(p.status, "stays as it is") {
		t.Fatal(p.status)
	}
	if err := os.WriteFile(filepath.Join(folder, "init.lua"), []byte("-- mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.command("plugin update greet")
	hasAll(t, p.asked(), "yours will be LOST")
	p.press("y")
	p.until("the new version", func() bool { return len(p.plug.cmds) == 1 && p.plug.cmds[0].name == "howdy" && p.says("is updated")() })

	p.command("plugin disable greet")
	p.until("off", p.says("greet is off"))
	h.push(``, hello)
	p.command("plugin update greet")
	p.asked()
	p.press("y")
	p.until("the update", p.says("updated, and still off"))
	if len(p.plug.cmds) != 0 || p.plug.grants.On("greet") {
		t.Fatal("an update turned it on")
	}

	stored := filepath.Join(dir, "plugin-data", "greet.json")
	if _, err := os.Stat(stored); err != nil {
		t.Fatal(err)
	}
	p.command("plugin remove greet")
	hasAll(t, p.asked(), "Remove the plugin greet?", "deletes its folder", "y: remove")
	p.press("n")
	if !exists() {
		t.Fatal("that was a no")
	}
	p.command("plugin remove greet")
	p.press("y")
	p.until("the end", p.says("greet is removed"))
	if _, err := os.Stat(stored); err == nil || exists() || len(p.plug.found) != 0 {
		t.Fatal("something is left")
	}
}

func TestAnotherPluginWithTheNameStartsFresh(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addPlugin(t, dir, "greet", `"messages.read"`, `vimsapp.store.set("secret", "x")`)
	p := newPluginModel(t, dir)
	h := newHub(t, p)
	p.command("plugin enable greet")
	p.press("y")
	stored := filepath.Join(dir, "plugin-data", "greet.json")
	p.until("what it stores", func() bool { _, err := os.Stat(stored); return err == nil && !p.plug.busy["greet"] })
	p.command("plugin remove greet")
	if p.plug.ask != nil || !strings.Contains(p.status, "not installed with :plugin add") {
		t.Fatal(p.status)
	}
	if err := os.RemoveAll(filepath.Join(dir, "plugins", "greet")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "plugin-settings"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-settings", "greet.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.push(`"messages.read","notify"`, `vimsapp.command("peek", tostring((vimsapp.store.get("secret"))), function() end)`)
	p.command("plugin add ana/greet")
	if s := p.asked(); strings.Contains(s, "(new)") || !strings.Contains(s, "read your chats") || !strings.Contains(s, "plugin-settings/greet.json") {
		t.Fatal(s)
	}
	p.press("y")
	p.until("the new one", func() bool { return len(p.plug.cmds) == 1 })
	if p.plug.cmds[0].desc != "nil" {
		t.Fatal("it got what the other one stored")
	}
}

func TestAQuestionThatComesUpTakesNoKeyMeantForSomethingElse(t *testing.T) {
	t.Parallel()
	p := newPluginModel(t, t.TempDir())
	h := newHub(t, p)
	h.push(``, hello)
	p.command("plugin add ana/greet")
	p.until("the question", func() bool { return p.plug.ask != nil })
	p.press("y") // typed just as it came
	if p.plug.ask == nil || p.plug.busy["greet"] {
		t.Fatal("it was taken as the answer")
	}
	p.asked()
	p.press("n")

	h.mu.Lock()
	h.hold = make(chan struct{})
	h.mu.Unlock()
	p.command("plugin add ana/greet")
	hasAll(t, screen(p.model), "Getting ana/greet from GitHub")
	p.press("y")
	if !strings.Contains(p.status, "stopped getting ana/greet") || p.mode != "NORMAL" {
		t.Fatal(p.status)
	}
	close(h.hold)
	time.Sleep(200 * time.Millisecond)
	p.until("the late answer", func() bool { return len(p.msgs) == 0 })
	if p.plug.ask != nil {
		t.Fatal("it asks although the user gave up")
	}
	for _, s := range []string{"", "greet", "https://github.com/ana/greet"} {
		p.command("plugin add " + s)
		if !strings.Contains(p.status, "USER/REPO") {
			t.Fatal(p.status)
		}
	}
}

func TestInstallQuestionsFitAnySize(t *testing.T) {
	t.Parallel()
	p := newPluginModel(t, t.TempDir())
	h := newHub(t, p)
	h.push(`"notify"`, hello)
	p.command("plugin add ana/greet")
	p.asked()
	for _, w := range []int{12, 40, 130} {
		for _, hgt := range []int{4, 10, 30} {
			p.send(tea.WindowSizeMsg{Width: w, Height: hgt})
			if n := len(strings.Split(screen(p.model), "\n")); n != hgt {
				t.Fatalf("%dx%d: %d lines", w, hgt, n)
			}
		}
	}
	p.send(tea.WindowSizeMsg{Width: 40, Height: 10})
	p.press("y")
	if p.plug.busy["greet"] {
		t.Fatal("installed without showing the whole question")
	}
}

func (p *pluginModel) install(h *hub, perms, src string) {
	p.t.Helper()
	h.push(perms, src)
	p.command("plugin add ana/greet")
	p.asked()
	p.press("y")
	p.until("installed", p.says("installed and on"))
}

func TestEveryNewPermissionOfAnUpdateIsMarked(t *testing.T) {
	t.Parallel()
	for _, before := range []string{``, `"notify"`} {
		p := newPluginModel(t, t.TempDir())
		h := newHub(t, p)
		p.install(h, before, hello)
		h.push(`"messages.read","messages.send"`, hello)
		p.command("plugin update greet")
		if s := p.asked(); strings.Count(s, "(new)") != 2 {
			t.Fatal(s)
		}
	}
}

func TestAnUpdateThatChangesTheNameIsRefused(t *testing.T) {
	t.Parallel()
	p := newPluginModel(t, t.TempDir())
	h := newHub(t, p)
	p.install(h, ``, hello)
	h.push(``, hello)
	h.mu.Lock()
	h.files["plugin.json"] = `{"name":"other"}`
	h.mu.Unlock()
	p.command("plugin update greet")
	p.until("the reason", p.says("greet is now called other"))
	if p.plug.ask != nil {
		t.Fatal("it asks")
	}
}

func TestBusyPluginsAreLeftAlone(t *testing.T) {
	t.Parallel()
	p := newPluginModel(t, t.TempDir())
	h := newHub(t, p)
	p.install(h, ``, hello)
	p.plug.busy["greet"] = true
	for _, verb := range []string{"update", "remove", "enable", "disable"} {
		p.command("plugin " + verb + " greet")
		if p.plug.ask != nil || p.plug.getting != nil || !strings.Contains(p.status, "still starting or stopping") {
			t.Fatalf("%s: %s", verb, p.status)
		}
	}
}

func TestWhenApprovalsCannotBeSaved(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	p := newPluginModel(t, dir)
	h := newHub(t, p)
	folder := filepath.Join(dir, "plugins", "greet")
	h.push(`"notify"`, hello)
	lock := func(mode os.FileMode) {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { lock(0o700) })
	p.command("plugin add ana/greet")
	p.asked()
	lock(0o500)
	p.press("y")
	p.until("the reason", p.says("greet: not installed"))
	if _, err := os.Stat(folder); err == nil || p.plug.grants.On("greet") {
		t.Fatal("half installed")
	}
	lock(0o700)
	p.install(h, `"notify"`, hello)
	p.command("plugin remove greet")
	lock(0o500)
	p.press("y")
	p.until("the reason", p.says("stopped, but not removed"))
	if _, err := os.Stat(folder); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderReplacedByHandStartsWithoutApprovals(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := newPluginModel(t, dir)
	h := newHub(t, p)
	p.install(h, `"messages.read"`, hello)
	p.stop()
	if err := os.RemoveAll(filepath.Join(dir, "plugins", "greet")); err != nil {
		t.Fatal(err)
	}
	addPlugin(t, dir, "greet", `"messages.read"`, hello)
	p = newPluginModel(t, dir)
	if _, ran := p.plug.mgr.Status("greet"); ran || !strings.Contains(p.status, "not the one you installed") {
		t.Fatal(p.status)
	}
	p.command("plugin enable greet")
	if p.plug.ask == nil {
		t.Fatal("it should ask")
	}
	p.press("y")
	p.until("on", p.says("greet is on"))
	p.stop()
	p = newPluginModel(t, dir) // from now on it is the user's own
	p.until("the start", func() bool { return len(p.plug.cmds) == 1 })
}

func TestAFolderReplacedWhileRunning(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := newPluginModel(t, dir)
	h := newHub(t, p)
	p.install(h, `"messages.read"`, `vimsapp.store.set("secret", "x")`)
	stored := filepath.Join(dir, "plugin-data", "greet.json")
	p.until("what it stores", func() bool { _, err := os.Stat(stored); return err == nil })
	if err := os.RemoveAll(filepath.Join(dir, "plugins", "greet")); err != nil {
		t.Fatal(err)
	}
	addPlugin(t, dir, "greet", `"messages.read"`, hello)
	p.command("plugin enable greet")
	if p.plug.ask == nil {
		t.Fatal("it runs with what the other one was allowed: " + p.status)
	}
	hasAll(t, p.asked(), "read your chats", "It can read what an earlier plugin with this name stored")
}

func TestFilesAddedWhileTheQuestionIsOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := newPluginModel(t, dir)
	h := newHub(t, p)
	p.install(h, ``, hello)
	h.push(``, hello)
	p.command("plugin update greet")
	p.asked()
	notes := filepath.Join(dir, "plugins", "greet", "notes.md")
	if err := os.WriteFile(notes, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.press("y")
	p.until("the reason", p.says("files were added"))
	if _, err := os.Stat(notes); err != nil {
		t.Fatal(err)
	}
}

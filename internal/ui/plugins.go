package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/text"
)

// Plugins in the interface: starting them, the :plugin command and its pages, and the commands
// and keys they add. Everything here is used only from Update, so it needs no locks.

type plugins struct {
	dir    string // one folder per plugin
	grants *plugin.Grants
	mgr    *plugin.Manager
	inst   *plugin.Installer
	store  *plugin.Storage

	found  map[string]*plugin.Plugin
	broken map[string]error      // folders that can't be used
	pins   map[string]plugin.Pin // where the installed ones came from
	told   map[string]int64      // the run of each plugin whose failure was shown
	cmds   []pluginFunc
	keys   []pluginFunc

	themes    []pluginTheme
	status    map[string]pluginStatus // by plugin
	events    []pluginEvent
	timers    []pluginTimer
	lastTimer int
	seen      []string      // the last messages plugins were told about
	ticking   bool          // a pluginTickMsg is on its way
	ended     chan struct{} // closed when the interface has ended

	asking   *draftAsk // a draft plugins are looking at, or nil
	checked  draftText
	changed  map[string]draftChange // drafts plugins wrote some of, by chat
	marks    map[string]pluginMark  // highlights in the chat markChat, by message ID
	markChat string
	next     tea.Cmd // what a function a plugin just used wants done

	rows    []command            // of the command list, as they were when ":" was pressed: a plugin
	subRows []command            // must not move them while the user chooses. subRows follow ":plugin"
	busy    map[string]bool      // being turned on or off
	said    map[string]time.Time // when each plugin last showed something by itself
	rang    map[string]time.Time // when each plugin last showed a notification

	page    string   // "" for none, "list", "getting", or "log " and a name
	getting *getting // what the page "getting" waits for
	ask     *question
}

// pluginFunc is a command or a key a plugin added.
type pluginFunc struct {
	name string // the command, or the key after Space p
	desc string
	ref  plugin.Ref
}

type (
	pluginsStartMsg   struct{}
	pluginsChangedMsg struct{}
	pluginDoneMsg     struct {
		name   string
		status string
	}
	// pluginCallMsg runs do in Update, for a plugin that is waiting for the result.
	pluginCallMsg struct {
		ctx   context.Context
		do    func() (any, error)
		reply chan pluginReply
	}
	pluginReply struct {
		v   any
		err error
	}
)

// EnablePlugins lets m, made by New, run the plugins in dir/plugins. exe is this program and
// send the running program's Send. Call the returned function when the program has ended.
func EnablePlugins(m tea.Model, exe, dir string, send func(tea.Msg)) (stop func(), err error) {
	return m.(*model).enablePlugins(exe, dir, send)
}

func (m *model) enablePlugins(exe, dir string, send func(tea.Msg)) (func(), error) {
	grants, err := plugin.LoadGrants(filepath.Join(dir, "plugins.json"))
	if err != nil {
		return nil, err // no plugin runs: what the user allowed is unknown
	}
	p := &plugins{dir: filepath.Join(dir, "plugins"), grants: grants, inst: plugin.NewInstaller(dir), store: plugin.NewStorage(dir), told: map[string]int64{}, busy: map[string]bool{}, said: map[string]time.Time{}, rang: map[string]time.Time{},
		status: map[string]pluginStatus{}, changed: map[string]draftChange{}, ended: make(chan struct{})}
	// onUI makes a function that plugins can ask for out of one that needs the model
	onUI := func(do func(plugin.Call) (any, error)) plugin.Func {
		return plugin.Func{Perm: plugin.Free, Do: func(ctx context.Context, c plugin.Call) (any, error) {
			msg := pluginCallMsg{ctx: ctx, do: func() (any, error) { return do(c) }, reply: make(chan pluginReply, 1)}
			go send(msg) // it may block while the interface is busy or has ended
			select {
			case r := <-msg.reply:
				return r.v, r.err
			case <-p.ended:
				return nil, nil // nobody will see it, and what else the plugin does while quitting should work
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
	}
	need := func(perm string, f plugin.Func) plugin.Func {
		f.Perm = plugin.Need(perm)
		return f
	}
	on := onUI(func(c plugin.Call) (any, error) { return nil, p.on(c) })
	on.Perm = eventPerm
	funcs := map[string]plugin.Func{
		"on":        on,
		"every":     onUI(func(c plugin.Call) (any, error) { return p.every(c) }),
		"cancel":    onUI(func(c plugin.Call) (any, error) { return nil, p.cancel(c) }),
		"theme":     onUI(func(c plugin.Call) (any, error) { return nil, m.addPluginTheme(c) }),
		"status":    onUI(func(c plugin.Call) (any, error) { return nil, p.setPluginStatus(c) }),
		"highlight": need(readPerm, onUI(func(c plugin.Call) (any, error) { return nil, m.highlight(c) })),
		"messages":  need(readPerm, onUI(m.pluginMessages)),
		"send":      need(sendPerm, onUI(func(c plugin.Call) (any, error) { return nil, m.pluginSend(c) })),
		"notify":    need("notify", onUI(func(c plugin.Call) (any, error) { return nil, m.pluginNotify(c) })),
		"command":   onUI(func(c plugin.Call) (any, error) { return nil, m.addPluginFunc(c, &p.cmds, m.commandFree) }),
		"key":       onUI(func(c plugin.Call) (any, error) { return nil, m.addPluginFunc(c, &p.keys, m.keyFree) }),
		"say": onUI(func(c plugin.Call) (any, error) {
			var v any
			if err := c.Decode(&v); err != nil {
				return nil, err
			}
			switch v.(type) {
			case string, float64, bool:
			default:
				return nil, errors.New("takes a text")
			}
			if c.Action == nil { // not asked for: at most once a second, so vimsapp's own messages stay readable
				if time.Since(p.said[c.Plugin]) < time.Second {
					return nil, nil
				}
				p.said[c.Plugin] = time.Now()
			}
			m.status = "plugin " + c.Plugin + ": " + brief(fmt.Sprint(v), 200) // so it can't pass for vimsapp
			return nil, nil
		}),
	}
	maps.Copy(funcs, p.store.Funcs())
	maps.Copy(funcs, plugin.Outside())
	p.mgr = plugin.NewManager(exe, grants, funcs)
	m.plug = p
	return sync.OnceFunc(func() {
		close(p.ended)
		p.sayGoodbye(p.goodbyes(""))
		p.mgr.Close()
	}), nil
}

// pluginNotify is vimsapp.notify(title, text): a desktop notification that says which plugin it is
// from. It does nothing if the user turned notifications off, or right after another one.
func (m *model) pluginNotify(c plugin.Call) error {
	var title, body string
	if err := c.Decode(&title, &body); err != nil {
		return err
	}
	title, body = brief(title, 80), brief(body, 200)
	if title == "" {
		return errors.New("needs a title")
	}
	if !m.cfg.Notify || time.Since(m.plug.rang[c.Plugin]) < 2*time.Second {
		return nil
	}
	m.plug.rang[c.Plugin] = time.Now()
	m.plug.next = m.show("plugin "+c.Plugin+": "+title, body)
	return nil
}

// blanks are letters that look like a space, and the separator of vimsapp's own rows.
var blanks = strings.NewReplacer("·", "-", "\u2800", " ", "\u3164", " ", "\uffa0", " ", "\u115f", " ", "\u1160", " ")

// brief makes a plugin's text safe to show on one line, without the spaces or separators that
// could make it look like something else.
func brief(s string, w int) string {
	n := 0
	for i := range s { // first of all: a plugin can send megabytes, and cut is slow with some characters
		if n++; n > 4*w {
			s = s[:i]
			break
		}
	}
	s = blanks.Replace(text.CleanLine(s))
	return cut(strings.Join(strings.Fields(s), " "), w)
}

func (p *plugins) scan() {
	var err error
	p.found, p.broken = plugin.Find(p.dir)
	if p.pins, err = p.inst.Pins(); err != nil {
		p.broken["plugins.lock"] = err
	}
}

func (p *plugins) folder(name string) string { return filepath.Join(p.dir, name) }

func (p *plugins) names() []string {
	var out []string
	for n := range p.found {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// updatePlugins handles the messages above.
func (m *model) updatePlugins(msg tea.Msg) tea.Cmd {
	p := m.plug
	if p == nil {
		return nil
	}
	wait := func() tea.Msg { <-p.mgr.Changes(); return pluginsChangedMsg{} }
	switch msg := msg.(type) {
	case pluginsStartMsg:
		var notes []string
		gone, err := p.inst.Repair(p.grants.Forget)
		if err != nil {
			notes = append(notes, "plugins.lock: "+brief(err.Error(), 200))
		}
		for _, n := range gone {
			if p.inst.Exists(n) {
				notes = append(notes, n+" is off: its folder is not the one you installed · :plugin enable "+n)
			}
		}
		p.scan()
		for _, n := range p.names() {
			pl := p.found[n]
			switch {
			case slices.Contains(gone, n): // not the plugin that was approved
			case p.grants.Enabled(pl.Manifest):
				if err := p.mgr.Start(pl); err != nil {
					notes = append(notes, n+": "+brief(err.Error(), 200))
				}
			case p.grants.On(n):
				notes = append(notes, n+" is off: it wants new permissions · :plugin enable "+n)
			}
		}
		if len(notes) > 0 {
			m.status = strings.Join(notes, " · ")
		}
		return wait
	case pluginsChangedMsg:
		live := p.mgr.Live
		p.cmds = slices.DeleteFunc(p.cmds, func(f pluginFunc) bool { return !live(f.ref) })
		p.keys = slices.DeleteFunc(p.keys, func(f pluginFunc) bool { return !live(f.ref) })
		p.events = slices.DeleteFunc(p.events, func(e pluginEvent) bool { return !live(e.ref) })
		p.timers = slices.DeleteFunc(p.timers, func(t pluginTimer) bool { return !live(t.ref) })
		maps.DeleteFunc(p.marks, func(_ string, k pluginMark) bool { return !live(k.ref) })
		maps.DeleteFunc(p.status, func(_ string, s pluginStatus) bool { return !live(s.ref) })
		m.dropPluginThemes(live)
		for _, n := range p.names() {
			if s, ok := p.mgr.Status(n); ok && s.State == plugin.Failed && p.told[n] != s.Instance {
				p.told[n] = s.Instance
				m.status = "plugin " + n + " stopped · :plugin log " + n + " · " + brief(s.Reason, 100)
			}
		}
		return wait
	case pluginDoneMsg:
		delete(p.busy, msg.name)
		p.scan()
		m.status = msg.status
	case pluginCallMsg:
		if msg.ctx.Err() != nil {
			return nil // the plugin was stopped meanwhile
		}
		v, err := msg.do()
		msg.reply <- pluginReply{v, err}
		cmd := p.next
		p.next = nil
		if len(p.timers) > 0 && !p.ticking {
			p.ticking = true
			return tea.Batch(cmd, pluginTick())
		}
		return cmd
	case pluginGotMsg:
		m.pluginGot(msg)
	case draftCheckedMsg:
		return m.draftChecked(msg)
	case pluginTickMsg:
		p.tick(time.Now())
		if p.ticking = len(p.timers) > 0; p.ticking {
			return pluginTick()
		}
	}
	return nil
}

var commandRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,29}$`)

// builtin are the words that commands of vimsapp start with, now or probably later.
var builtin = []string{"b", "buffer", "colo", "colorscheme", "set", "plugin", "plugins", "q", "qa", "wq", "quit", "read", "history", "older",
	"help", "theme", "send", "file", "search", "reply", "react", "edit", "delete", "unread", "exit"}

func (m *model) commandFree(name string) error {
	if !commandRE.MatchString(name) {
		return errors.New("a command is 2 to 30 of a-z, 0-9 and -, and starts with a letter")
	}
	if slices.Contains(builtin, name) {
		return fmt.Errorf(":%s belongs to vimsapp", name)
	}
	// neither what the user types for a command of vimsapp: its start, or what finds only it
	finds := 0
	for _, c := range m.builtinCommands() {
		for _, w := range strings.Fields(c.cmd + " " + c.also) {
			if strings.HasPrefix(w, name) || strings.HasPrefix(strings.TrimPrefix(w, "no"), name) {
				return fmt.Errorf(":%s is short for :%s", name, c.cmd)
			}
		}
		desc, _, _ := strings.Cut(c.desc, " · now ") // the same names for every user, whatever is on
		if strings.Contains(strings.ToLower(c.cmd+" "+c.also+" "+desc), name) {
			finds++
		}
	}
	if finds == 1 {
		return fmt.Errorf(":%s already finds a command of vimsapp", name)
	}
	return nil
}

func (m *model) keyFree(name string) error {
	if r := []rune(name); len(r) != 1 || r[0] <= ' ' || r[0] > unicode.MaxASCII || !unicode.IsPrint(r[0]) {
		return errors.New("a key is one letter, digit or sign")
	}
	return nil
}

// addPluginFunc is vimsapp.command(name, description, function) and vimsapp.key(...).
func (m *model) addPluginFunc(c plugin.Call, to *[]pluginFunc, free func(string) error) error {
	var f pluginFunc
	var fn plugin.FnRef
	if err := c.Decode(&f.name, &f.desc, &fn); err != nil {
		return err
	}
	if fn.Fn == 0 {
		return errors.New("needs a name, a description and a function")
	}
	if err := free(f.name); err != nil {
		return err
	}
	f.desc, f.ref = brief(f.desc, 60), c.Ref(fn)
	mine := 0
	for i, old := range *to {
		if old.ref.Plugin == c.Plugin {
			mine++
		}
		if old.name != f.name {
			continue
		}
		if old.ref.Plugin != c.Plugin {
			return fmt.Errorf("%s is already used by the plugin %s", f.name, old.ref.Plugin)
		}
		(*to)[i] = f
		return nil
	}
	if mine >= 50 {
		return errors.New("too many commands or keys")
	}
	*to = append(*to, f)
	return nil
}

// runPlugin calls a plugin's function because of what the user just did.
func (m *model) runPlugin(f pluginFunc, args ...any) {
	if err := m.plug.mgr.Invoke(f.ref, &plugin.Action{Chat: m.openJID, At: time.Now()}, args...); err != nil {
		m.status = "plugin " + brief(err.Error(), 200)
	}
}

// pluginCommand finds the plugin command that typed runs, and what follows its name.
func (m *model) pluginCommand(typed string) (f pluginFunc, arg string, ok bool) {
	if m.plug == nil {
		return f, "", false
	}
	name, arg, _ := strings.Cut(typed, " ")
	i := slices.IndexFunc(m.plug.cmds, func(f pluginFunc) bool { return f.name == name })
	if i < 0 {
		return f, "", false
	}
	return m.plug.cmds[i], strings.TrimSpace(arg), true
}

// pluginKey runs the key pressed after Space p.
func (m *model) pluginKey(s string) {
	for _, f := range m.plug.keys {
		if f.name == s {
			m.runPlugin(f)
			return
		}
	}
	if s != "esc" {
		m.status = "no plugin uses Space p " + text.CleanLine(s)
	}
}

func (m *model) pluginKeyHint() string {
	if m.plug == nil || len(m.plug.keys) == 0 {
		return "no plugin has added a key"
	}
	var out []string
	for _, f := range m.plug.keys {
		out = append(out, f.name+" "+f.ref.Plugin+": "+f.desc)
	}
	return "<leader> p  " + strings.Join(out, " · ")
}

// listPlugins notes the rows for the command list that is being opened.
func (m *model) listPlugins() {
	p := m.plug
	if p == nil {
		return
	}
	p.rows, p.subRows = nil, nil
	for _, f := range p.cmds { // care: what it does is only known to the plugin
		p.rows = append(p.rows, command{cmd: f.name, desc: f.ref.Plugin + ": " + f.desc, care: true})
	}
	for _, n := range p.names() {
		word, desc := p.state(n)
		if p.grants.On(n) {
			p.subRows = append(p.subRows, command{cmd: "plugin disable " + n, desc: "turn off · now " + word, care: true},
				command{cmd: "plugin enable " + n, desc: "start again, with its files as they are now", care: true})
		} else {
			p.subRows = append(p.subRows, command{cmd: "plugin enable " + n, desc: "turn on · " + desc, care: true})
		}
		p.subRows = append(p.subRows, command{cmd: "plugin log " + n, desc: "what it printed, and why it stopped"})
		p.subRows = append(p.subRows, p.installRows(n)...)
	}
	p.subRows = append(p.subRows, command{cmd: "plugin add", desc: "install one from GitHub, as in :plugin add user/repo", arg: true})
}

// state is a word for what the plugin is doing, and its description.
func (p *plugins) state(name string) (word, desc string) {
	pl := p.found[name]
	s, ok := p.mgr.Status(name)
	switch {
	case ok && s.State == plugin.Running:
		word = "on"
	case p.grants.On(name) && len(p.grants.Missing(pl.Manifest)) > 0:
		word = "wants more permissions"
	case ok && s.State == plugin.Failed && p.grants.On(name):
		word = "stopped"
	default:
		word = "off"
	}
	return word, brief(pl.Description, 60)
}

// execPlugin is ":plugin" and what follows it.
func (m *model) execPlugin(args string) tea.Cmd {
	p := m.plug
	if p == nil {
		m.status = "plugins are off: see the message vimsapp printed when it started"
		return nil
	}
	verb, name, _ := strings.Cut(args, " ")
	name = strings.TrimSpace(name)
	if verb == "" || verb == "list" {
		p.scan()
		p.page = "list"
		return nil
	}
	if !validVerb(verb) {
		m.status = "use :plugin, or :plugin add, update, remove, enable, disable or log"
		return nil
	}
	if verb == "add" {
		return m.addPlugin(name)
	}
	if !plugin.ValidName(name) {
		m.status = "which plugin? :plugin lists them"
		return nil
	}
	if verb != "log" && p.busy[name] { // one at a time, or the later one could be undone
		m.status = name + " is still starting or stopping"
		return nil
	}
	switch verb {
	case "update":
		return m.updatePlugin(name)
	case "remove":
		m.removePlugin(name)
		return nil
	case "disable":
		if !p.grants.On(name) {
			m.status = name + " is not on"
			return nil
		}
		p.busy[name] = true
		last := p.goodbyes(name)
		return func() tea.Msg {
			p.sayGoodbye(last) // while it still may do things
			err := p.grants.Disable(name)
			p.mgr.Stop(name) // also if saving failed
			if err != nil {
				return pluginDoneMsg{name, name + " is stopped, but will start again next time: " + brief(err.Error(), 200)}
			}
			return pluginDoneMsg{name, name + " is off"}
		}
	}
	if _, ok := p.pins[name]; ok && verb == "enable" { // its folder may have been replaced since the start
		if _, err := p.inst.Repair(p.grants.Forget); err != nil {
			m.status = name + ": " + brief(err.Error(), 200)
			return nil
		}
	}
	// read now and not in a tea.Cmd: a question that came up later could take a key meant for
	// something else as its answer
	pl, err := plugin.Read(filepath.Join(p.dir, name))
	if verb == "log" {
		if _, ran := p.mgr.Status(name); !ran && err != nil {
			m.status = name + ": " + brief(err.Error(), 200)
			return nil
		}
		p.page = "log " + name
		return nil
	}
	if err != nil {
		m.status = name + ": " + brief(err.Error(), 200)
		return nil
	}
	if p.found == nil {
		p.found = map[string]*plugin.Plugin{}
	}
	p.found[name] = pl
	if p.grants.Enabled(pl.Manifest) {
		return m.startPlugin(pl)
	}
	added := p.grants.Missing(pl.Manifest)
	if len(added) == len(pl.Permissions) {
		added = nil // none was approved before, so there is nothing to tell apart
	}
	p.ask = &question{pl: pl, added: added, title: "Turn on the plugin " + pl.Name + "?", perms: true, verb: "turn on", no: pl.Name + " was not turned on",
		yes: func() tea.Cmd { return m.startPlugin(pl) }}
	if p.store.HasData(name) && !p.grants.Known(name) {
		p.ask.notes = []string{"It can read what an earlier plugin with this name stored here."}
	}
	return nil
}

// startPlugin turns a plugin on, which the user has agreed to, or starts it again.
func (m *model) startPlugin(pl *plugin.Plugin) tea.Cmd {
	p := m.plug
	m.status = "starting " + pl.Name + "…"
	p.busy[pl.Name] = true
	last := p.goodbyes(pl.Name)
	return func() tea.Msg {
		p.sayGoodbye(last)
		p.mgr.Stop(pl.Name)
		if err := p.grants.Enable(pl.Manifest); err != nil {
			return pluginDoneMsg{pl.Name, pl.Name + ": " + brief(err.Error(), 200)}
		}
		if err := p.mgr.Start(pl); err != nil {
			return pluginDoneMsg{pl.Name, brief(err.Error(), 200)}
		}
		return pluginDoneMsg{pl.Name, pl.Name + " is on"}
	}
}

// keyPluginPage handles a key while a question or page about plugins is shown. It reports
// whether the key was used up.
func (m *model) keyPluginPage(k tea.KeyMsg, s string) (bool, tea.Cmd) {
	p := m.plug
	if p == nil {
		return false, nil
	}
	if q := p.ask; q != nil {
		if time.Since(q.appear) < readTime {
			return true, nil // it came up by itself: the key was meant for something else
		}
		p.ask = nil
		if s != "y" || k.Paste {
			m.status = q.no
			return true, nil
		}
		if !m.askFits(q, m.logHeight()) {
			m.status = "make the window larger first: the question has to fit"
			return true, nil
		}
		return true, q.yes()
	}
	if p.getting != nil {
		m.status = p.giveUp()
		return true, nil
	}
	if p.page != "" {
		p.page = ""
		if m.focusOn == "list" && slices.Contains([]string{"l", "right", "i", "a"}, s) {
			return true, nil // the page covered the chat that these would open
		}
		return s == "esc" || s == "q" || s == "enter", nil // other keys also do what they do
	}
	return false, nil
}

// pluginPage is the question or page to show instead of the chats, h rows high, or nil.
func (m *model) pluginPage(h int) []string {
	p := m.plug
	if p == nil || (p.ask == nil && p.page == "") {
		return nil
	}
	var lines []string
	switch {
	case p.ask != nil:
		lines = m.askLines(p.ask)
		if !m.askFits(p.ask, h) {
			lines = []string{" make the window larger to answer the question about " + p.ask.pl.Name}
		}
	case p.getting != nil:
		lines = p.gettingLines(m)
	case p.page == "list":
		if lines = m.pluginListLines(); len(lines) > h && h > 1 {
			more := fmt.Sprintf("  … %d more lines: make the window taller", len(lines)-h+1)
			lines = append(lines[:h-1], m.sty(m.th().Warn, m.th().Bg).Render(more))
		}
	default:
		lines = m.pluginLogLines(strings.TrimPrefix(p.page, "log "), h)
	}
	out := make([]string, h)
	copy(out, lines)
	return out
}

func (m *model) pluginTitle(s string) string {
	t := m.th()
	return m.sty(t.Active, t.Bg).Bold(true).Render("  " + s)
}

// askFits reports whether all of the question can be read.
func (m *model) askFits(q *question, h int) bool {
	return m.w >= 30 && len(m.askLines(q)) <= h
}

// askLines is a question about a plugin. Nothing in it is cut.
func (m *model) askLines(q *question) []string {
	t, pl := m.th(), q.pl
	row := func(mark, s, color string) []string {
		var out []string
		for i, part := range wrap(s, max(10, m.w-6)) {
			if i > 0 {
				mark = strings.Repeat(" ", ansi.StringWidthWc(mark))
			}
			out = append(out, m.sty(color, t.Bg).Render("  "+mark+part))
		}
		return out
	}
	lines := append([]string{""}, row("", q.title, t.Active)...)
	lines = append(lines, "")
	for _, n := range q.notes {
		color := t.Fg
		if strings.HasSuffix(n, "LOST.") {
			color = t.Warn
		}
		lines = append(lines, row("", n, color)...)
	}
	if len(q.notes) > 0 {
		lines = append(lines, "")
	}
	if pl.Description != "" {
		lines = append(lines, row("", "It says: "+pl.Description, t.Dim)...)
		lines = append(lines, "")
	}
	if !q.perms {
		return append(lines, row("", "y: "+q.verb+" · any other key: no", t.Active)...)
	}
	if len(pl.Permissions) == 0 {
		lines = append(lines, row("", "It asks for no permissions: it can add commands, keys and themes, and show text.", t.Fg)...)
	} else {
		lines = append(lines, row("", "It will be able to:", t.Fg)...)
		for _, perm := range pl.Permissions {
			desc, err := plugin.Describe(perm)
			if err != nil { // Read refuses these
				desc = perm
			}
			color := t.Fg
			if strings.HasPrefix(perm, "run:") {
				color = t.Warn
			}
			if slices.Contains(q.added, perm) {
				desc += " (new)"
			}
			lines = append(lines, row("• ", desc, color)...)
		}
	}
	lines = append(lines, "")
	return append(lines, row("", "Only turn on plugins you trust.  y: "+q.verb+" · any other key: no", t.Active)...)
}

func (m *model) pluginListLines() []string {
	t, p := m.th(), m.plug
	lines := []string{"", m.pluginTitle("Plugins · any key to close"), ""}
	for _, n := range p.names() {
		word, desc := p.state(n)
		color := t.Dim
		switch word {
		case "on":
			color = t.Active
		case "stopped", "wants more permissions":
			color = t.Warn
		}
		perms, from := "no permissions", ""
		if pin, ok := p.pins[n]; ok {
			from = " · github.com/" + pin.Source + " (" + short(pin.Commit) + ")"
		}
		if l := p.found[n].Permissions; len(l) > 0 {
			perms = strings.Join(l, ", ")
		}
		lines = append(lines, m.sty(t.Me, t.Bg).Render(fmt.Sprintf("  %-20s ", n))+m.sty(color, t.Bg).Render(word)+m.sty(t.Fg, t.Bg).Render("  "+desc),
			m.sty(t.Dim, t.Bg).Render("    version "+version(p.found[n])+from))
		for _, part := range wrap(perms, max(10, m.w-6)) {
			lines = append(lines, m.sty(t.Dim, t.Bg).Render("    "+part))
		}
	}
	var bad []string
	for n := range p.broken {
		bad = append(bad, n)
	}
	slices.Sort(bad)
	for _, n := range bad {
		lines = append(lines, m.sty(t.Warn, t.Bg).Render("  "+brief(n, 40)+" can't be used: "+brief(p.broken[n].Error(), 200)))
	}
	if len(p.found)+len(bad) == 0 {
		lines = append(lines, m.sty(t.Fg, t.Bg).Render("  There are none yet. Get one with :plugin add user/repo, or make a folder with plugin.json and init.lua in:"))
	}
	return append(lines, "", m.sty(t.Dim, t.Bg).Render("  folder: "+text.CleanLine(p.dir)), m.sty(t.Dim, t.Bg).Render("  :plugin add user/repo · :plugin update, remove, enable, disable or log, and a name"))
}

func (m *model) pluginLogLines(name string, h int) []string {
	t := m.th()
	lines := []string{"", m.pluginTitle("Log of " + name + " · any key to close"), m.sty(t.Dim, t.Bg).Render("  what it printed itself starts with >"), ""}
	log := m.plug.mgr.Log(name)
	if len(log) == 0 {
		log = []string{"nothing yet"}
	}
	for _, l := range log[max(0, len(log)-max(1, h-len(lines))):] {
		lines = append(lines, m.sty(t.Fg, t.Bg).Render("  "+l))
	}
	return lines
}

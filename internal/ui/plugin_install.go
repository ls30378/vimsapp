package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/text"
)

// :plugin add, update and remove. Each asks first, and nothing changes before the yes.

// question waits for the user's yes about a plugin.
type question struct {
	pl     *plugin.Plugin
	title  string
	notes  []string // below the title
	perms  bool     // list what the plugin will be able to do
	added  []string // those that are marked as new
	verb   string   // what y does
	no     string   // the status after any other key
	yes    func() tea.Cmd
	appear time.Time // when it came up by itself, or zero if a key just asked for it
}

// getting is a download the user is waiting for, on a page of its own.
type getting struct {
	what   string
	cancel context.CancelFunc
}

type pluginGotMsg struct {
	get    *getting
	source string
	d      *plugin.Download // nil if there is nothing newer
	err    error
	old    *plugin.Plugin // what it updates, or nil
	from   plugin.Pin
	edited bool // the user changed the files of old, or added some
}

func short(commit string) string { return commit[:min(7, len(commit))] }

// getPlugin downloads the newest version of source, for a new plugin or to update old.
func (m *model) getPlugin(msg pluginGotMsg) tea.Cmd {
	p := m.plug
	ctx, cancel := context.WithCancel(context.Background())
	msg.get = &getting{what: msg.source, cancel: cancel}
	p.getting, p.page = msg.get, "getting"
	return func() tea.Msg {
		defer cancel()
		msg.d, msg.err = p.inst.Fetch(ctx, msg.source, msg.from.Commit)
		return msg
	}
}

// addPlugin is ":plugin add USER/REPO".
func (m *model) addPlugin(source string) tea.Cmd {
	if !plugin.ValidSource(source) {
		m.status = "use :plugin add USER/REPO, with the names from github.com"
		return nil
	}
	return m.getPlugin(pluginGotMsg{source: source})
}

// updatePlugin is ":plugin update NAME".
func (m *model) updatePlugin(name string) tea.Cmd {
	pin, err := m.plug.inst.Own(name)
	if err != nil {
		m.status = brief(err.Error(), 200)
		return nil
	}
	old, err := plugin.Read(m.plug.folder(name))
	if err != nil {
		m.status = name + ": " + brief(err.Error(), 200) + " · remove it and add it again"
		return nil
	}
	return m.getPlugin(pluginGotMsg{source: pin.Source, old: old, from: pin, edited: old.Sum() != pin.Sum || m.plug.inst.Extra(old)})
}

// pluginGot asks about what was downloaded.
func (m *model) pluginGot(msg pluginGotMsg) {
	p := m.plug
	if p.getting != msg.get {
		return // the user gave up waiting
	}
	p.getting, p.page = nil, ""
	d := msg.d
	switch {
	case msg.err != nil:
		m.status = msg.source + ": " + brief(msg.err.Error(), 200)
		return
	case d == nil:
		m.status = msg.old.Name + " is up to date"
		return
	case p.busy[d.Name]:
		m.status = d.Name + " is still starting or stopping"
		return
	}
	q := &question{pl: d.Plugin, perms: true, appear: time.Now()}
	if msg.old == nil {
		if p.inst.Exists(d.Name) {
			m.status = "there is already a plugin " + d.Name + " · :plugin remove " + d.Name + " first"
			return
		}
		q.title = "Install the plugin " + d.Name + " and turn it on?"
		q.notes = []string{"From github.com/" + d.Source + ", version " + version(d.Plugin) + " (" + short(d.Commit) + ")"}
		if p.store.HasSettings(d.Name) {
			q.notes = append(q.notes, "It can read the settings you wrote in plugin-settings/"+d.Name+".json.")
		}
		q.verb, q.no = "install", d.Name+" was not installed"
		q.yes = func() tea.Cmd { return m.installPlugin(d) }
		p.ask = q
		return
	}
	if d.Name != msg.old.Name {
		m.status = msg.old.Name + " is now called " + d.Name + ": remove it, then :plugin add " + msg.source
		return
	}
	q.title = "Update the plugin " + d.Name + "?"
	q.notes = []string{fmt.Sprintf("From version %s (%s) to %s (%s)", version(msg.old), short(msg.from.Commit), version(d.Plugin), short(d.Commit)),
		"See the changes: github.com/" + d.Source + "/compare/" + short(msg.from.Commit) + "..." + short(d.Commit)}
	if msg.edited {
		q.notes = append(q.notes, "You changed or added files in its folder. The whole folder is replaced, so yours will be LOST.")
	}
	q.added = slices.DeleteFunc(slices.Clone(d.Permissions), func(s string) bool { return slices.Contains(msg.old.Permissions, s) })
	changes := msg.old.Changes(d.Plugin)
	if n := len(changes) - 8; n > 0 {
		changes = append(changes[:8], fmt.Sprintf("and %d more files", n))
	}
	if len(changes) == 0 {
		changes = []string{"none that vimsapp uses"}
	}
	q.notes = append(q.notes, "Files, with lines added and removed: "+strings.Join(changes, ", "))
	q.verb, q.no = "update", d.Name+" stays as it is"
	q.yes = func() tea.Cmd { return m.replacePlugin(d, msg.old, msg.edited) }
	p.ask = q
}

func version(pl *plugin.Plugin) string {
	if v := brief(pl.Version, 20); v != "" {
		return v
	}
	return "?"
}

// done makes the message that ends work on a plugin.
func done(name, ok string, err error) tea.Msg {
	if err != nil {
		return pluginDoneMsg{name, name + ": " + brief(err.Error(), 200)}
	}
	return pluginDoneMsg{name, ok}
}

func (m *model) installPlugin(d *plugin.Download) tea.Cmd {
	p := m.plug
	m.status, p.busy[d.Name] = "installing "+d.Name+"…", true
	p.found[d.Name] = d.Plugin // so that it is named if it fails at once
	return func() tea.Msg {
		p.mgr.Stop(d.Name) // one whose folder was deleted by hand
		// what the user let an earlier plugin with this name do, and what that one stored, is not for this one
		err := errors.Join(p.grants.Forget(d.Name), p.store.Forget(d.Name))
		if err == nil {
			err = p.inst.Install(d, nil)
		}
		if err != nil {
			return done(d.Name, "", fmt.Errorf("not installed: %w", err))
		}
		if err = p.grants.Enable(d.Manifest); err == nil {
			err = p.mgr.Start(d.Plugin)
		}
		if err != nil {
			err = fmt.Errorf("installed, but not on: %w", err)
		}
		return done(d.Name, d.Name+" is installed and on", err)
	}
}

func (m *model) replacePlugin(d *plugin.Download, old *plugin.Plugin, edited bool) tea.Cmd {
	p := m.plug
	m.status, p.busy[d.Name] = "updating "+d.Name+"…", true
	last := p.goodbyes(d.Name)
	return func() tea.Msg {
		if !edited && p.inst.Extra(old) { // the question didn't say that they would be lost
			return done(d.Name, "", errors.New("not updated: files were added to its folder just now"))
		}
		if err := p.inst.Install(d, old); err != nil {
			return done(d.Name, "", fmt.Errorf("not updated: %w", err)) // the old one goes on
		}
		if !p.grants.On(d.Name) {
			return done(d.Name, d.Name+" is updated, and still off", nil)
		}
		p.sayGoodbye(last)
		p.mgr.Stop(d.Name)
		err := p.grants.Enable(d.Manifest)
		if err == nil {
			err = p.mgr.Start(d.Plugin)
		}
		if err != nil {
			err = fmt.Errorf("updated, but not on: %w", err)
		}
		return done(d.Name, d.Name+" is updated", err)
	}
}

// removePlugin is ":plugin remove NAME".
func (m *model) removePlugin(name string) {
	p := m.plug
	pin, err := p.inst.Own(name)
	if err != nil {
		m.status = brief(err.Error(), 100) + " · to remove it, delete " + text.CleanLine(p.folder(name))
		return
	}
	q := &question{title: "Remove the plugin " + name + "?", verb: "remove", no: name + " was not removed",
		notes: []string{"It came from github.com/" + pin.Source + ".", "This deletes its folder, " + text.CleanLine(p.folder(name)) + ", and what it stored."}}
	if pl, err := plugin.Read(p.folder(name)); err != nil || pl.Sum() != pin.Sum || p.inst.Extra(pl) {
		q.notes = append(q.notes, "You changed or added files in its folder. They will be LOST.")
	}
	q.pl = &plugin.Plugin{Manifest: plugin.Manifest{Name: name}}
	q.yes = func() tea.Cmd {
		m.status, p.busy[name] = "removing "+name+"…", true
		last := p.goodbyes(name)
		return func() tea.Msg {
			p.sayGoodbye(last)
			err := p.grants.Forget(name)
			p.mgr.Stop(name) // also if saving failed
			if err == nil {
				err = p.inst.Remove(name)
			}
			if err != nil {
				return done(name, "", fmt.Errorf("stopped, but not removed: %w", err))
			}
			if err = p.store.Forget(name); err != nil {
				err = fmt.Errorf("removed, but not what it stored: %w", err)
			}
			return done(name, name+" is removed", err)
		}
	}
	p.ask = q
}

func (p *plugins) gettingLines(m *model) []string {
	t := m.th()
	return []string{"", m.pluginTitle("Getting " + p.getting.what + " from GitHub…"), "", m.sty(t.Dim, t.Bg).Render("  any key to stop")}
}

// giveUp stops waiting for a download.
func (p *plugins) giveUp() string {
	what := p.getting.what
	p.getting.cancel()
	p.getting, p.page = nil, ""
	return "stopped getting " + what
}

// installRows are the rows of the command list for an installed plugin.
func (p *plugins) installRows(name string) []command {
	pin, ok := p.pins[name]
	if !ok {
		return nil
	}
	return []command{{cmd: "plugin update " + name, desc: "get the newest version of github.com/" + pin.Source, care: true},
		{cmd: "plugin remove " + name, desc: "delete it", care: true}}
}

var pluginVerbs = []string{"add", "update", "remove", "enable", "disable", "log"}

func validVerb(verb string) bool { return slices.Contains(pluginVerbs, verb) }

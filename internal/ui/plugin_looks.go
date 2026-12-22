package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/ls30378/vimsapp/internal/plugin"
	"github.com/ls30378/vimsapp/internal/theme"
)

// How plugins change the looks: themes and a place in the status bar.

type pluginTheme struct {
	id  string
	ref plugin.Ref
}

type pluginStatus struct {
	text string
	ref  plugin.Ref
}

// addPluginTheme is vimsapp.theme(name, colours), with the colours as in the config file. Its id
// is PLUGIN/NAME, so no other plugin can take the place of one the user chose.
func (m *model) addPluginTheme(c plugin.Call) error {
	id, th, err := themeArgs(c)
	if err != nil {
		return err
	}
	p, mine := m.plug, 0
	for i, old := range p.themes {
		if old.ref.Plugin == c.Plugin {
			mine++
		}
		if old.id == id && old.ref.Plugin == c.Plugin {
			p.themes[i].ref, m.themes[id] = c.Ref(plugin.FnRef{}), th
			return nil
		}
	}
	if _, used := m.themes[id]; used { // in the config file
		return fmt.Errorf("there is already a theme %s", id)
	}
	if mine >= 20 {
		return errors.New("too many themes")
	}
	m.themes[id] = th
	m.themeIDs = append(m.themeIDs, id)
	p.themes = append(p.themes, pluginTheme{id, c.Ref(plugin.FnRef{})})
	return nil
}

// dropPluginThemes removes the themes of plugins that ended. If one is in use, th falls back
// and the choice stays saved for when the plugin runs again.
func (m *model) dropPluginThemes(live func(plugin.Ref) bool) {
	m.plug.themes = slices.DeleteFunc(m.plug.themes, func(t pluginTheme) bool {
		if live(t.ref) {
			return false
		}
		delete(m.themes, t.id)
		m.themeIDs = slices.DeleteFunc(m.themeIDs, func(id string) bool { return id == t.id })
		return true
	})
	m.pick = min(m.pick, len(m.themeIDs)-1)
}

// plainBar takes out what separates the parts of the status bar.
var plainBar = strings.NewReplacer("[", "(", "]", ")", "●", "•")

// setPluginStatus is vimsapp.status(text): the plugin's place in the status bar, "" for none.
func (p *plugins) setPluginStatus(c plugin.Call) error {
	var s string
	if err := c.Decode(&s); err != nil {
		return err
	}
	if s = brief(plainBar.Replace(s), 40); s == "" {
		delete(p.status, c.Plugin)
	} else {
		p.status[c.Plugin] = pluginStatus{s, c.Ref(plugin.FnRef{})}
	}
	return nil
}

// pluginStatusBar is what plugins show in the status bar, as much as fits in w cells. Each is in
// brackets with the plugin's name, so it can't pass for vimsapp.
func (m *model) pluginStatusBar(w int) string {
	if m.plug == nil {
		return ""
	}
	t, out := m.th(), ""
	for _, n := range slices.Sorted(maps.Keys(m.plug.status)) {
		s := m.sty(t.Dim, t.Bar).Render(" ["+n+" ") + m.sty(t.Fg, t.Bar).Render(m.plug.status[n].text) + m.sty(t.Dim, t.Bar).Render("]")
		if n := ansi.StringWidthWc(s); n < w {
			out, w = out+s, w-n
		}
	}
	return out
}

func themeArgs(c plugin.Call) (id string, th theme.Theme, err error) {
	var raw json.RawMessage
	if err = c.Decode(&id, &raw); err != nil {
		return "", th, err
	}
	if !plugin.ValidName(id) || len(raw) == 0 {
		return "", th, errors.New("needs a name of a-z, 0-9 and -, and a table of colours")
	}
	if th, err = theme.Custom(raw); err != nil {
		return "", th, err
	}
	if err = th.Check(); err != nil { // the config file may use other colours, plugins only these
		return "", th, err
	}
	th.Label = id + " (" + c.Plugin + ")"
	return c.Plugin + "/" + id, th, nil
}

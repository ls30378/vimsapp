package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// Grants remembers which plugins are on and what the user let each of them do.
type Grants struct {
	path string
	mu   sync.Mutex
	all  map[string]grant
}

type grant struct {
	Enabled     bool     `json:"enabled"`
	Permissions []string `json:"permissions"`
}

// LoadGrants reads the file at path. A damaged file is an error and not a fresh start, so it
// isn't overwritten; until it is repaired no plugin is allowed anything.
func LoadGrants(path string) (*Grants, error) {
	g := &Grants{path: path, all: map[string]grant{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &g.all); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if g.all == nil { // the file says null
		g.all = map[string]grant{}
	}
	return g, nil
}

// Enabled reports whether the plugin is on and everything it wants now was approved.
func (g *Grants) Enabled(m Manifest) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.all[m.Name].Enabled && len(g.missing(m)) == 0
}

// On reports whether the user turned the plugin on, even if it can't run for now because it
// wants something that isn't approved.
func (g *Grants) On(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.all[name].Enabled
}

// Known reports whether the user ever approved a plugin with this name, and it wasn't removed since.
func (g *Grants) Known(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.all[name]
	return ok
}

// Allowed reports whether the plugin is on, this version of it lists the permission, and the
// user approved it. All three, so turning it off works at once, and an update can't go on using something its list no longer shows.
func (g *Grants) Allowed(m Manifest, perm string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.all[m.Name].Enabled && slices.Contains(m.Permissions, perm) && slices.Contains(g.all[m.Name].Permissions, perm)
}

// Missing lists what the plugin wants and the user hasn't approved.
func (g *Grants) Missing(m Manifest) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.missing(m)
}

func (g *Grants) missing(m Manifest) []string {
	return slices.DeleteFunc(slices.Clone(m.Permissions), func(p string) bool {
		return slices.Contains(g.all[m.Name].Permissions, p)
	})
}

// Enable turns the plugin on with the permissions in m, which the user has just approved.
// Earlier ones it no longer wants are dropped, so asking for them again asks the user again.
func (g *Grants) Enable(m Manifest) error {
	return g.change(func() { g.all[m.Name] = grant{Enabled: true, Permissions: slices.Clone(m.Permissions)} })
}

// Disable turns the plugin off and keeps what was approved.
func (g *Grants) Disable(name string) error {
	return g.change(func() {
		if old, ok := g.all[name]; ok {
			g.all[name] = grant{Permissions: old.Permissions}
		}
	})
}

// Forget drops the plugin, so another one with its name starts without permissions.
func (g *Grants) Forget(name string) error {
	return g.change(func() { delete(g.all, name) })
}

// change applies f and saves. If saving fails, nothing changes.
func (g *Grants) change(f func()) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	old := make(map[string]grant, len(g.all))
	for k, v := range g.all {
		old[k] = v
	}
	f()
	if err := writeJSON(g.path, g.all); err != nil {
		g.all = old
		return err
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(b, '\n'))
}

// writeFile writes then renames, so a crash can't leave half a file.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp") // made with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone already after the rename
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

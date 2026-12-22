package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

const (
	maxStored   = 1 << 20 // bytes a plugin can keep
	maxSettings = 64 << 10
	maxKey      = 200
)

// Storage keeps what plugins want to remember, one file each, and reads the settings the user
// wrote for them. A plugin only ever gets to its own.
type Storage struct {
	dir string
	mu  sync.Mutex // for all
	all map[string]*stored
}

type stored struct {
	mu   sync.Mutex // its own, so that a plugin that writes a lot doesn't hold up the others
	data map[string]json.RawMessage
}

func (s *Storage) of(name string) *stored {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.all[name] == nil {
		s.all[name] = &stored{}
	}
	return s.all[name]
}

// NewStorage keeps its files in dir/plugin-data and reads settings from dir/plugin-settings.
func NewStorage(dir string) *Storage {
	return &Storage{dir: dir, all: map[string]*stored{}}
}

// Funcs are vimsapp.store.get(key), vimsapp.store.set(key, value) and vimsapp.settings().
func (s *Storage) Funcs() map[string]Func {
	return map[string]Func{
		"store.get": {Free, func(_ context.Context, c Call) (any, error) {
			var key string
			if err := c.Decode(&key); err != nil {
				return nil, err
			}
			st := s.of(c.Plugin)
			st.mu.Lock()
			defer st.mu.Unlock()
			data, err := s.load(c.Plugin, st)
			if err != nil || data[key] == nil {
				return nil, err
			}
			return data[key], nil
		}},
		"store.set": {Free, func(_ context.Context, c Call) (any, error) {
			var key string
			var v json.RawMessage
			if err := c.Decode(&key, &v); err != nil {
				return nil, err
			}
			return nil, s.set(c.Plugin, key, v)
		}},
		"settings": {Free, func(_ context.Context, c Call) (any, error) { return s.settings(c.Plugin) }},
	}
}

func (s *Storage) file(name string) string {
	return filepath.Join(s.dir, "plugin-data", name+".json")
}

// load returns what the plugin stored. A damaged file is an error, so it isn't overwritten.
func (s *Storage) load(name string, st *stored) (map[string]json.RawMessage, error) {
	if st.data != nil {
		return st.data, nil
	}
	data := map[string]json.RawMessage{}
	if err := readJSON(s.file(name), maxStored, &data); err != nil {
		return nil, err
	}
	if data == nil { // the file says null
		data = map[string]json.RawMessage{}
	}
	st.data = data
	return data, nil
}

func (s *Storage) set(name, key string, v json.RawMessage) error {
	if key == "" || len(key) > maxKey {
		return fmt.Errorf("a key has 1 to %d bytes", maxKey)
	}
	if bytes.Contains(v, []byte(`"$fn"`)) {
		return errors.New("a function can't be stored")
	}
	st := s.of(name)
	st.mu.Lock()
	defer st.mu.Unlock()
	data, err := s.load(name, st)
	if err != nil {
		return err
	}
	old, had := data[key]
	if len(v) == 0 || string(v) == "null" {
		if !had {
			return nil
		}
		delete(data, key)
	} else {
		data[key] = v
	}
	b, err := json.Marshal(data)
	if err == nil && len(b) > maxStored { // what is in the file counts, so it can always be read again
		err = fmt.Errorf("a plugin can store at most %d MB", maxStored>>20)
	}
	if err == nil {
		err = writeFile(s.file(name), b)
	}
	if err != nil { // as it was
		if delete(data, key); had {
			data[key] = old
		}
	}
	return err
}

// HasSettings reports whether the user wrote settings for a plugin of this name.
func (s *Storage) HasSettings(name string) bool {
	_, err := os.Lstat(filepath.Join(s.dir, "plugin-settings", name+".json"))
	return err == nil
}

// HasData reports whether a plugin of this name stored something.
func (s *Storage) HasData(name string) bool {
	_, err := os.Lstat(s.file(name))
	return err == nil
}

// Forget deletes what the plugin stored, but not the settings the user wrote for it. The plugin
// must not be running.
func (s *Storage) Forget(name string) error {
	st := s.of(name)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.data = nil
	if err := os.Remove(s.file(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// settings is what the user wrote in plugin-settings/NAME.json, or an empty table.
func (s *Storage) settings(name string) (any, error) {
	v := map[string]any{}
	err := readJSON(filepath.Join(s.dir, "plugin-settings", name+".json"), maxSettings, &v)
	if v == nil {
		v = map[string]any{}
	}
	return v, err
}

// readJSON reads a file of at most limit bytes into v, and leaves v alone if there is none.
func readJSON(path string, limit int64, v any) error {
	name := filepath.Base(path) // and not the whole path: the error goes to the plugin
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%s can't be read", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%s can't be opened", name)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return fmt.Errorf("%s is too large or can't be read", name)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

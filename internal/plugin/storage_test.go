package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func call(t *testing.T, s *Storage, plugin, fn string, args ...any) (string, error) {
	t.Helper()
	c := Call{Plugin: plugin}
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		c.Args = append(c.Args, b)
	}
	v, err := s.Funcs()[fn].Do(context.Background(), c)
	b, _ := json.Marshal(v)
	return string(b), err
}

func TestStorage(t *testing.T) {
	dir := t.TempDir()
	s := NewStorage(dir)
	if _, err := call(t, s, "a", "store.set", "n", map[string]any{"x": []int{1, 2}}); err != nil {
		t.Fatal(err)
	}
	s = NewStorage(dir) // a new start
	if v, err := call(t, s, "a", "store.get", "n"); err != nil || strings.Join(strings.Fields(v), "") != `{"x":[1,2]}` {
		t.Fatal(v, err)
	}
	if v, err := call(t, s, "b", "store.get", "n"); err != nil || v != "null" {
		t.Fatal("another plugin's data", v, err)
	}
	for name, args := range map[string][]any{
		"no key":     {"", 1},
		"long key":   {strings.Repeat("k", maxKey+1), 1},
		"a function": {"f", FnRef{1}},
		"too much":   {"big", strings.Repeat("x", maxStored)},
	} {
		if _, err := call(t, s, "a", "store.set", args...); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if v, _ := call(t, s, "a", "store.get", "big"); v != "null" {
		t.Fatal("kept although it failed")
	}
	if _, err := call(t, s, "a", "store.set", "n", nil); err != nil {
		t.Fatal(err)
	}
	if v, _ := call(t, NewStorage(dir), "a", "store.get", "n"); v != "null" {
		t.Fatal("not removed", v)
	}
	path := filepath.Join(dir, "plugin-data", "a.json")
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}
	if err := os.WriteFile(path, []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, NewStorage(dir), "a", "store.set", "n", 1); err == nil {
		t.Fatal("a damaged file was overwritten")
	}
}

func TestAFullStoreCanBeReadAgain(t *testing.T) {
	for name, v := range map[string]any{"zeros": make([]int, 500_000), "text": strings.Repeat("<", maxStored/6-100)} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := call(t, NewStorage(dir), "a", "store.set", "big", v); err != nil {
				t.Fatal(err)
			}
			s := NewStorage(dir)
			if _, err := call(t, s, "a", "store.set", "small", 1); err != nil {
				t.Fatal(err)
			}
			if got, err := call(t, s, "a", "store.get", "big"); err != nil || len(got) < 900_000 {
				t.Fatal(len(got), err)
			}
		})
	}
}

func TestSettings(t *testing.T) {
	dir := write(t, t.TempDir(), map[string]string{"plugin-settings/a.json": `{"every": 5}`, "plugin-settings/bad.json": `{`, "plugin-settings/none.json": `null`})
	s := NewStorage(dir)
	for name, want := range map[string]string{"a": `{"every":5}`, "missing": `{}`, "none": `{}`} {
		if v, err := call(t, s, name, "settings"); err != nil || v != want {
			t.Errorf("%s: %s %v", name, v, err)
		}
	}
	if _, err := call(t, s, "bad", "settings"); err == nil || !strings.Contains(err.Error(), "bad.json") || strings.Contains(err.Error(), dir) {
		t.Errorf("%v", err)
	}
}

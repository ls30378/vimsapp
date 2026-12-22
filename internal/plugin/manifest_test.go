package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func write(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, s := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestReadPlugin(t *testing.T) {
	dir := write(t, filepath.Join(t.TempDir(), "song"), map[string]string{
		"plugin.json":  `{"name":"song","version":"1.0","description":"a\u001b[31m\nb","permissions":["notify","run:date","media.read","notify"]}`,
		"init.lua":     "x = 1",
		"lib/util.lua": "y = 2",
		".git/x.lua":   "no",
		"README.md":    "no",
	})
	p, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) != 2 || p.Files["lib/util.lua"] != "y = 2" || !slices.Equal(p.Permissions, []string{"run:date", "media.read", "notify"}) {
		t.Fatalf("%+v", p)
	}
	if strings.ContainsAny(p.Description, "\x1b\n") {
		t.Fatalf("%q", p.Description)
	}
}

func TestReadRefusesBadPlugins(t *testing.T) {
	ok := `{"name":"song"}`
	outside := write(t, t.TempDir(), map[string]string{"secret.lua": "secret", "plugin.json": ok})
	for name, c := range map[string]struct {
		files map[string]string
		then  func(dir string) error
	}{
		"no manifest":     {files: map[string]string{"init.lua": ""}},
		"no init":         {files: map[string]string{"plugin.json": ok}},
		"other name":      {files: map[string]string{"plugin.json": `{"name":"other"}`, "init.lua": ""}},
		"app as name":     {files: map[string]string{"plugin.json": `{"name":"vimsapp"}`, "init.lua": ""}},
		"path as name":    {files: map[string]string{"plugin.json": `{"name":"../song"}`, "init.lua": ""}},
		"unknown right":   {files: map[string]string{"plugin.json": `{"name":"song","permissions":["everything"]}`, "init.lua": ""}},
		"too many rights": {files: map[string]string{"plugin.json": `{"name":"song","permissions":["run:a` + strings.Join(strings.Split("bcdefghijklmnopqrstuvwxyz", ""), `","run:`) + `"]}`, "init.lua": ""}},
		"too big":         {files: map[string]string{"plugin.json": ok, "init.lua": strings.Repeat("-", maxSource)}},
		"link out": {files: map[string]string{"plugin.json": ok, "init.lua": ""}, then: func(d string) error {
			return os.Symlink(filepath.Join(outside, "secret.lua"), filepath.Join(d, "a.lua"))
		}},
		"manifest link out": {files: map[string]string{"init.lua": ""}, then: func(d string) error {
			return os.Symlink(filepath.Join(outside, "plugin.json"), filepath.Join(d, "plugin.json"))
		}},
		"named pipe": {files: map[string]string{"plugin.json": ok, "init.lua": ""}, then: func(d string) error { return syscall.Mkfifo(filepath.Join(d, "a.lua"), 0o600) }},
	} {
		t.Run(name, func(t *testing.T) {
			dir := write(t, filepath.Join(t.TempDir(), "song"), c.files)
			if c.then != nil {
				if err := c.then(dir); err != nil {
					t.Fatal(err)
				}
			}
			if p, err := Read(dir); err == nil {
				t.Fatalf("accepted: %+v", p)
			}
		})
	}
}

func TestDescribe(t *testing.T) {
	for _, p := range []string{"messages.read", "run:notify-send", "net:api.example.com"} {
		if s, err := Describe(p); err != nil || s == "" || strings.Contains(s, "ALL your rights") != strings.HasPrefix(p, "run:") {
			t.Errorf("%s: %q %v", p, s, err)
		}
	}
	for _, p := range []string{"", "run", "run:", "run:/bin/sh", "run:../x", "run:a b", "run:-x", "net:", "net:localhost", "net:127.0.0.1", "net:x.local",
		"net:*.example.com", "net:example.com:80", "net:Example.com", "net:[::1]", "net:a..b", "messages.read:x", "notify\n"} {
		if s, err := Describe(p); err == nil {
			t.Errorf("%q accepted: %s", p, s)
		}
	}
}

func TestGrants(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf", "plugins.json")
	load := func() *Grants {
		t.Helper()
		g, err := LoadGrants(path)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	v1 := Manifest{Name: "song", Permissions: []string{"media.read"}}
	v2 := Manifest{Name: "song", Permissions: []string{"media.read", "profile.about"}}
	g := load()
	if g.Enabled(v1) || g.Enabled(Manifest{Name: "plain"}) {
		t.Fatal("a plugin is off until the user turns it on")
	}
	must(g.Enable(v1))
	if g = load(); !g.Enabled(v1) || !g.Allowed(v1, "media.read") || g.Allowed(Manifest{Name: "other", Permissions: v1.Permissions}, "media.read") {
		t.Fatal("not remembered")
	}
	if g.Enabled(v2) || !slices.Equal(g.Missing(v2), []string{"profile.about"}) || g.Allowed(v2, "profile.about") {
		t.Fatal("an update that wants more has to ask")
	}
	must(g.Enable(v2))
	if !g.Enabled(v1) || g.Allowed(v1, "profile.about") {
		t.Fatal("a permission the plugin no longer lists still works")
	}
	must(g.Enable(v1)) // wants less now, and later more again
	if g.Enabled(v2) {
		t.Fatal("a dropped permission came back by itself")
	}
	must(g.Disable("song"))
	must(g.Disable("never seen"))
	if g = load(); g.Enabled(v1) || len(g.Missing(v1)) != 0 || len(g.all) != 1 {
		t.Fatalf("%+v", g.all)
	}
	must(g.Forget("song"))
	if len(load().Missing(v1)) != 1 {
		t.Fatal("still allowed after being removed")
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi.Mode(), err)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestDamagedGrantsAreNotOverwritten(t *testing.T) {
	path := write(t, t.TempDir(), map[string]string{"p.json": `{"song":`})
	if g, err := LoadGrants(filepath.Join(path, "p.json")); err == nil || g != nil {
		t.Fatal("a damaged file should be an error")
	}
	blocked := write(t, t.TempDir(), map[string]string{"file": ""})
	g := &Grants{path: filepath.Join(blocked, "file", "p.json"), all: map[string]grant{}}
	if err := g.Enable(Manifest{Name: "song"}); err == nil || g.Enabled(Manifest{Name: "song"}) {
		t.Fatal("a grant that could not be saved must not count")
	}
}

func TestTheGuideHasAllPermissions(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "plugins.md"))
	if err != nil {
		t.Fatal(err)
	}
	for perm := range fixed {
		if !strings.Contains(string(b), "\n| `"+perm+"` |") {
			t.Errorf("%s is missing", perm)
		}
	}
	for _, limit := range []string{
		fmt.Sprintf("All files together can have %d MB, in at most %d Lua files", maxSource>>20, maxFiles),
		fmt.Sprintf("At most %d |", maxPerms),
		fmt.Sprintf("a plugin can store %d MB", maxStored>>20),
		fmt.Sprintf("of up to %d KB", maxSettings>>10),
		fmt.Sprintf("A key has up to %d bytes", maxKey),
		fmt.Sprintf("nested %d deep", maxDepth),
		fmt.Sprintf("may write %d KB", maxOutput>>10),
		fmt.Sprintf("an answer can have %d MB", maxBody>>20),
		fmt.Sprintf("It has %.0f seconds and", outsideLimit.Seconds()),
		fmt.Sprintf("compute for %.0f second.", softLimit.Seconds()),
		fmt.Sprintf("within %.0f seconds.", callLimit.Seconds()),
		fmt.Sprintf("%d MB, and %d MB for one text", memLimit>>20, maxString>>20),
		fmt.Sprintf("%d failed functions in a row", maxErrors),
	} {
		if !strings.Contains(string(b), limit) {
			t.Errorf("not in the guide: %s", limit)
		}
	}
	for _, name := range allowed[""] {
		if name != "_G" && name != "_VERSION" && !strings.Contains(string(b), "`"+name+"`") {
			t.Errorf("%s is missing", name)
		}
	}
}

package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type entry struct {
	name, body string
	kind       byte // tar.TypeReg if zero
}

// archive is what GitHub makes of a commit.
func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	put := func(h *tar.Header, body string) {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	put(&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "x"}}, "")
	put(&tar.Header{Typeflag: tar.TypeDir, Name: "repo-1/", Mode: 0o755}, "")
	for _, e := range entries {
		h := &tar.Header{Typeflag: e.kind, Name: "repo-1/" + e.name, Mode: 0o777}
		switch e.kind {
		case 0:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
			put(h, e.body)
		default:
			h.Linkname = e.body
			put(h, "")
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type github struct {
	in     *Installer
	commit string
	file   []byte
	stuck  error // of forget
}

func (g *github) forget(string) error { return g.stuck }

func (g *github) set(t *testing.T, n int, entries ...entry) {
	g.commit, g.file = fmt.Sprintf("%040d", n), archive(t, entries...)
}

func newGithub(t *testing.T) *github {
	g := &github{in: NewInstaller(t.TempDir())}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ana/song/info/refs":
			if g.commit == "" {
				fmt.Fprint(w, "001e# service=git-upload-pack\n0000", "0000")
				return
			}
			fmt.Fprintf(w, "001e# service=git-upload-pack\n00000100%s HEAD\x00caps\n003c%040d refs/heads/x\n0000", g.commit, 7)
		case "/ana/song/tar.gz/" + g.commit:
			_, _ = w.Write(g.file)
		case "/ana/broken/info/refs":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	g.in.Web, g.in.Archives = srv.URL, srv.URL
	return g
}

const songJSON = `{"name":"song","version":"1","permissions":["notify"]}`

func (g *github) get(t *testing.T) *Download {
	t.Helper()
	d, err := g.in.Fetch(t.Context(), "ana/song", "")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestInstallUpdateRemove(t *testing.T) {
	t.Parallel()
	g := newGithub(t)
	if _, err := g.in.Fetch(t.Context(), "ana/song", ""); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatal(err)
	}
	g.set(t, 1, entry{name: "plugin.json", body: songJSON}, entry{name: "init.lua", body: "a\nb\n"}, entry{name: "lib/u.lua", body: "u\n"},
		entry{name: "README.md", body: "hi"}, entry{name: "LINK.md", body: "/etc/passwd", kind: tar.TypeSymlink}, entry{name: ".github/x.lua", body: "x"}, entry{name: "lib/.x/y.lua", body: "x"})
	d := g.get(t)
	if d.Commit != g.commit || d.Source != "ana/song" || g.in.Exists("song") {
		t.Fatalf("%+v", d.Pin)
	}
	if entries, _ := os.ReadDir(g.in.dir); len(entries) != 0 {
		t.Fatal("something was written before the user agreed")
	}
	if err := g.in.Install(d, nil); err != nil {
		t.Fatal(err)
	}
	p, err := Read(g.in.folder("song"))
	if err != nil || p.Sum() != d.Pin.Sum || !slices.Equal(p.names(), []string{"init.lua", "lib/u.lua"}) {
		t.Fatal(p, err)
	}
	if pin, err := g.in.Own("song"); err != nil || pin != d.Pin {
		t.Fatal(pin, err)
	}
	if err := g.in.Install(d, nil); err == nil {
		t.Fatal("installed over another")
	}
	if d, err := g.in.Fetch(t.Context(), "ana/song", g.commit); d != nil || err != nil {
		t.Fatal("it is up to date", d, err)
	}

	g.set(t, 2, entry{name: "plugin.json", body: strings.Replace(songJSON, "1", "2", 1)}, entry{name: "init.lua", body: "a\nc\nd\n"}, entry{name: "new.lua", body: "n"})
	d2 := g.get(t)
	if got := p.Changes(d2.Plugin); !slices.Equal(got, []string{"plugin.json +1 -1", "init.lua +2 -1", "lib/u.lua (removed) +0 -1", "new.lua (new) +1 -0"}) {
		t.Fatal(got)
	}
	if err := g.in.Install(d2, p); err != nil {
		t.Fatal(err)
	}
	if p, err = Read(g.in.folder("song")); err != nil || p.Version != "2" || len(p.Files) != 2 {
		t.Fatal(p, err)
	}
	other := *d2
	other.Source = "eve/song"
	if err := g.in.Install(&other, p); err == nil {
		t.Fatal("updated from another source")
	}

	write(t, g.in.folder("mine"), map[string]string{"plugin.json": `{"name":"mine"}`, "init.lua": ""})
	if err := g.in.Remove("mine"); err == nil || !g.in.Exists("mine") {
		t.Fatal("the user made that one", err)
	}
	if err := g.in.Remove("song"); err != nil || g.in.Exists("song") {
		t.Fatal(err)
	}
	if _, err := g.in.Own("song"); err == nil {
		t.Fatal("still pinned")
	}
	left, _ := os.ReadDir(filepath.Join(g.in.dir, "plugins"))
	if len(left) != 1 || left[0].Name() != "mine" {
		t.Fatal(left)
	}
}

func TestRemoveDoesNotFollowLinks(t *testing.T) {
	t.Parallel()
	g := newGithub(t)
	g.set(t, 1, entry{name: "plugin.json", body: songJSON}, entry{name: "init.lua"})
	if err := g.in.Install(g.get(t), nil); err != nil {
		t.Fatal(err)
	}
	work := write(t, t.TempDir(), map[string]string{"init.lua": "my work"})
	if err := os.RemoveAll(g.in.folder("song")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(work, g.in.folder("song")); err != nil {
		t.Fatal(err)
	}
	if err := g.in.Remove("song"); err == nil {
		t.Fatal("removed a link the user made")
	}
	if _, err := os.Stat(filepath.Join(work, "init.lua")); err != nil {
		t.Fatal(err)
	}
}

func TestBadRepositories(t *testing.T) {
	t.Parallel()
	ok := []entry{{name: "plugin.json", body: songJSON}, {name: "init.lua", body: "x"}}
	many := slices.Clone(ok)
	for i := range maxFiles {
		many = append(many, entry{name: fmt.Sprintf("f%d.lua", i)})
	}
	for name, tt := range map[string]struct {
		entries []entry
		want    string
	}{
		"no manifest":       {ok[1:], "no plugin.json"},
		"no init":           {ok[:1], "no init.lua"},
		"bad right":         {[]entry{{name: "plugin.json", body: `{"name":"song","permissions":["all"]}`}, ok[1]}, "unknown permission"},
		"path as name":      {[]entry{{name: "plugin.json", body: `{"name":"../song"}`}, ok[1]}, "bad name"},
		"up":                {append(slices.Clone(ok), entry{name: "../../evil.lua", body: "x"}), "bad name"},
		"absolute":          {append(slices.Clone(ok), entry{name: "/evil.lua", body: "x"}), "bad name"},
		"backslash":         {append(slices.Clone(ok), entry{name: `..\evil.lua`, body: "x"}), "bad name"},
		"link":              {append(slices.Clone(ok), entry{name: "a.lua", body: "/etc/passwd", kind: tar.TypeSymlink}), "not a normal file"},
		"hard link":         {append(slices.Clone(ok), entry{name: "a.lua", body: "/etc/passwd", kind: tar.TypeLink}), "not a normal file"},
		"manifest link":     {[]entry{{name: "plugin.json", body: "x", kind: tar.TypeSymlink}, ok[1]}, "not a normal file"},
		"twice in a folder": {append(slices.Clone(ok), entry{name: "Lib/a.lua"}, entry{name: "lib/b.lua"}), "twice"},
		"same twice":        {append(slices.Clone(ok), ok[1]), "twice"},
		"a sentence":        {append(slices.Clone(ok), entry{name: "nothing changed (safe).lua"}), "bad name"},
		"twice":             {append(slices.Clone(ok), entry{name: "Init.lua", body: "x"}), "twice"},
		"submodules":        {append(slices.Clone(ok), entry{name: ".gitmodules", body: "x"}), "submodules"},
		"many files":        {many, "more than"},
		"large":             {append(slices.Clone(ok), entry{name: "a.lua", body: strings.Repeat("x", maxSource)}), "larger than 1 MB"},
		"a bomb":            {append(slices.Clone(ok), entry{name: "a.bin", body: strings.Repeat("x", maxArchive)}), "larger than 50 MB"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newGithub(t)
			g.set(t, 1, tt.entries...)
			if d, err := g.in.Fetch(t.Context(), "ana/song", ""); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatal(d, err)
			}
		})
	}
	g := newGithub(t)
	g.set(t, 1, ok...)
	g.file = g.file[:len(g.file)/2]
	if _, err := g.in.Fetch(t.Context(), "ana/song", ""); err == nil {
		t.Fatal("half an archive")
	}
	for source, want := range map[string]string{"ana/none": "no public repository", "ana/broken": "500", "ana": "USER/REPO", "ana/..": "USER/REPO",
		"ana/a/b": "USER/REPO", "../ana": "USER/REPO", "ana/x?y": "USER/REPO", "": "USER/REPO"} {
		if _, err := g.in.Fetch(t.Context(), source, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", source, err)
		}
	}
}

func TestADamagedLockIsKept(t *testing.T) {
	t.Parallel()
	g := newGithub(t)
	g.set(t, 1, entry{name: "plugin.json", body: songJSON}, entry{name: "init.lua"})
	d := g.get(t)
	for _, s := range []string{"{", `{"../x":{"source":"a/b","commit":"` + d.Commit + `"}}`, `{"x":{"source":"a/b","commit":"HEAD"}}`} {
		if err := os.WriteFile(g.in.path(lockName), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := g.in.Install(d, nil); err == nil || g.in.Exists("song") {
			t.Fatalf("%s: %v", s, err)
		}
		if b, _ := os.ReadFile(g.in.path(lockName)); string(b) != s {
			t.Fatalf("overwritten: %s", b)
		}
	}
}

func TestAFailedUpdateKeepsTheOldVersion(t *testing.T) {
	t.Parallel()
	g := newGithub(t)
	g.set(t, 1, entry{name: "plugin.json", body: songJSON}, entry{name: "init.lua", body: "old"})
	d1 := g.get(t)
	if err := g.in.Install(d1, nil); err != nil {
		t.Fatal(err)
	}
	g.set(t, 2, entry{name: "plugin.json", body: songJSON}, entry{name: "init.lua", body: "new"})
	d := g.get(t)
	if err := os.Chmod(g.in.dir, 0o500); err != nil { // plugins.lock can't be replaced
		t.Fatal(err)
	}
	err := g.in.Install(d, d1.Plugin)
	if err := os.Chmod(g.in.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 && err == nil {
		t.Fatal("no error")
	}
	p, err := Read(g.in.folder("song"))
	if pin, _ := g.in.Own("song"); err != nil || p.Files["init.lua"] != "old" || p.Sum() != pin.Sum {
		t.Fatal(p, err)
	}
	if left, _ := os.ReadDir(filepath.Join(g.in.dir, "plugins")); len(left) != 1 {
		t.Fatal(left)
	}
}

func (g *github) install(t *testing.T) *Download {
	t.Helper()
	g.set(t, 1, entry{name: "plugin.json", body: songJSON}, entry{name: "init.lua", body: "x"})
	d := g.get(t)
	if err := g.in.Install(d, nil); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAFailedRemoveKeepsAll(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	g := newGithub(t)
	g.install(t)
	if err := os.Chmod(g.in.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	err := g.in.Remove("song")
	if err := os.Chmod(g.in.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Fatal("no error")
	}
	if _, err := g.in.Own("song"); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderMadeByHandIsNotTheInstalledOne(t *testing.T) {
	t.Parallel()
	g := newGithub(t)
	d := g.install(t)
	if gone, err := g.in.Repair(g.forget); err != nil || len(gone) != 0 {
		t.Fatal(gone, err)
	}
	if err := os.RemoveAll(g.in.folder("song")); err != nil {
		t.Fatal(err)
	}
	write(t, g.in.folder("song"), map[string]string{"plugin.json": songJSON, "init.lua": "x"}) // even with the same files
	if err := g.in.Remove("song"); err == nil {
		t.Fatal("removed")
	}
	if err := g.in.Install(d, d.Plugin); err == nil {
		t.Fatal("updated")
	}
	g.stuck = os.ErrPermission
	if gone, err := g.in.Repair(g.forget); err == nil || len(gone) != 1 {
		t.Fatal(gone, err)
	}
	if pins, err := g.in.Pins(); err != nil || len(pins) != 1 {
		t.Fatal("it must be tried again next time", pins, err)
	}
	g.stuck = nil
	if gone, err := g.in.Repair(g.forget); err != nil || !slices.Equal(gone, []string{"song"}) || !g.in.Exists("song") {
		t.Fatal(gone, err)
	}
	if pins, err := g.in.Pins(); err != nil || len(pins) != 0 {
		t.Fatal(pins, err)
	}
}

func TestFilesOfTheUser(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"notes.md", ".git/HEAD", ".dev/x.lua"} {
		g := newGithub(t)
		d := g.install(t)
		if g.in.Extra(d.Plugin) {
			t.Fatal("there are none yet")
		}
		write(t, g.in.folder("song"), map[string]string{name: "mine"})
		if !g.in.Extra(d.Plugin) {
			t.Errorf("%s isn't noticed", name)
		}
	}
	g := newGithub(t)
	d := g.install(t)
	write(t, g.in.folder("song"), map[string]string{"init.lua": "edited while the question was open"})
	if err := g.in.Install(d, d.Plugin); err == nil || !strings.Contains(err.Error(), "changed just now") {
		t.Fatal(err)
	}
}

// age makes a folder look an hour old.
func age(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
}

func (g *github) names(t *testing.T) []string {
	t.Helper()
	var out []string
	entries, err := os.ReadDir(g.in.path("plugins"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestRepairAfterACrash(t *testing.T) {
	t.Parallel()
	const v2 = "0000000000000000000000000000000000000002"
	next := map[string]string{"plugin.json": songJSON, "init.lua": "new", markerName: v2}
	for name, tt := range map[string]struct {
		then   func(t *testing.T, g *github) // after the old version was moved away
		commit string                        // pinned afterwards
		source string                        // init.lua
		gone   bool                          // its approvals are forgotten
	}{
		"before the new version": {commit: strings.Repeat("0", 39) + "1", source: "x"},
		"before the pin":         {then: func(t *testing.T, g *github) { write(t, g.in.folder("song"), next) }, commit: v2, source: "new"},
		"the user was faster": {then: func(t *testing.T, g *github) {
			write(t, g.in.folder("song"), map[string]string{"plugin.json": songJSON, "init.lua": "mine"})
		}, source: "mine", gone: true},
		"while removing": {then: func(t *testing.T, g *github) {
			if err := os.WriteFile(g.in.path(lockName), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		for _, aged := range []bool{false, true} { // vimsapp is started again at once, or later
			t.Run(fmt.Sprint(name, " ", aged), func(t *testing.T) {
				t.Parallel()
				g := newGithub(t)
				g.install(t)
				was, err := g.in.aside(g.in.folder("song"))
				if err != nil {
					t.Fatal(err)
				}
				if tt.then != nil {
					tt.then(t, g)
				}
				if aged {
					age(t, filepath.Dir(was))
				}
				for i := range 2 {
					if gone, err := g.in.Repair(g.forget); err != nil || (len(gone) == 1) != (tt.gone && i == 0) {
						t.Fatal(gone, err)
					}
				}
				pins, err := g.in.Pins()
				if err != nil || pins["song"].Commit != tt.commit {
					t.Fatal(pins, err)
				}
				if b, _ := os.ReadFile(filepath.Join(g.in.folder("song"), "init.lua")); string(b) != tt.source {
					t.Fatalf("%q", b)
				}
				if _, err := g.in.Own("song"); (err == nil) != (tt.commit != "") {
					t.Fatal(err)
				}
				_, err = os.Stat(filepath.Join(was, "init.lua"))
				if aged && err == nil {
					t.Fatal(g.names(t))
				}
			})
		}
	}
}

func TestRepairDeletesOnlyWhatVimsappMade(t *testing.T) {
	t.Parallel()
	g := newGithub(t)
	mine := []string{".new-idea", ".old-song", ".vimsapp", "song.bak"}
	for _, name := range append(mine, contentsTmp+"1", contentsTmp+"2") {
		write(t, g.in.folder(name), map[string]string{"init.lua": "x"})
		if name != contentsTmp+"2" { // that one belongs to another vimsapp that is at it
			age(t, g.in.folder(name))
		}
	}
	if gone, err := g.in.Repair(g.forget); err != nil || len(gone) != 0 {
		t.Fatal(gone, err)
	}
	want := append(mine, contentsTmp+"2")
	slices.Sort(want)
	if got := g.names(t); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// With VIMSAPP_TEST_GITHUB set to USER/REPO, asks the real GitHub. The error shows how far it got.
func TestRealGitHub(t *testing.T) {
	source := os.Getenv("VIMSAPP_TEST_GITHUB")
	if source == "" {
		t.Skip("VIMSAPP_TEST_GITHUB is not set")
	}
	d, err := NewInstaller(t.TempDir()).Fetch(t.Context(), source, "")
	t.Logf("%+v %v", d, err)
	if err != nil && !strings.Contains(err.Error(), "no plugin.json") {
		t.Fatal(err)
	}
	if d, err := NewInstaller(t.TempDir()).Fetch(t.Context(), "yuin/no-such-repo-x", ""); err == nil || !strings.Contains(err.Error(), "no public") {
		t.Fatal(d, err)
	}
}

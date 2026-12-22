package plugin

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ls30378/vimsapp/internal/text"
)

// Installing from GitHub. It downloads the files of one commit as an archive, without git, so
// there are no hooks, filters or submodules. Nothing is written before the user has agreed.

const (
	lockName    = "plugins.lock"
	maxArchive  = 50 << 20 // bytes of a repository, unpacked
	maxLock     = 1 << 20
	fetchLimit  = 30 * time.Second
	maxListing  = 64 << 10        // bytes read to find the newest commit, which comes first
	contentsTmp = ".vimsapp-new-" // folders that start with a dot are not plugins
	contentsOld = ".vimsapp-old-"
	markerName  = ".vimsapp-installed" // in an installed folder, with its commit
	leftover    = time.Minute          // after which a folder with the names above is from a crash
)

var (
	sourceRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	headRE   = regexp.MustCompile(`^[0-9a-f]{4}([0-9a-f]{40}) HEAD\x00`)
	fileRE   = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`) // shown to the user, so nothing that reads like a sentence
	commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Pin is what plugins.lock says of an installed plugin.
type Pin struct {
	Source string `json:"source"` // USER/REPO on GitHub
	Commit string `json:"commit"`
	Sum    string `json:"sum"` // of its files as they were installed
}

// Download is a plugin that isn't on the disk yet.
type Download struct {
	*Plugin
	Pin
}

// Installer installs plugins into dir/plugins and keeps dir/plugins.lock.
type Installer struct {
	dir string
	mu  sync.Mutex

	Web, Archives string // github.com and where it has archives; others in tests
	Client        *http.Client
}

func NewInstaller(dir string) *Installer {
	return &Installer{dir: dir, Web: "https://github.com", Archives: "https://codeload.github.com", Client: &http.Client{Timeout: fetchLimit}}
}

// ValidSource reports whether s is USER/REPO.
func ValidSource(s string) bool {
	_, repo, _ := strings.Cut(s, "/")
	return sourceRE.MatchString(s) && repo != "." && repo != ".."
}

// Fetch downloads the newest commit of source. If that is have, it returns nil.
func (in *Installer) Fetch(ctx context.Context, source, have string) (*Download, error) {
	if !ValidSource(source) {
		return nil, errors.New("a source is USER/REPO on GitHub")
	}
	body, err := in.get(ctx, in.Web+"/"+source+"/info/refs?service=git-upload-pack")
	if err != nil {
		return nil, err
	}
	// what git asks first: a line about the service, "0000", and then the commits
	b, err := io.ReadAll(io.LimitReader(body, maxListing))
	body.Close()
	if err != nil {
		return nil, err
	}
	_, list, _ := strings.Cut(string(b), "\n0000")
	head := headRE.FindStringSubmatch(list)
	if head == nil {
		return nil, errors.New("the repository is empty")
	}
	commit := head[1]
	if commit == have {
		return nil, nil
	}
	if body, err = in.get(ctx, in.Archives+"/"+source+"/tar.gz/"+commit); err != nil {
		return nil, err
	}
	defer body.Close()
	manifest, files, err := unpack(body)
	if err != nil {
		return nil, err
	}
	p, err := newPlugin(manifest, files)
	if err != nil {
		return nil, err
	}
	return &Download{Plugin: p, Pin: Pin{Source: source, Commit: commit, Sum: p.Sum()}}, nil
}

func (in *Installer) get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vimsapp")
	resp, err := in.Client.Do(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp.Body, nil
	case http.StatusNotFound, http.StatusUnauthorized: // GitHub asks for a password if there is none
		err = errors.New("there is no public repository with that name")
	default:
		err = fmt.Errorf("GitHub answered %s", resp.Status)
	}
	resp.Body.Close()
	return nil, err
}

// unpack takes the files of a plugin out of an archive: plugin.json and Lua files. Everything
// else is left behind.
func unpack(r io.Reader) (manifest string, files map[string]string, err error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return "", nil, err
	}
	all := &io.LimitedReader{R: gz, N: maxArchive}
	t := tar.NewReader(all)
	files = map[string]string{}
	seen := map[string]string{} // files and folders by their name in lower case, as some disks don't tell A from a
	left := int64(maxSource)
	for {
		h, err := t.Next()
		if all.N <= 0 {
			return "", nil, fmt.Errorf("the repository is larger than %d MB", maxArchive>>20)
		}
		if errors.Is(err, io.EOF) {
			return manifest, files, nil
		}
		if err != nil {
			return "", nil, err
		}
		_, name, _ := strings.Cut(h.Name, "/") // all is in one folder
		if name == ".gitmodules" {
			return "", nil, errors.New("it has submodules, which can't be installed")
		}
		if name != manifestName && path.Ext(name) != ".lua" || h.Typeflag == tar.TypeDir {
			continue
		}
		if !fs.ValidPath(name) || !fileRE.MatchString(name) {
			return "", nil, fmt.Errorf("it has a file with a bad name, %s", text.CleanLine(short(name)))
		}
		if hidden(name) {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return "", nil, fmt.Errorf("%s is not a normal file", name)
		}
		if _, ok := files[name]; ok || (name == manifestName && manifest != "") {
			return "", nil, fmt.Errorf("%s is there twice", name)
		}
		for part := name; part != "."; part = path.Dir(part) {
			low := strings.ToLower(part)
			if other, ok := seen[low]; ok && other != part {
				return "", nil, fmt.Errorf("%s is there twice, as %s", part, other)
			}
			seen[low] = part
		}
		b, err := io.ReadAll(io.LimitReader(t, left+1))
		if err != nil {
			return "", nil, err
		}
		if left -= int64(len(b)); left < 0 {
			return "", nil, errTooLarge
		}
		if name == manifestName {
			manifest = string(b)
		} else {
			files[name] = string(b)
		}
		if len(files) > maxFiles {
			return "", nil, errTooMany
		}
	}
}

// hidden reports whether the file is in a folder that starts with a dot, which Read skips too.
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") && strings.Contains(name, "/") || strings.Contains(path.Dir(name), "/.")
}

// Sum identifies the content of all files vimsapp uses.
func (p *Plugin) Sum() string {
	h := sha256.New()
	add := func(name, s string) { fmt.Fprintf(h, "%d %s %d %s", len(name), name, len(s), s) }
	add(manifestName, p.manifest)
	for _, name := range p.names() {
		add(name, p.Files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p *Plugin) names() []string {
	var out []string
	for name := range p.Files {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Changes lists the files that differ in new, each with the lines that come and go.
func (p *Plugin) Changes(new *Plugin) []string {
	names := append(p.names(), new.names()...)
	slices.SortFunc(names, func(a, b string) int {
		if a != b && (a == "init.lua" || b == "init.lua") { // what runs comes first
			if a == "init.lua" {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	var out []string
	add := func(name, a, b string, had, has bool) {
		switch {
		case a == b && had == has:
			return
		case !had:
			name += " (new)"
		case !has:
			name += " (removed)"
		}
		more, less := lineChanges(a, b)
		out = append(out, fmt.Sprintf("%s +%d -%d", name, more, less))
	}
	add(manifestName, p.manifest, new.manifest, true, true)
	for _, name := range slices.Compact(names) {
		a, had := p.Files[name]
		b, has := new.Files[name]
		add(name, a, b, had, has)
	}
	return out
}

// lineChanges counts the lines only in b and only in a. Lines that only moved don't count.
func lineChanges(a, b string) (more, less int) {
	n := map[string]int{}
	for l := range strings.Lines(b) {
		n[l]++
	}
	for l := range strings.Lines(a) {
		n[l]--
	}
	for _, c := range n {
		more, less = more+max(c, 0), less+max(-c, 0)
	}
	return more, less
}

// Pins reads plugins.lock. A damaged file is an error, so it isn't overwritten.
func (in *Installer) Pins() (map[string]Pin, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.pins()
}

func (in *Installer) pins() (map[string]Pin, error) {
	pins := map[string]Pin{}
	if err := readJSON(in.path(lockName), maxLock, &pins); err != nil {
		return nil, err
	}
	for name, p := range pins {
		if !ValidName(name) || !ValidSource(p.Source) || !commitRE.MatchString(p.Commit) {
			return nil, fmt.Errorf("%s: %s is damaged", lockName, text.CleanLine(short(name)))
		}
	}
	if pins == nil { // the file says null
		pins = map[string]Pin{}
	}
	return pins, nil
}

func (in *Installer) path(name string) string { return filepath.Join(in.dir, name) }

func (in *Installer) folder(name string) string { return filepath.Join(in.dir, "plugins", name) }

// Exists reports whether there is anything with the plugin's name in the plugins folder.
func (in *Installer) Exists(name string) bool {
	_, err := os.Lstat(in.folder(name))
	return !errors.Is(err, fs.ErrNotExist)
}

// Install writes a downloaded plugin and pins it. It takes the place of old, or must be new if
// old is nil. If it fails, what was there stays.
func (in *Installer) Install(d *Download, old *Plugin) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	pins, err := in.pins()
	if err != nil {
		return err
	}
	to := in.folder(d.Name)
	if old != nil {
		if err := in.own(pins, d.Name); err != nil {
			return err
		}
		if now, err := Read(to); err != nil || now.Sum() != old.Sum() {
			return errors.New("its files were changed just now: nothing was updated")
		}
		if pins[d.Name].Source != d.Source {
			return errors.New("it was installed from somewhere else")
		}
	} else if in.Exists(d.Name) {
		return fmt.Errorf("there is already a plugin %s", d.Name)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(to), contentsTmp+"*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // gone already if all went well
	if err := errors.Join(d.write(tmp), os.WriteFile(filepath.Join(tmp, markerName), []byte(d.Commit), 0o600)); err != nil {
		return err
	}
	was := ""
	if old != nil {
		if was, err = in.aside(to); err != nil {
			return err
		}
	}
	back := func(err error) error {
		if was != "" {
			err = errors.Join(err, os.Rename(was, to))
			_ = os.Remove(filepath.Dir(was))
		}
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		return back(err)
	}
	pins[d.Name] = d.Pin
	if err := writeJSON(in.path(lockName), pins); err != nil {
		return back(errors.Join(err, os.RemoveAll(to)))
	}
	if was != "" {
		_ = os.RemoveAll(filepath.Dir(was))
	}
	return nil
}

// aside moves a plugin's folder into a new hidden one next to it.
func (in *Installer) aside(folder string) (string, error) {
	dir, err := os.MkdirTemp(filepath.Dir(folder), contentsOld+"*")
	if err != nil {
		return "", err
	}
	to := filepath.Join(dir, filepath.Base(folder))
	if err := os.Rename(folder, to); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	return to, nil
}

// own fails for a plugin that wasn't installed here: a link, or a folder the user made.
func (in *Installer) own(pins map[string]Pin, name string) error {
	if _, ok := pins[name]; !ok || !ValidName(name) {
		return fmt.Errorf("%s was not installed with :plugin add", name)
	}
	if fi, err := os.Lstat(in.folder(name)); err != nil {
		return fmt.Errorf("the folder of %s can't be read", name)
	} else if !fi.IsDir() {
		return fmt.Errorf("%s is a link and not what was installed", name)
	}
	if commit, err := marker(in.folder(name)); err != nil || commit != pins[name].Commit {
		return fmt.Errorf("the folder of %s is not the one that was installed", name)
	}
	return nil
}

// Extra reports whether the folder of p has files that aren't part of the plugin, such as
// notes or a .git the user put there. If it can't tell, it says yes.
func (in *Installer) Extra(p *Plugin) bool {
	err := fs.WalkDir(os.DirFS(in.folder(p.Name)), ".", func(name string, d fs.DirEntry, err error) error {
		if _, ok := p.Files[name]; err != nil || (!d.IsDir() && !ok && name != manifestName && name != markerName) {
			return errors.Join(err, fs.ErrExist)
		}
		return nil
	})
	return err != nil
}

// marker is the commit a folder was installed with, or "" if it wasn't installed.
func marker(folder string) (string, error) {
	b, err := os.ReadFile(filepath.Join(folder, markerName))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// Repair finishes or undoes what a crash interrupted, and forgets the pins of plugins whose
// folder the user deleted or replaced by hand. It returns the names of those. What they were
// allowed was meant for the plugin that is gone: forget drops it, and if that fails the pin
// stays, for the next time.
func (in *Installer) Repair(forget func(name string) error) ([]string, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	pins, err := in.pins()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(in.path("plugins"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil // there were never any, or all are away: change nothing
		}
		return nil, err
	}
	changed := false
	waiting := map[string]bool{} // plugins whose installed version is still in a folder of aside
	for _, e := range entries {
		dir := in.folder(e.Name())
		old := strings.HasPrefix(e.Name(), contentsOld)
		if fi, err := e.Info(); err != nil || !fi.IsDir() || (!old && !strings.HasPrefix(e.Name(), contentsTmp)) {
			continue
		} else if old {
			keep, moved := in.repairAside(dir, pins)
			for _, name := range keep {
				waiting[name] = true
			}
			if changed = changed || moved; len(keep) > 0 {
				continue
			}
			if time.Since(fi.ModTime()) < leftover {
				continue
			}
		} else if time.Since(fi.ModTime()) < leftover { // another vimsapp may be at it
			continue
		}
		_ = os.RemoveAll(dir)
	}
	var gone []string
	var failed error
	for name, pin := range pins {
		if commit, err := marker(in.folder(name)); err != nil || commit == pin.Commit || waiting[name] {
			continue // also if it can't be read now
		}
		gone = append(gone, name)
		if err := forget(name); err != nil {
			failed = err
			continue
		}
		delete(pins, name)
		changed = true
	}
	slices.Sort(gone)
	if changed {
		failed = errors.Join(failed, writeJSON(in.path(lockName), pins))
	}
	return gone, failed
}

// repairAside looks at a folder aside made, which is only there after a crash or while another
// vimsapp is at it. keep has the plugins that still need it. pinned says that pins changed.
func (in *Installer) repairAside(dir string, pins map[string]Pin) (keep []string, pinned bool) {
	inside, err := os.ReadDir(dir)
	if err != nil {
		return []string{""}, false
	}
	for _, e := range inside {
		name := e.Name()
		pin, ok := pins[name]
		if !ok {
			continue // it was being removed
		}
		if was, err := marker(filepath.Join(dir, name)); err != nil || was != pin.Commit {
			if err != nil {
				keep = append(keep, name)
			}
			continue
		}
		now, err := marker(in.folder(name))
		switch {
		case err != nil:
			keep = append(keep, name)
		case now == pin.Commit: // all is well
		case !in.Exists(name): // stopped before the new version was there
			if os.Rename(filepath.Join(dir, name), in.folder(name)) != nil {
				keep = append(keep, name)
			}
		case commitRE.MatchString(now): // stopped before the new version was pinned
			p, err := Read(in.folder(name))
			if err != nil {
				keep = append(keep, name)
				continue
			}
			pins[name], pinned = Pin{Source: pin.Source, Commit: now, Sum: p.Sum()}, true
		}
		// or else the user put something else there meanwhile: that isn't what was installed
	}
	return keep, pinned
}

// Own is nil if the plugin can be updated and removed.
func (in *Installer) Own(name string) (Pin, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	pins, err := in.pins()
	if err != nil {
		return Pin{}, err
	}
	return pins[name], in.own(pins, name)
}

// Remove deletes the folder of an installed plugin and its pin.
func (in *Installer) Remove(name string) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	pins, err := in.pins()
	if err != nil {
		return err
	}
	if err := in.own(pins, name); err != nil {
		return err
	}
	old, err := in.aside(in.folder(name)) // so that never half of it stays
	if err != nil {
		return err
	}
	delete(pins, name)
	if err := writeJSON(in.path(lockName), pins); err != nil {
		err = errors.Join(err, os.Rename(old, in.folder(name)))
		_ = os.Remove(filepath.Dir(old))
		return err
	}
	_ = os.RemoveAll(filepath.Dir(old)) // it is removed; Repair tries again to delete the files
	return nil
}

func (p *Plugin) write(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range append(p.names(), manifestName) {
		s, ok := p.Files[name]
		if !ok {
			s = p.manifest
		}
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return err
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(s)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

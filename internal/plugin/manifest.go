package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ls30378/vimsapp/internal/text"
)

const (
	manifestName = "plugin.json"
	maxFiles     = 100     // Lua files in a plugin
	maxSource    = 1 << 20 // bytes of all files together
	maxPerms     = 20      // so that asking for them fits on the screen
)

// Manifest is a plugin's plugin.json.
type Manifest struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"` // each once, the most dangerous first
}

// Plugin is an installed plugin as read from its folder.
type Plugin struct {
	Manifest
	Files    map[string]string // the Lua files, by path in the folder
	manifest string            // plugin.json as it is
}

var (
	errTooLarge = fmt.Errorf("the plugin is larger than %d MB", maxSource>>20)
	errTooMany  = fmt.Errorf("more than %d Lua files", maxFiles)
)

// newPlugin makes a plugin of the content of its files.
func newPlugin(manifest string, files map[string]string) (*Plugin, error) {
	if manifest == "" {
		return nil, errors.New("there is no " + manifestName)
	}
	m, err := parseManifest([]byte(manifest))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", manifestName, err)
	}
	if _, ok := files["init.lua"]; !ok {
		return nil, errors.New("there is no init.lua")
	}
	return &Plugin{Manifest: m, Files: files, manifest: manifest}, nil
}

var (
	nameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	programRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	hostRE    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
)

// ValidName reports whether a plugin can have this name, which is also its folder's.
func ValidName(name string) bool {
	return nameRE.MatchString(name) && name != "vimsapp" && name != "whatsapp" // it is shown before what the plugin says
}

// Find reads all plugins in dir, by name. bad has the folders that can't be used, and why.
func Find(dir string) (good map[string]*Plugin, bad map[string]error) {
	good, bad = map[string]*Plugin{}, map[string]error{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			bad[filepath.Base(dir)] = err
		}
		return good, bad
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if fi, err := os.Stat(path); strings.HasPrefix(e.Name(), ".") || (err == nil && !fi.IsDir()) {
			continue
		}
		if p, err := Read(path); err != nil { // the folder may be a link, for a plugin being written
			bad[e.Name()] = err
		} else {
			good[p.Name] = p
		}
	}
	return good, bad
}

// fixed are the permissions without a value, in the words the user is asked with.
var fixed = map[string]string{
	"messages.read": "read your chats, new messages and what you write, and suggest changes before you send it",
	"messages.send": "send messages in the open chat when you press a key or run a command",
	"profile.about": "read and change your WhatsApp About text, which your contacts can see",
	"media.read":    "see what music or video is playing on this computer",
	"notify":        "show desktop notifications",
}

// Describe puts a permission in plain words, or fails if there is no such permission.
func Describe(perm string) (string, error) {
	if s, ok := fixed[perm]; ok {
		return s, nil
	}
	kind, value, _ := strings.Cut(perm, ":")
	switch {
	case kind == "run" && programRE.MatchString(value):
		// said of every program: even a harmless-looking one can often write files or start others
		return fmt.Sprintf("run the program %s, which may give it ALL your rights on this computer", value), nil
	case kind == "net" && len(value) <= 253 && hostRE.MatchString(value) && !local(value):
		return "send data to and get data from " + value, nil
	}
	return "", fmt.Errorf("unknown permission %q", text.CleanLine(perm))
}

// local reports names that belong to this computer or network and not to the internet.
func local(host string) bool {
	return slices.ContainsFunc([]string{"localhost", "local", "localdomain", "internal", "lan", "home", "arpa"}, func(tld string) bool {
		return strings.HasSuffix(host, "."+tld)
	})
}

// Read reads a plugin's folder without running anything. The folder must have the plugin's name.
func Read(dir string) (*Plugin, error) {
	root, err := os.OpenRoot(dir) // no link inside may lead out of it
	if err != nil {
		return nil, err
	}
	defer root.Close()
	left := int64(maxSource)
	read := func(name string) (string, error) {
		// checked before opening: opening a named pipe would wait forever
		if fi, err := root.Stat(name); err != nil {
			return "", err
		} else if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a normal file", text.CleanLine(name))
		}
		f, err := root.Open(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, left+1))
		if err != nil {
			return "", err
		}
		if left -= int64(len(b)); left < 0 {
			return "", errTooLarge
		}
		return string(b), nil
	}

	raw, err := read(manifestName)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && name != "." && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		if d.IsDir() || path.Ext(name) != ".lua" {
			return nil
		}
		if len(files) >= maxFiles {
			return errTooMany
		}
		files[name], err = read(name)
		return err
	})
	if err != nil {
		return nil, err
	}
	p, err := newPlugin(raw, files)
	if err != nil {
		return nil, err
	}
	if base := filepath.Base(dir); base != p.Name {
		return nil, fmt.Errorf("the folder is %q but the plugin is called %q", text.CleanLine(base), p.Name)
	}
	return p, nil
}

func parseManifest(b []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if !ValidName(m.Name) {
		return m, fmt.Errorf("bad name %q: use a-z, 0-9 and -, but not the name of the app", text.CleanLine(m.Name))
	}
	m.Version, m.Description = text.CleanLine(m.Version), text.CleanLine(m.Description)
	if len(m.Version) > 40 || len(m.Description) > 200 {
		return m, errors.New("the version or description is too long")
	}
	for _, perm := range m.Permissions {
		if _, err := Describe(perm); err != nil {
			return m, err
		}
	}
	slices.SortFunc(m.Permissions, func(a, b string) int {
		if ra, rb := strings.HasPrefix(a, "run:"), strings.HasPrefix(b, "run:"); ra != rb {
			if ra {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	if m.Permissions = slices.Compact(m.Permissions); len(m.Permissions) > maxPerms {
		return m, fmt.Errorf("more than %d permissions", maxPerms)
	}
	return m, nil
}

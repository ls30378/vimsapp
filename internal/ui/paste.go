package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/clipboard"
	"github.com/ls30378/vimsapp/internal/notify"
	"github.com/ls30378/vimsapp/internal/text"
)

// Ctrl-v attaches what was copied on the desktop: a picture, or files from a file manager.

// clip is the desktop's clipboard.
type clip interface {
	Types(ctx context.Context) ([]string, error)
	Write(ctx context.Context, typ string, w io.Writer) error
}

// pasteWait is how long the clipboard may take: its owner is another program, which may hang.
const pasteWait = 5 * time.Second

// pastedDir, in the data folder, keeps copied pictures until they are sent.
const pastedDir = "pasted"

// readingClipboard is the status while the clipboard is being read: a big picture takes a moment.
const readingClipboard = "reading the clipboard…"

var errNothingCopied = errors.New("nothing to attach in the clipboard")

// pastedMsg brings what Ctrl-v found, for the chat that was open when it was pressed.
type pastedMsg struct {
	chat  string
	paths []string
	err   error
}

// UseData tells the interface where the data folder is: it keeps copied pictures there until
// they are sent, and notes there when a new message came, for status bars. Pictures left from
// last time are removed.
func UseData(tm tea.Model, dir string) {
	if m, ok := tm.(*model); ok && dir != "" {
		m.dataDir = dir
		old, _ := filepath.Glob(filepath.Join(dir, pastedDir, "pasted-*")) // nothing else: -data may be any folder
		for _, p := range old {
			_ = os.Remove(p)
		}
	}
}

// mark notes that a new message came, for status bars.
func (m *model) mark() tea.Cmd {
	dir := m.dataDir
	if dir == "" {
		return nil
	}
	return func() tea.Msg {
		_ = notify.Mark(dir) // without it only a status bar doesn't blink
		return nil
	}
}

// paste reads the clipboard for the open chat.
func (m *model) paste() tea.Cmd {
	if m.openJID == "" {
		m.status = "open a chat first, then paste"
		return nil
	}
	if m.dataDir == "" {
		m.status = "can't paste: there is no folder to keep the picture in"
		return nil
	}
	chat, c, dir := m.openJID, m.clip, filepath.Join(m.dataDir, pastedDir)
	m.status = readingClipboard
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), pasteWait)
		defer cancel()
		paths, err := copied(ctx, c, dir)
		if err != nil && ctx.Err() != nil {
			err = errors.New("the clipboard doesn't answer")
		}
		return pastedMsg{chat: chat, paths: paths, err: err}
	}
}

// copied returns the files that the clipboard stands for: a copied picture, saved in dir, or
// the files copied in a file manager.
func copied(ctx context.Context, c clip, dir string) ([]string, error) {
	types, err := c.Types(ctx)
	if err != nil {
		return nil, err
	}
	if typ, ext, ok := clipboard.Picture(types); ok {
		path, err := savePicture(ctx, c, typ, dir, ext)
		if err != nil {
			return nil, err
		}
		return []string{path}, nil
	}
	if slices.Contains(types, clipboard.Files) {
		var links strings.Builder
		if err := c.Write(ctx, clipboard.Files, &links); err != nil {
			return nil, err
		}
		if paths, ok := attach.Paths(links.String()); ok {
			return paths, nil
		}
	}
	return nil, errNothingCopied
}

func savePicture(ctx context.Context, c clip, typ, dir, ext string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "pasted-*"+ext) // only the user can read it
	if err != nil {
		return "", err
	}
	err = c.Write(ctx, typ, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// pasted attaches what Ctrl-v found.
func (m *model) pasted(msg pastedMsg) tea.Cmd {
	if m.status == readingClipboard {
		m.status = ""
	}
	switch {
	case errors.Is(msg.err, errNothingCopied):
		m.status = "no picture or file in the clipboard · text: use your terminal's paste key"
	case msg.err != nil:
		m.status = "can't paste: " + text.CleanLine(msg.err.Error())
	// it must not land in another chat's message, nor pull a command or the theme picker away
	case msg.chat != m.openJID || (m.mode != "NORMAL" && m.mode != "INSERT"):
		m.forgetUnused(msg.paths)
		m.status = "you went on before the clipboard answered: paste again"
	default:
		cmd := m.attachFiles(msg.paths)
		m.forgetUnused(msg.paths) // those that can't be sent
		return cmd
	}
	return nil
}

// forgetUnused removes the copied pictures among paths that are not attached.
func (m *model) forgetUnused(paths []string) {
	for _, p := range paths {
		if !slices.ContainsFunc(m.files, func(f attach.File) bool { return f.Path == p }) {
			m.forget(p)
		}
	}
}

// forget removes a copied picture that is no longer needed. Other files are the user's own.
func (m *model) forget(path string) {
	if m.dataDir != "" && filepath.Dir(path) == filepath.Join(m.dataDir, pastedDir) {
		_ = os.Remove(path)
	}
}

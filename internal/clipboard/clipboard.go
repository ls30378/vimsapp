// Package clipboard reads what was copied on the desktop: a picture, or files in a file manager.
// It asks xclip, or wl-paste under Wayland.
package clipboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

// Files is the type of files copied in a file manager: their file:// links, one a line.
const Files = "text/uri-list"

// pictures are the types sent as photos, the one that loses nothing first.
var pictures = [][2]string{{"image/png", ".png"}, {"image/jpeg", ".jpg"}}

// Picture picks the type to read a copied picture as, and the ending of a file for it.
func Picture(types []string) (typ, ext string, ok bool) {
	for _, p := range pictures {
		if slices.Contains(types, p[0]) {
			return p[0], p[1], true
		}
	}
	return "", "", false
}

// Desktop is the clipboard of the desktop vimsapp runs on.
type Desktop struct{}

// tool is the program that reads the clipboard: read gets the type to read as its last argument.
type tool struct {
	name        string
	types, read []string
	empty       []string // what it says, and fails, when nothing was copied
}

func find() (tool, error) {
	switch {
	case runtime.GOOS != "linux":
		return tool{}, errors.New("reading the clipboard only works on Linux so far")
	case os.Getenv("WAYLAND_DISPLAY") != "":
		return tool{"wl-paste", []string{"--list-types"}, []string{"--no-newline", "--type"}, []string{"Nothing is copied", "No selection"}}, nil
	}
	return tool{"xclip", []string{"-selection", "clipboard", "-o", "-t", "TARGETS"}, []string{"-selection", "clipboard", "-o", "-t"}, []string{"not available"}}, nil
}

// Types lists the types that what was copied can be read as. There are none if nothing was copied.
func (Desktop) Types(ctx context.Context) ([]string, error) {
	t, err := find()
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, t.name, t.types...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && ctx.Err() == nil {
		said := strings.TrimSpace(string(exit.Stderr))
		for _, empty := range t.empty {
			if strings.Contains(said, empty) {
				return nil, nil
			}
		}
		if line, _, _ := strings.Cut(said, "\n"); line != "" {
			return nil, fmt.Errorf("%s: %s", t.name, line) // no display, for example
		}
	}
	if err != nil {
		return nil, t.why(err)
	}
	return strings.Fields(string(out)), nil
}

// Write writes what was copied to w, as one of its types.
func (Desktop) Write(ctx context.Context, typ string, w io.Writer) error {
	t, err := find()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, t.name, append(slices.Clone(t.read), typ)...)
	cmd.Stdout = w
	if err := cmd.Run(); err != nil {
		return t.why(err)
	}
	return nil
}

func (t tool) why(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s is not installed", t.name)
	}
	return fmt.Errorf("%s: %w", t.name, err)
}

package clipboard

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// program puts a shell script in place of a clipboard program.
func program(t *testing.T, name, script string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the clipboard is only read on Linux")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestPicturePrefersPNG(t *testing.T) {
	typ, ext, ok := Picture([]string{"TARGETS", "image/jpeg", "image/png", "image/bmp"})
	if !ok || typ != "image/png" || ext != ".png" {
		t.Fatalf("got %q %q %v", typ, ext, ok)
	}
	if typ, ext, _ = Picture([]string{"image/jpeg"}); typ != "image/jpeg" || ext != ".jpg" {
		t.Fatalf("got %q %q", typ, ext)
	}
	if _, _, ok = Picture([]string{"UTF8_STRING", "image/bmp"}); ok {
		t.Fatal("text and other picture formats are not photos")
	}
}

func TestReadsThroughXclip(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	program(t, "xclip", `case "$*" in
"-selection clipboard -o -t TARGETS") printf 'TARGETS\nimage/png\n' ;;
"-selection clipboard -o -t image/png") printf 'PNGDATA' ;;
*) exit 1 ;;
esac`)
	types, err := Desktop{}.Types(context.Background())
	if err != nil || !slices.Equal(types, []string{"TARGETS", "image/png"}) {
		t.Fatalf("types %q, %v", types, err)
	}
	var b bytes.Buffer
	if err := (Desktop{}).Write(context.Background(), "image/png", &b); err != nil || b.String() != "PNGDATA" {
		t.Fatalf("wrote %q, %v", b.String(), err)
	}
}

func TestReadsThroughWlPasteUnderWayland(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	program(t, "wl-paste", `case "$*" in
"--list-types") echo image/jpeg ;;
"--no-newline --type image/jpeg") printf 'JPEGDATA' ;;
*) exit 1 ;;
esac`)
	types, err := Desktop{}.Types(context.Background())
	if err != nil || !slices.Equal(types, []string{"image/jpeg"}) {
		t.Fatalf("types %q, %v", types, err)
	}
	var b bytes.Buffer
	if err := (Desktop{}).Write(context.Background(), "image/jpeg", &b); err != nil || b.String() != "JPEGDATA" {
		t.Fatalf("wrote %q, %v", b.String(), err)
	}
}

func TestAnEmptyClipboardHasNoTypes(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	program(t, "xclip", `echo "Error: target TARGETS not available" >&2; exit 1`)
	types, err := Desktop{}.Types(context.Background())
	if err != nil || len(types) != 0 {
		t.Fatalf("types %q, %v", types, err)
	}
}

func TestAFailureIsNotAnEmptyClipboard(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	program(t, "xclip", `echo "Error: Can't open display: (null)" >&2; exit 1`)
	_, err := Desktop{}.Types(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Can't open display") {
		t.Fatalf("got %v", err)
	}
}

func TestSaysWhichProgramIsMissing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the clipboard is only read on Linux")
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("PATH", t.TempDir())
	_, err := Desktop{}.Types(context.Background())
	if err == nil || !strings.Contains(err.Error(), "xclip is not installed") {
		t.Fatalf("got %v", err)
	}
}

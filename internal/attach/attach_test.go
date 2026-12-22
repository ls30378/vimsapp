package attach

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, data string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPathRecognisesDrops(t *testing.T) {
	dir := t.TempDir()
	plain := write(t, dir, "photo.jpg", "x")
	spaced := write(t, dir, "my holiday (1).jpg", "x")
	quote := write(t, dir, "ana's list.txt", "x")
	slash := write(t, dir, `odd\name`, "x")
	percent := write(t, dir, "100%25.txt", "x")
	for pasted, want := range map[string]string{
		plain:               plain,
		plain + " ":         plain, // Alacritty
		plain + "\n":        plain,
		spaced + " ":        spaced,
		quote + " ":         quote,
		slash + " ":         slash,
		percent + " ":       percent,
		"'" + spaced + "' ": spaced,
		`"` + spaced + `"`:  spaced,
		"'" + strings.ReplaceAll(quote, "'", `'\''`) + "'":                   quote,
		strings.NewReplacer(" ", `\ `, "(", `\(`, ")", `\)`).Replace(spaced): spaced,
		"file://" + strings.ReplaceAll(spaced, " ", "%20"):                   spaced,
	} {
		if got, ok := Path(pasted); !ok || got != want {
			t.Errorf("%q: got %q %v, want %q", pasted, got, ok, want)
		}
	}
}

func TestPathLeavesTextAlone(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "a.txt", "x")
	t.Chdir(dir)
	for _, pasted := range []string{
		"", " ", "'", "hello", "a.txt", "./a.txt", dir, dir + "/missing.txt", "/dev/null",
		"see " + file, file + " thanks", file + "\n" + file, "https://example.com/a.txt", "file://other" + file, "file://" + file + "#section two", "file://" + file + "?a",
	} {
		if got, ok := Path(pasted); ok {
			t.Errorf("%q was taken for the file %q", pasted, got)
		}
	}
}

func TestCheckDecidesByContent(t *testing.T) {
	dir := t.TempDir()
	png := "\x89PNG\r\n\x1a\n...."
	for _, c := range []struct {
		name, data string
		kind       Kind
		mime       string
	}{
		{"a.jpg", "\xff\xd8\xff\xe0....", Image, "image/jpeg"},
		{"renamed.txt", png, Image, "image/png"},
		{"fake.png", "just text", Document, "image/png"},
		{"a.mp4", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom", Video, "video/mp4"},
		{"b.mp4", "\x00\x00\x00\x14ftypisom\x00\x00\x00\x00avc1", Video, "video/mp4"},
		{"a.m4a", "\x00\x00\x00\x18ftypM4A \x00\x00\x00\x00mp42isom", Audio, "audio/mp4"},
		{"b.m4a", "\x00\x00\x00\x18ftypisom\x00\x00\x00\x00mp42isom", Audio, "audio/mp4"},
		{"a.mp3", "ID3\x03....", Audio, "audio/mpeg"},
		{"b.mp3", "\xff\xfb\x90\x00....", Audio, "audio/mpeg"},
		{"a.ogg", "OggS\x00\x02" + strings.Repeat("\x00", 22) + "OpusHead", Audio, "audio/ogg; codecs=opus"},
		{"a.gif", "GIF89a....", Document, "image/gif"},
		{"a.pdf", "%PDF-1.7", Document, "application/pdf"},
		{"noext", "\x00\x01\x02", Document, "application/octet-stream"},
	} {
		f, err := Check(write(t, dir, c.name, c.data))
		if err != nil || f.Kind != c.kind || f.MIME != c.mime || f.Name != c.name || f.Size != int64(len(c.data)) {
			t.Errorf("%s: %+v, %v", c.name, f, err)
		}
	}
}

func TestCheckRefuses(t *testing.T) {
	dir := t.TempDir()
	big := write(t, dir, "big.iso", "x")
	if err := os.Truncate(big, MaxSize+1); err != nil {
		t.Fatal(err)
	}
	locked := write(t, dir, "locked.txt", "x")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		write(t, dir, "empty.txt", ""): "empty.txt is empty",
		big:                            "big.iso is too big: 100.0 MB, the limit is 100.0 MB",
		dir:                            "is not a file",
		dir + "/gone.txt":              "gone.txt: no such file or directory",
	}
	if os.Getuid() != 0 { // root can read anything
		cases[locked] = "locked.txt: permission denied"
	}
	for path, want := range cases {
		if _, err := Check(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
}

func TestPathsFindsEveryDroppedFile(t *testing.T) {
	dir := t.TempDir()
	a := write(t, dir, "a.jpg", "x")
	spaced := write(t, dir, "my holiday (1).jpg", "x")
	quote := write(t, dir, "ana's žurka 😂.txt", "x")
	esc := strings.NewReplacer(" ", `\ `, "(", `\(`, ")", `\)`, "'", `\'`).Replace
	url := func(p string) string { return "file://" + strings.ReplaceAll(p, " ", "%20") }
	sh := func(p string) string { return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'" }
	all := []string{a, spaced, quote}
	for _, pasted := range []string{
		a + " " + spaced + " " + quote + " ",
		sh(a) + " " + sh(spaced) + " " + sh(quote) + " ",
		`"` + a + `" "` + spaced + `" "` + quote + `"`,
		esc(a) + " " + esc(spaced) + " " + esc(quote),
		url(a) + "\r\n" + url(spaced) + "\r\n" + url(quote) + "\r\n",
		a + "\n" + spaced + "\n" + quote,
		sh(a) + " " + spaced + "\n" + esc(quote), // mixed
	} {
		if got, ok := Paths(pasted); !ok || !slices.Equal(got, all) {
			t.Errorf("%q: got %q %v", pasted, got, ok)
		}
	}
	if got, ok := Paths(sh(a) + " " + sh(dir) + " " + sh(quote)); !ok || !slices.Equal(got, []string{a, dir, quote}) {
		t.Errorf("a folder among them: %q %v", got, ok)
	}
	if got, ok := Paths(spaced + " "); !ok || !slices.Equal(got, []string{spaced}) {
		t.Errorf("one file: %q %v", got, ok)
	}
	if got, ok := Paths(strings.Repeat(sh(spaced)+" ", 500)); !ok || len(got) != 500 {
		t.Errorf("many files: %d %v", len(got), ok)
	}
}

func TestPathsLeavesTextAlone(t *testing.T) {
	dir := t.TempDir()
	a, b := write(t, dir, "a.jpg", "x"), write(t, dir, "b.jpg", "x")
	for _, pasted := range []string{
		"", " ", "\n", "'", "hello there", "/", "/ /", "see " + a + " " + b, a + " and " + b, a + " " + b + " thanks",
		dir + " " + dir, a + " " + dir + "/missing.jpg", a + ", " + b, a + " https://example.com/b.jpg",
		"/" + strings.Repeat("word ", 20000), "/" + strings.Repeat("x", 50000), a + " /" + strings.Repeat("ž ", 9000),
		strings.Repeat("/ ", 20000), strings.Repeat("'/ ", 20000),
	} {
		if got, ok := Paths(pasted); ok {
			t.Errorf("%.60q was taken for the files %q", pasted, got)
		}
	}
}

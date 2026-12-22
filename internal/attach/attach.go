// Package attach recognises files dropped on the terminal and decides how each is sent.
package attach

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// MaxSize is the largest file that can be sent.
const MaxSize = 100 << 20

// Kind is how WhatsApp shows a file.
type Kind int

const (
	Document Kind = iota
	Image
	Video
	Audio
)

// HasCaption says whether WhatsApp shows text together with this kind of file.
func (k Kind) HasCaption() bool { return k != Audio }

// File is a file ready to be sent.
type File struct {
	Path string
	Name string
	Size int64
	Kind Kind
	MIME string
}

// Paths reports whether pasted text is one or more dropped files, and which. Terminals put
// spaces or line breaks between several. If any part doesn't exist, all of it is text. Folders
// among the files are included, for Check to refuse: their paths must not land in the message.
func Paths(pasted string) ([]string, bool) {
	if p, ok := Path(pasted); ok { // as one first: a name may contain anything
		return []string{p}, true
	}
	var paths []string
	files := false
	rest := strings.TrimLeft(pasted, " \r\n")
	for rest != "" {
		if !startsPath(rest) {
			return nil, false
		}
		// a file ends where the next one starts; other spaces belong to its name
		end := 1
		for end < len(rest) && (!strings.ContainsRune(" \r\n", rune(rest[end-1])) || !startsPath(rest[end:])) {
			end++
		}
		path, st := find(rest[:end])
		if st == nil {
			return nil, false
		}
		files = files || st.Mode().IsRegular()
		paths = append(paths, path)
		rest = strings.TrimLeft(rest[end:], " \r\n")
	}
	return paths, files
}

// startsPath reports whether s begins as terminals write a dropped file.
func startsPath(s string) bool {
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "'/") || strings.HasPrefix(s, `"/`) || strings.HasPrefix(s, "file:/")
}

// Path reports whether pasted text is a dropped file, and which. Terminals have no drop event:
// they paste the file's path, plain (Alacritty), quoted, backslash-escaped or as a file:// link.
// Only the absolute path of an existing regular file counts, so ordinary text stays text.
func Path(pasted string) (string, bool) {
	p, st := find(pasted)
	return p, st != nil && st.Mode().IsRegular()
}

// find is the path that pasted text stands for, in any of those forms, and what is there: a
// file if one of the forms is one. It is nil if nothing is.
func find(pasted string) (path string, there os.FileInfo) {
	s := strings.TrimRight(pasted, " \r\n")
	tries := []string{strings.TrimSuffix(pasted, " "), s} // as it is first: a name may contain anything
	if n := len(s); n > 2 && (s[0] == '\'' || s[0] == '"') && s[n-1] == s[0] {
		tries = append(tries, strings.ReplaceAll(s[1:n-1], `'\''`, `'`))
	}
	if u, err := url.Parse(s); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" {
		tries = append(tries, u.Path)
	}
	tries = append(tries, unescape(s))
	for _, p := range tries {
		if !filepath.IsAbs(p) {
			continue
		}
		if st, err := os.Stat(p); err == nil && (there == nil || st.Mode().IsRegular()) {
			path, there = p, st
			if st.Mode().IsRegular() {
				break
			}
		}
	}
	return path, there
}

// unescape removes shell backslashes: "my\ file" is "my file".
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Check looks at a file and says how it would be sent, or why it can't be.
func Check(path string) (File, error) {
	name := strings.ToValidUTF8(filepath.Base(path), "_")
	st, err := os.Stat(path)
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", name, reason(err))
	}
	switch {
	case !st.Mode().IsRegular():
		return File{}, fmt.Errorf("%s is not a file", name)
	case st.Size() == 0:
		return File{}, fmt.Errorf("%s is empty", name)
	case st.Size() > MaxSize:
		return File{}, fmt.Errorf("%s is too big: %s, the limit is %s", name, Size(st.Size()), Size(MaxSize))
	}
	f, err := os.Open(path)
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", name, reason(err))
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return File{}, fmt.Errorf("%s: %w", name, reason(err))
	}
	kind, typ := detect(head[:n], name)
	return File{Path: path, Name: name, Size: st.Size(), Kind: kind, MIME: typ}, nil
}

// reason drops the path from a file error: the message already starts with the name.
func reason(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// detect goes by content, so a renamed file is still sent as what it is. Only formats phones
// are known to show go as media; the rest are documents, which always arrive intact.
func detect(head []byte, name string) (Kind, string) {
	ext := strings.ToLower(filepath.Ext(name))
	typ := http.DetectContentType(head)
	switch {
	case typ == "image/jpeg", typ == "image/png":
		return Image, typ
	case len(head) >= 12 && string(head[4:8]) == "ftyp" && (ext == ".m4a" || string(head[8:11]) == "M4A"):
		return Audio, "audio/mp4" // looks like MP4 video otherwise
	case typ == "video/mp4", len(head) >= 8 && string(head[4:8]) == "ftyp" && (ext == ".mp4" || ext == ".m4v"):
		return Video, "video/mp4" // the sniffer only knows some of the MP4 brands
	case typ == "audio/mpeg", ext == ".mp3" && len(head) > 1 && head[0] == 0xff && head[1]&0xe0 == 0xe0:
		return Audio, "audio/mpeg"
	case typ == "application/ogg" && bytes.Contains(head, []byte("OpusHead")):
		return Audio, "audio/ogg; codecs=opus"
	}
	if byExt := mime.TypeByExtension(ext); byExt != "" {
		return Document, byExt // knows .docx, which looks like any zip
	}
	return Document, typ
}

// Size formats a file size for people: 2.1 MB.
func Size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

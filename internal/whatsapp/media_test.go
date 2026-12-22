package whatsapp

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/ls30378/vimsapp/internal/attach"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestFileMessages(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "https://example.invalid/x", DirectPath: "/x", MediaKey: []byte("k"),
		FileEncSHA256: []byte("e"), FileSHA256: []byte("s"), FileLength: 7, StreamingSidecar: []byte("side")}
	type media interface {
		GetURL() string
		GetDirectPath() string
		GetMediaKey() []byte
		GetFileEncSHA256() []byte
		GetFileSHA256() []byte
		GetFileLength() uint64
		GetMimetype() string
	}
	for _, c := range []struct {
		kind    attach.Kind
		caption string
		shown   string
		part    func(*waE2E.Message) media
	}{
		{attach.Image, "", "[image]", func(m *waE2E.Message) media { return m.GetImageMessage() }},
		{attach.Image, "look", "[image] look", func(m *waE2E.Message) media { return m.GetImageMessage() }},
		{attach.Video, "look", "[video] look", func(m *waE2E.Message) media { return m.GetVideoMessage() }},
		{attach.Audio, "dropped", "[audio]", func(m *waE2E.Message) media { return m.GetAudioMessage() }},
		{attach.Document, "", "[document] a.pdf", func(m *waE2E.Message) media { return m.GetDocumentMessage() }},
		{attach.Document, "look", "[document] a.pdf look", func(m *waE2E.Message) media { return m.GetDocumentMessage() }},
	} {
		sent := fileMessage(attach.File{Name: "a.pdf", Kind: c.kind, MIME: "x/y"}, c.caption, up, preview{w: 3, h: 2, jpeg: []byte("t")})
		if got := textOf(sent); got != c.shown {
			t.Errorf("sent: %q, want %q", got, c.shown)
		}
		// what comes back in history has been through the library's unwrapping
		back := (&events.Message{RawMessage: sent}).UnwrapRaw().Message
		if got := textOf(back); got != c.shown {
			t.Errorf("history: %q, want %q", got, c.shown)
		}
		p := c.part(back)
		if p.GetURL() != up.URL || p.GetDirectPath() != up.DirectPath || !bytes.Equal(p.GetMediaKey(), up.MediaKey) || p.GetMimetype() != "x/y" ||
			!bytes.Equal(p.GetFileEncSHA256(), up.FileEncSHA256) || !bytes.Equal(p.GetFileSHA256(), up.FileSHA256) || p.GetFileLength() != 7 {
			t.Errorf("%s: upload details missing: %v", c.shown, p)
		}
	}
	if got := textOf(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true)}}); got != "[voice message]" {
		t.Errorf("voice note shows as %q", got)
	}
}

func TestPreview(t *testing.T) {
	dir := t.TempDir()
	save := func(name string, w, h int) string {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct{ w, h, tw, th int }{{400, 200, 100, 50}, {30, 60, 30, 60}, {1000, 2, 100, 1}} {
		p := previewOf(save("a.png", c.w, c.h))
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(p.jpeg))
		if err != nil || p.w != c.w || p.h != c.h || cfg.Width != c.tw || cfg.Height != c.th {
			t.Errorf("%dx%d: %dx%d with a %dx%d thumbnail, %v", c.w, c.h, p.w, p.h, cfg.Width, cfg.Height, err)
		}
	}
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("\x89PNG\r\n\x1a\nbroken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := previewOf(bad); p.jpeg != nil || p.w != 0 {
		t.Errorf("a broken photo should have no preview: %+v", p)
	}
}

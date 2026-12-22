package whatsapp

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/url"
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
	encode := func(w, h int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	for _, c := range []struct{ w, h, tw, th int }{{400, 200, 100, 50}, {30, 60, 30, 60}, {1000, 2, 100, 1}} {
		p := previewOf(encode(c.w, c.h))
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(p.jpeg))
		if err != nil || p.w != c.w || p.h != c.h || cfg.Width != c.tw || cfg.Height != c.th {
			t.Errorf("%dx%d: %dx%d with a %dx%d thumbnail, %v", c.w, c.h, p.w, p.h, cfg.Width, cfg.Height, err)
		}
	}
	if p := previewOf([]byte("\x89PNG\r\n\x1a\nbroken")); p.jpeg != nil || p.w != 0 {
		t.Errorf("a broken photo should have no preview: %+v", p)
	}
}

// A phone held upright stores the photo on its side and says so: the preview must stand up.
func TestPreviewIsTurnedUpright(t *testing.T) {
	// stored 80x40, red on the left half
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for i := range 80 * 40 {
		c := color.RGBA{0, 0, 255, 255}
		if i%80 < 40 {
			c = color.RGBA{255, 0, 0, 255}
		}
		img.Set(i%80, i/80, c)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		orientation byte
		w, h        int
		red         image.Point // where the red half must show
	}{{1, 80, 40, image.Pt(10, 20)}, {3, 80, 40, image.Pt(70, 20)}, {6, 40, 80, image.Pt(20, 10)}, {8, 40, 80, image.Pt(20, 70)}} {
		exif := "\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00" + string([]byte{c.orientation}) + "\x00\x00\x00\x00\x00\x00"
		p := previewOf([]byte("\xff\xd8" + exif + b.String()[2:]))
		thumb, err := jpeg.Decode(bytes.NewReader(p.jpeg))
		if err != nil || p.w != c.w || p.h != c.h {
			t.Fatalf("orientation %d: %dx%d, %v", c.orientation, p.w, p.h, err)
		}
		if r, _, blue, _ := thumb.At(c.red.X, c.red.Y).RGBA(); r < blue {
			t.Errorf("orientation %d: turned the wrong way", c.orientation)
		}
	}
}

func TestUploadErrorsDoNotShowTheAddress(t *testing.T) {
	err := fmt.Errorf("upload: %w", &url.Error{Op: "Post", URL: "https://example.invalid/?auth=token", Err: errors.New("timeout")})
	if got := short(err).Error(); got != "timeout" {
		t.Fatalf("got %q", got)
	}
}

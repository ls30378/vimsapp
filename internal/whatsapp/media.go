package whatsapp

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	_ "image/png" // so PNG photos get a thumbnail too
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ls30378/vimsapp/internal/attach"
	"github.com/ls30378/vimsapp/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// FileSentMsg reports what became of one file: M on success, otherwise Err.
type FileSentMsg struct {
	M    store.Msg
	Chat string
	Path string
	Err  error
}

// uploadWait is generous: the largest file on a slow connection takes minutes.
const uploadWait = 15 * time.Minute

var mediaTypes = map[attach.Kind]whatsmeow.MediaType{
	attach.Document: whatsmeow.MediaDocument,
	attach.Image:    whatsmeow.MediaImage,
	attach.Video:    whatsmeow.MediaVideo,
	attach.Audio:    whatsmeow.MediaAudio,
}

// SendFile uploads a file and sends it. The file is looked at again here: it may have changed
// since it was attached. A caption on a kind that has none (see attach.Kind.HasCaption) is dropped.
func (w *Client) SendFile(chat, path, caption string) tea.Cmd {
	return func() tea.Msg {
		m, err := w.sendFile(chat, path, caption)
		return FileSentMsg{M: m, Chat: chat, Path: path, Err: err}
	}
}

func (w *Client) sendFile(chat, path, caption string) (store.Msg, error) {
	jid, err := types.ParseJID(chat)
	if err != nil {
		return store.Msg{}, err
	}
	file, err := attach.Check(path)
	if err != nil {
		return store.Msg{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return store.Msg{}, err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), uploadWait)
	defer cancel()
	up, err := w.cli.UploadReader(ctx, f, nil, mediaTypes[file.Kind])
	if err != nil {
		return store.Msg{}, err
	}
	var pic preview
	if file.Kind == attach.Image {
		pic = previewOf(path)
	}
	return w.deliver(ctx, chat, jid, fileMessage(file, caption, up, pic))
}

// fileMessage builds the message for an uploaded file.
func fileMessage(f attach.File, caption string, up whatsmeow.UploadResponse, pic preview) *waE2E.Message {
	var text *string
	if caption != "" {
		text = proto.String(caption)
	}
	switch f.Kind {
	case attach.Image:
		m := &waE2E.ImageMessage{
			Caption: text, Mimetype: proto.String(f.MIME), JPEGThumbnail: pic.jpeg,
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
		}
		if pic.w > 0 {
			m.Width, m.Height = proto.Uint32(uint32(pic.w)), proto.Uint32(uint32(pic.h))
		}
		return &waE2E.Message{ImageMessage: m}
	case attach.Video:
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
			Caption: text, Mimetype: proto.String(f.MIME), StreamingSidecar: up.StreamingSidecar,
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
		}}
	case attach.Audio:
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			Mimetype: proto.String(f.MIME), PTT: proto.Bool(false),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
		}}
	}
	doc := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		Caption: text, Mimetype: proto.String(f.MIME), FileName: proto.String(f.Name), Title: proto.String(f.Name),
		URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
	}}
	if caption != "" { // the official apps wrap a document that has a caption
		return &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: doc}}
	}
	return doc
}

// preview is what a phone shows until it has downloaded the photo.
type preview struct {
	jpeg []byte
	w, h int // of the full photo
}

const (
	thumbSide = 100
	maxPixels = 50 << 20 // decoding needs about 4 bytes for each
)

// previewOf makes a photo's preview. Without one the photo still sends, so problems are ignored.
func previewOf(path string) preview {
	data, err := os.ReadFile(path)
	if err != nil {
		return preview{}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return preview{}
	}
	p := preview{w: cfg.Width, h: cfg.Height}
	if cfg.Width > maxPixels/cfg.Height {
		return p
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return p
	}
	b := src.Bounds()
	long := max(b.Dx(), b.Dy(), thumbSide)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, b.Dx()*thumbSide/long), max(1, b.Dy()*thumbSide/long)))
	for y := range dst.Rect.Dy() {
		for x := range dst.Rect.Dx() {
			dst.Set(x, y, src.At(b.Min.X+x*b.Dx()/dst.Rect.Dx(), b.Min.Y+y*b.Dy()/dst.Rect.Dy()))
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 60}) == nil {
		p.jpeg = out.Bytes()
	}
	return p
}

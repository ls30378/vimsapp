package whatsapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png" // so PNG photos get a thumbnail too
	"io"
	"net/url"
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
		return FileSentMsg{M: m, Chat: chat, Path: path, Err: short(err)}
	}
}

// short drops the address from a network error: it is long, and an upload's holds a token.
func short(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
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
	body := io.LimitReader(f, attach.MaxSize) // it could still be growing
	var pic preview
	if file.Kind == attach.Image || file.Kind == attach.Video {
		data, err := io.ReadAll(body)
		if err != nil {
			return store.Msg{}, err
		}
		if data, err = attach.Strip(file.Kind, file.MIME, data); err != nil {
			return store.Msg{}, fmt.Errorf("%s: %w", file.Name, err)
		}
		if file.Kind == attach.Image {
			pic = previewOf(data)
		}
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), uploadWait)
	defer cancel()
	up, err := w.cli.UploadReader(ctx, body, nil, mediaTypes[file.Kind])
	if err != nil {
		return store.Msg{}, err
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
	w, h int // of the full photo, upright
}

const (
	thumbSide = 100
	maxPixels = 50 << 20 // don't decode anything bigger just for a thumbnail
)

// previewOf makes a photo's preview. Without one the photo still sends, so problems are ignored.
func previewOf(data []byte) preview {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return preview{}
	}
	turn := attach.Orientation(data)
	p := preview{w: cfg.Width, h: cfg.Height}
	if turn >= 5 { // lying on its side
		p.w, p.h = p.h, p.w
	}
	if cfg.Width > maxPixels/cfg.Height {
		return p
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return p
	}
	long := max(p.w, p.h, thumbSide)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, p.w*thumbSide/long), max(1, p.h*thumbSide/long)))
	draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src) // behind transparent parts
	min := src.Bounds().Min
	for y := range dst.Rect.Dy() {
		for x := range dst.Rect.Dx() {
			sx, sy := upright(turn, x*p.w/dst.Rect.Dx(), y*p.h/dst.Rect.Dy(), cfg.Width, cfg.Height)
			at := image.Rect(x, y, x+1, y+1)
			draw.Draw(dst, at, src, image.Pt(min.X+sx, min.Y+sy), draw.Over)
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 60}) == nil {
		p.jpeg = out.Bytes()
	}
	return p
}

// upright finds the stored pixel (of a w by h photo) shown at x, y once the photo is turned
// the way its EXIF orientation says.
func upright(orientation, x, y, w, h int) (int, int) {
	switch orientation {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return y, h - 1 - x
	case 7:
		return w - 1 - y, h - 1 - x
	case 8:
		return w - 1 - y, x
	}
	return x, y
}

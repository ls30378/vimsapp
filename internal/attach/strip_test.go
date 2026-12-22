package attach

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

const secret = "GPS 42.6629 21.1655"

func picture() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range 800 {
		img.Set(i%40, i/40, color.RGBA{uint8(i), uint8(i / 3), 90, 255})
	}
	return img
}

func segment(marker byte, body string) string {
	return string([]byte{0xff, marker, byte((len(body) + 2) >> 8), byte(len(body) + 2)}) + body
}

func exif(order binary.AppendByteOrder, orientation uint16) string {
	b := []byte("MM")
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		b = []byte("II")
	}
	b = order.AppendUint16(b, 42)
	b = order.AppendUint32(b, 8)
	b = order.AppendUint16(b, 2)
	for _, e := range [][2]uint16{{0x010f, 7}, {0x0112, orientation}} {
		b = order.AppendUint16(b, e[0])
		b = order.AppendUint16(b, 3)
		b = order.AppendUint32(b, 1)
		b = order.AppendUint16(b, e[1])
		b = append(b, 0, 0)
	}
	return "Exif\x00\x00" + string(b) + "\x00\x00\x00\x00" + secret
}

func TestStripJPEG(t *testing.T) {
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, picture(), nil); err != nil {
		t.Fatal(err)
	}
	for _, o := range []uint16{1, 6, 8} {
		for _, order := range []binary.AppendByteOrder{binary.BigEndian, binary.LittleEndian} {
			icc := segment(0xe2, "ICC_PROFILE\x00\x01\x01colours")
			photo := "\xff\xd8\x00\x00" + segment(0xe1, exif(order, o)) + segment(0xe1, "http://ns.adobe.com/xap/1.0/\x00"+secret) + icc +
				segment(0xe2, "MPF\x00"+secret) + segment(0xed, "Photoshop"+secret) + segment(0xfe, secret) + plain.String()[2:] + secret
			out, err := Strip(Image, "image/jpeg", []byte(photo))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(out, []byte(secret)) || !bytes.Contains(out, []byte(icc)) {
				t.Fatalf("orientation %d: secrets left, or colours gone", o)
			}
			if got := Orientation(out); got != int(o) {
				t.Fatalf("orientation %d became %d", o, got)
			}
			same(t, out, plain.Bytes())
		}
	}
}

// Photo data with restart markers, filler and stray bytes, which viewers accept.
func TestStripJPEGKeepsOddButValidData(t *testing.T) {
	photo := "\xff\xd8\x00\x00" + segment(0xda, "scan") + "ab\xff\x00\xff\xd0cd\xff\xff\xd1ef" + "\xff\xff\xd9" + secret
	out, err := Strip(Image, "image/jpeg", []byte(photo))
	if want := "\xff\xd8" + segment(0xda, "scan") + "ab\xff\x00\xff\xd0cd\xff\xff\xd1ef\xff\xff\xd9"; err != nil || string(out) != want {
		t.Fatalf("%q, %v", out, err)
	}
}

func same(t *testing.T, a, b []byte) {
	t.Helper()
	x, _, err := image.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	y, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 800 {
		if x.At(i%40, i/40) != y.At(i%40, i/40) {
			t.Fatal("the picture changed")
		}
	}
}

func TestStripPNG(t *testing.T) {
	var plain bytes.Buffer
	if err := png.Encode(&plain, picture()); err != nil {
		t.Fatal(err)
	}
	chunk := func(typ, body string) string {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
		b = append(b, typ+body...)
		return string(binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE([]byte(typ+body))))
	}
	s := plain.String()
	out, err := Strip(Image, "image/png", []byte(s[:33]+chunk("eXIf", secret)+chunk("tEXt", secret)+chunk("iTXt", secret)+s[33:]+secret))
	if err != nil || !bytes.Equal(out, plain.Bytes()) {
		t.Fatalf("not the plain picture again: %v", err)
	}
}

func box(typ, body string) string {
	return string(binary.BigEndian.AppendUint32(nil, uint32(len(body)+8))) + typ + body
}

func TestStripMP4(t *testing.T) {
	long := "\x00\x00\x00\x01mdat" + string(binary.BigEndian.AppendUint64(nil, 16+5)) + "video"
	build := func(note, times string, names ...string) string {
		var notes string
		for _, n := range names {
			notes += box(n, note)
		}
		times64 := times + times
		return box("ftyp", "mp42") + long + box("moov", box("mvhd", "\x00\x00\x00\x00"+times+"scale")+
			box("trak", box("tkhd", "\x01\x00\x00\x00"+times64+"track")+box("mdia", box("mdhd", "\x00\x00\x00\x00"+times+"scale")+box("minf", "samples")+notes)+notes)+notes) + notes
	}
	in := []byte(build(secret, "12345678", "udta", "meta", "uuid", "XMP_", "free", "skip"))
	want := build(string(make([]byte, len(secret))), string(make([]byte, 8)), "free", "free", "free", "free", "free", "free")
	out, err := Strip(Video, "video/mp4", in)
	if err != nil || string(out) != want {
		t.Fatalf("%q, %v", out, err)
	}
	if !bytes.Contains(in, []byte(secret)) {
		t.Fatal("the input must not change")
	}
}

func TestStripLeavesDocumentsAndRefusesDamage(t *testing.T) {
	raw := []byte("\xff\xd8" + segment(0xe1, exif(binary.BigEndian, 6)))
	if out, err := Strip(Document, "image/jpeg", raw); err != nil || !bytes.Equal(out, raw) {
		t.Fatal("documents go byte for byte")
	}
	for _, c := range []struct {
		kind Kind
		mime string
		data string
	}{
		{Image, "image/jpeg", string(raw)}, {Image, "image/jpeg", "\xff\xd8\xff\xe1\x00"}, {Image, "image/jpeg", ""},
		{Image, "image/png", "\x89PNG\r\n\x1a\n\xff\xff\xff\xffIDAT...."}, {Video, "video/mp4", box("ftyp", "mp42") + "\x00\x00\xff\x00moov...."},
	} {
		if _, err := Strip(c.kind, c.mime, []byte(c.data)); err == nil {
			t.Errorf("%s %q should be refused", c.mime, c.data)
		}
	}
}

// Files come from anywhere: broken ones must give an error, never a crash.
func FuzzStrip(f *testing.F) {
	f.Add([]byte("\xff\xd8" + segment(0xe1, exif(binary.LittleEndian, 6)) + segment(0xda, "x") + "ab\xff\x00\xff\xd9"))
	f.Add([]byte("\x89PNG\r\n\x1a\n" + "\x00\x00\x00\x00IEND1234"))
	f.Add([]byte(box("moov", box("trak", box("udta", "x")))))
	f.Fuzz(func(_ *testing.T, data []byte) {
		for _, mime := range []string{"image/jpeg", "image/png"} {
			_, _ = Strip(Image, mime, data)
		}
		_, _ = Strip(Video, "video/mp4", data)
		Orientation(data)
	})
}

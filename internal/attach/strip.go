package attach

import (
	"bytes"
	"encoding/binary"
	"errors"
)

var errDamaged = errors.New("the file is damaged or incomplete")

// Strip removes what a photo or video says about where, when and with what it was taken, as
// WhatsApp's own apps do: phones write the GPS position into both. The picture itself is not
// touched. Documents and audio are returned as they are.
func Strip(kind Kind, mime string, data []byte) ([]byte, error) {
	switch {
	case kind == Image && mime == "image/jpeg":
		return stripJPEG(data)
	case kind == Image && mime == "image/png":
		return stripPNG(data)
	case kind == Video:
		return stripMP4(data)
	}
	return data, nil
}

// stripJPEG keeps the segments needed to draw the photo and drops the rest: EXIF, XMP, IPTC,
// comments, and anything after the end, where phones put extra pictures and motion clips.
// How the phone was held (the orientation) is the one EXIF value put back.
func stripJPEG(data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
		return nil, errDamaged
	}
	out := make([]byte, 0, len(data))
	out = append(out, 0xff, 0xd8)
	if o := Orientation(data); o > 1 {
		out = append(out, 0xff, 0xe1, 0, 34)
		out = append(out, "Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08"+"\x00\x01"+"\x01\x12\x00\x03\x00\x00\x00\x01\x00"...)
		out = append(out, byte(o), 0, 0, 0, 0, 0, 0)
	}
	for i := 2; ; {
		for i < len(data) && data[i] != 0xff { // stray bytes between segments: every viewer skips them
			i++
		}
		if i+1 >= len(data) {
			return nil, errDamaged
		}
		marker := data[i+1]
		switch {
		case marker == 0xff: // padding
			i++
			continue
		case marker == 0xd9:
			return append(out, 0xff, 0xd9), nil
		}
		if i+4 > len(data) {
			return nil, errDamaged
		}
		end := i + 2 + int(binary.BigEndian.Uint16(data[i+2:]))
		if end < i+4 || end > len(data) {
			return nil, errDamaged
		}
		if marker == 0xda { // the picture follows: up to the next real marker
			for end+1 < len(data) && (data[end] != 0xff || data[end+1] == 0 || data[end+1] == 0xff || (data[end+1] >= 0xd0 && data[end+1] <= 0xd7)) {
				end++
			}
		}
		if keepSegment(marker, data[i+4:end]) {
			out = append(out, data[i:end]...)
		}
		i = end
	}
}

func keepSegment(marker byte, body []byte) bool {
	switch {
	case marker == 0xe0, marker == 0xee: // JFIF and Adobe: how colours are stored
		return true
	case marker == 0xe2:
		return bytes.HasPrefix(body, []byte("ICC_PROFILE\x00"))
	}
	return marker != 0xfe && (marker < 0xe0 || marker > 0xef)
}

// Orientation reads how a JPEG must be turned to be upright: 1 (as it is) to 8, as in EXIF.
func Orientation(data []byte) int {
	for i := 2; i+4 <= len(data) && (data[i] != 0xff || data[i+1] != 0xda); {
		if data[i] != 0xff || data[i+1] == 0xff {
			i++
			continue
		}
		end := i + 2 + int(binary.BigEndian.Uint16(data[i+2:]))
		if end < i+4 || end > len(data) {
			break
		}
		if body := data[i+4 : end]; data[i+1] == 0xe1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
			return tiffOrientation(body[6:])
		}
		i = end
	}
	return 1
}

func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if b[0] == 'I' {
		order = binary.LittleEndian
	}
	at := uint64(order.Uint32(b[4:]))
	if at+2 > uint64(len(b)) {
		return 1
	}
	entries := b[at+2:]
	for range order.Uint16(b[at:]) {
		if len(entries) < 12 {
			break
		}
		if order.Uint16(entries) == 0x0112 {
			if o := int(order.Uint16(entries[8:])); o >= 1 && o <= 8 {
				return o
			}
			break
		}
		entries = entries[12:]
	}
	return 1
}

// stripPNG keeps only the chunks that affect how the picture looks.
func stripPNG(data []byte) ([]byte, error) {
	const header = "\x89PNG\r\n\x1a\n"
	if !bytes.HasPrefix(data, []byte(header)) {
		return nil, errDamaged
	}
	out := append(make([]byte, 0, len(data)), header...)
	for rest := data[len(header):]; len(rest) >= 12; {
		n := uint64(binary.BigEndian.Uint32(rest)) + 12 // length, type and checksum
		if n > uint64(len(rest)) {
			break
		}
		typ := string(rest[4:8])
		switch typ {
		case "IHDR", "PLTE", "IDAT", "IEND", "tRNS", "gAMA", "cHRM", "sRGB", "iCCP", "cICP", "sBIT", "bKGD", "pHYS", "acTL", "fcTL", "fdAT":
			out = append(out, rest[:n]...)
		}
		if typ == "IEND" {
			return out, nil
		}
		rest = rest[n:]
	}
	return nil, errDamaged
}

// stripMP4 blanks the boxes that describe the video. They keep their place and size, because
// the rest of the file refers to positions in it.
func stripMP4(data []byte) ([]byte, error) {
	out := bytes.Clone(data)
	if err := blankBoxes(out, 0); err != nil {
		return nil, err
	}
	return out, nil
}

func blankBoxes(b []byte, depth int) error {
	if depth > 3 { // moov, trak, mdia: real files go no deeper
		return errDamaged
	}
	for len(b) >= 8 {
		size, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		switch size {
		case 0: // up to the end
			size = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return errDamaged
			}
			size, head = binary.BigEndian.Uint64(b[8:]), 16
		}
		if size < head || size > uint64(len(b)) {
			return errDamaged
		}
		body := b[head:size]
		switch string(b[4:8]) {
		case "udta", "meta", "uuid", "XMP_", "free", "skip": // the last two may hold leftovers
			copy(b[4:], "free")
			clear(body)
		case "mvhd", "tkhd", "mdhd": // when it was made and changed, right after the version
			if len(body) >= 12 {
				n := 8
				if body[0] == 1 {
					n = 16
				}
				clear(body[4:min(4+n, len(body))])
			}
		case "moov", "trak", "mdia":
			if err := blankBoxes(body, depth+1); err != nil {
				return err
			}
		}
		b = b[size:]
	}
	return nil
}

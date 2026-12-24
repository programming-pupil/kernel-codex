package images

import (
	"encoding/binary"
	"image"
)

// turned is how a JPEG is to be shown, as its EXIF says it: 1 as it is, 2
// to 8 mirrored, turned, or both. A phone held upright writes the picture
// lying on its side, and 6 next to it.
type turned int

const upright turned = 1

// size is the size of a picture of w by h once turned; and the other way
// round, for turning swaps the sides or does not.
func (t turned) size(w, h int) (int, int) {
	if t >= 5 {
		return h, w
	}
	return w, h
}

// apply turns m.
func (t turned) apply(m *image.RGBA) *image.RGBA {
	if t == upright {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	tw, th := t.size(w, h)
	out := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := range th {
		for x := range tw {
			fx, fy := x, y // where in m the pixel comes from
			switch t {
			case 2: // mirrored left to right
				fx = w - 1 - x
			case 3: // upside down
				fx, fy = w-1-x, h-1-y
			case 4: // mirrored top to bottom
				fy = h - 1 - y
			case 5: // mirrored along the diagonal
				fx, fy = y, x
			case 6: // to be turned right
				fx, fy = y, h-1-x
			case 7: // mirrored along the other diagonal
				fx, fy = w-1-y, h-1-x
			case 8: // to be turned left
				fx, fy = w-1-y, x
			}
			copy(out.Pix[out.PixOffset(x, y):][:4], m.Pix[m.PixOffset(fx, fy):][:4])
		}
	}
	return out
}

// orientation reads how the JPEG b is to be turned: upright if its EXIF
// does not say, or says nothing sensible.
func orientation(b []byte) turned {
	// A JPEG is segments, each FF, its kind, its length and its content,
	// until the pixels start. EXIF is an APP1 (E1).
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		kind, n := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		if kind == 0xDA || n < 2 || i+2+n > len(b) { // DA: the pixels
			break
		}
		if s := b[i+4 : i+2+n]; kind == 0xE1 && len(s) > 6 && string(s[:6]) == "Exif\x00\x00" {
			return exifOrientation(s[6:])
		}
		i += 2 + n
	}
	return upright
}

// exifOrientation reads tag 0x0112 of the first directory of a TIFF, which
// is what EXIF is.
func exifOrientation(t []byte) turned {
	var order binary.ByteOrder = binary.BigEndian
	switch {
	case len(t) < 8:
		return upright
	case string(t[:2]) == "II":
		order = binary.LittleEndian
	case string(t[:2]) != "MM":
		return upright
	}
	at := int(order.Uint32(t[4:]))
	if at < 8 || at > len(t)-2 {
		return upright
	}
	entries := t[at+2:]
	for range order.Uint16(t[at:]) {
		if len(entries) < 12 {
			break
		}
		if order.Uint16(entries) == 0x0112 {
			if v := turned(order.Uint16(entries[8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
		entries = entries[12:]
	}
	return upright
}

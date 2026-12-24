// Package images makes a picture ready to send to a model: it checks that
// it is one, and makes it smaller if the model would not take it as big as
// it is. Lesson 59.
//
// Every picture goes through Prepare before it is in a session's history,
// whoever it comes from. Two reasons. One the server cannot read fails the
// request it is in, and, once in the history, every request after it: it
// has to be found out before. And one bigger than the model takes is made
// smaller by the server, after it was uploaded, written to the session's
// file, and uploaded again with each request: better do it once, here.
//
// Codex's counterparts are utils/image (codex-utils-image) and
// core/src/image_preparation.rs. This package uses the standard library
// only: it reads PNG, JPEG and GIF. Any other format needs a decoder
// registered with package image, as golang.org/x/image/webp does when a
// program imports it.
package images

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // Decode reads it
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"sync"
)

const (
	// MaxFileBytes is the biggest file Prepare reads: 79 MiB, Codex's
	// MAX_SANITIZED_IMAGE_BYTES.
	MaxFileBytes = 79 << 20
	// maxDecodedBytes is the most memory a picture may take once decoded.
	// 512 MiB is what the image crate Codex uses stops at by default.
	maxDecodedBytes = 512 << 20
	// jpegQuality is what a JPEG made smaller is written with: Codex's 85.
	jpegQuality = 85
)

// ErrTooLarge is wrapped by the errors of a picture that is one, and too
// big to open: a smaller one would do.
var ErrTooLarge = errors.New("too large")

// Prepared is a picture ready to send.
type Prepared struct {
	Bytes []byte // the file: shared with the cache, not to be changed
	MIME  string // "image/png", "image/jpeg", …: what Bytes is, whatever the file was called
	// Width and Height are its size in pixels; SourceWidth and
	// SourceHeight what they were in the file given.
	Width, Height, SourceWidth, SourceHeight int
}

// Resized says whether the picture was made smaller.
func (p *Prepared) Resized() bool {
	return p.Width != p.SourceWidth || p.Height != p.SourceHeight
}

// decoding lets one picture be decoded at a time in the whole program:
// calls that run side by side may each open one, and maxDecodedBytes is
// for all of them.
var decoding sync.Mutex

// Prepare returns the picture in file b, no bigger than budget. What b is
// is told by its first bytes: a name may say anything.
//
//   - A PNG, a JPEG or a WebP that fits goes as it is, byte for byte. It
//     is decoded all the same, to see that it can be.
//   - One that does not fit is made smaller, and written as a JPEG if it
//     was one, as a PNG otherwise.
//   - A format the API does not take, or, as a GIF, only with one frame,
//     becomes a PNG: of its first frame.
//   - A JPEG whose EXIF says it is to be turned, as phones write them, is
//     turned: the model may not read EXIF, and the JPEG written here has
//     none.
//
// Its size is read first, from its header alone, and one that would take
// more than 512 MiB of memory is not decoded: a file of some KB may be a
// picture of some GB. Prepare keeps its last answers (Cache).
func Prepare(b []byte, budget Budget) (*Prepared, error) {
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("%w: the file has %d bytes, more than %d", ErrTooLarge, len(b), MaxFileBytes)
	}
	k := keyOf(b, budget)
	if p := prepared.get(k); p != nil {
		return p, nil
	}
	decoding.Lock()
	defer decoding.Unlock()
	if p := prepared.get(k); p != nil { // made while this one waited
		return p, nil
	}
	p, err := prepare(b, budget)
	if err != nil {
		return nil, err
	}
	prepared.put(k, p)
	return p, nil
}

func prepare(b []byte, budget Budget) (*Prepared, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, unreadable(b, err)
	}
	if size := decodedBytes(cfg); size > maxDecodedBytes {
		return nil, fmt.Errorf("%w: %dx%d pixels take %d MiB of memory, more than %d", ErrTooLarge,
			cfg.Width, cfg.Height, size>>20, maxDecodedBytes>>20)
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, unreadable(b, err)
	}
	turn := upright
	if format == "jpeg" {
		turn = orientation(b)
	}
	w, h := turn.size(cfg.Width, cfg.Height)
	p := &Prepared{Bytes: b, MIME: "image/" + format, Width: w, Height: h, SourceWidth: w, SourceHeight: h}
	p.Width, p.Height = budget.Fit(w, h)
	asIs := format == "png" || format == "jpeg" || format == "webp"
	if asIs && !p.Resized() && turn == upright {
		return p, nil
	}
	if format == "gif" {
		m = onCanvas(m, cfg.Width, cfg.Height)
	}
	if p.Resized() || turn != upright {
		sw, sh := turn.size(p.Width, p.Height) // the size before it is turned
		m = turn.apply(scale(m, sw, sh))
	}
	var out bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&out, m, &jpeg.Options{Quality: jpegQuality})
	} else {
		p.MIME = "image/png"
		err = png.Encode(&out, m)
	}
	if err != nil {
		return nil, fmt.Errorf("writing it again: %w", err)
	}
	p.Bytes = out.Bytes()
	return p, nil
}

// decodedBytes is about how much memory the picture of cfg takes decoded.
func decodedBytes(cfg image.Config) uint64 {
	perPixel := uint64(4)
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model:
		perPixel = 8
	case color.YCbCrModel: // 1.5 to 3, by how the colors were sampled
		perPixel = 3
	case color.Gray16Model:
		perPixel = 2
	case color.GrayModel:
		perPixel = 1
	default:
		if _, ok := cfg.ColorModel.(color.Palette); ok {
			perPixel = 1
		}
	}
	// No overflow: PNG, the format with the longest sides, has 31 bits for
	// each, and package png refuses the ones whose product times 8 does
	// not fit in 63.
	return uint64(cfg.Width) * uint64(cfg.Height) * perPixel
}

// unreadable says why b could not be read: what it is, if it is no picture
// this program can decode, and what the decoder says otherwise.
func unreadable(b []byte, err error) error {
	if !errors.Is(err, image.ErrFormat) {
		return fmt.Errorf("the image is broken: %w", err)
	}
	is, _, _ := strings.Cut(http.DetectContentType(b), ";")
	if strings.HasPrefix(is, "image/") {
		return fmt.Errorf("its format is %s, which cannot be read here: convert it to PNG or JPEG first", is)
	}
	return fmt.Errorf("its content is not an image but %s", is)
}

// onCanvas is m on a canvas of w by h: a GIF's frame may be smaller than
// the picture, and anywhere in it.
func onCanvas(m image.Image, w, h int) image.Image {
	r := image.Rect(0, 0, w, h)
	if m.Bounds() == r {
		return m
	}
	c := image.NewRGBA(r)
	draw.Draw(c, m.Bounds(), m, m.Bounds().Min, draw.Src)
	return c
}

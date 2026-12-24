package images

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

// plain is a picture of w by h, all of one color.
func plain(w, h int, c color.Color) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return m
}

func pngOf(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// decoded is the picture in p, checked to be what p says it is.
func decoded(t *testing.T, p *Prepared) image.Image {
	t.Helper()
	m, format, err := image.Decode(bytes.NewReader(p.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimPrefix(p.MIME, "image/"); format != want {
		t.Errorf("the bytes are a %s, MIME says %s", format, p.MIME)
	}
	if b := m.Bounds(); b.Dx() != p.Width || b.Dy() != p.Height {
		t.Errorf("the picture is %dx%d, it says %dx%d", b.Dx(), b.Dy(), p.Width, p.Height)
	}
	return m
}

// near says whether m's pixel at x, y is c, to some 6%: a JPEG is not exact.
func near(m image.Image, x, y int, c color.Color) bool {
	r, g, b, a := m.At(x, y).RGBA()
	wr, wg, wb, wa := c.RGBA()
	ok := func(v, w uint32) bool { return max(v, w)-min(v, w) < 0x1000 }
	return ok(r, wr) && ok(g, wg) && ok(b, wb) && ok(a, wa)
}

var red, blue = color.RGBA{220, 30, 30, 255}, color.RGBA{30, 60, 220, 255}

// TestFit: the examples of OpenAI's guide, for detail
// "high", and what gpt-6-luna was seen to bill (Lesson 59's requests).
func TestFit(t *testing.T) {
	guide := Budget{MaxSide: 65535, MaxPatches: 2500} // gpt-6-astra, high
	for _, tt := range []struct {
		b                    Budget
		w, h, tw, th, tokens int
	}{
		{guide, 1024, 1024, 1024, 1024, 1229},
		{guide, 2048, 2048, 1600, 1600, 3000},
		{guide, 4096, 512, 4096, 512, 2458},
		{High, 2048, 2048, 1600, 1600, 3000},     // seen: 3001
		{High, 3000, 2000, 1920, 1280, 2880},     // the longest side, then the patches
		{Original, 320, 192, 320, 192, 72},       // seen: 73
		{Original, 33, 33, 33, 33, 5},            // seen: 5: one pixel too many is three more patches
		{Original, 2048, 2048, 2048, 2048, 4916}, // seen: 4916
		{Original, 9000, 100, 6000, 67, 677},
		{Original, 100, 9000, 67, 6000, 677},
		{Original, 1, 1, 1, 1, 2},
		{Original, 100000, 1, 6000, 1, 226}, // a side is never 0
	} {
		w, h := tt.b.Fit(tt.w, tt.h)
		if w != tt.tw || h != tt.th || Tokens(w, h) != int64(tt.tokens) {
			t.Errorf("%v: %dx%d becomes %dx%d, %d tokens; want %dx%d, %d", tt.b, tt.w, tt.h, w, h, Tokens(w, h), tt.tw, tt.th, tt.tokens)
		}
	}
	for _, b := range []Budget{High, Original} {
		for w := 1; w < 20000; w += 313 {
			for h := 1; h < 20000; h += 197 {
				tw, th := b.Fit(w, h)
				if !b.fits(tw, th) || tw > w || th > h || tw < 1 || th < 1 {
					t.Fatalf("%v: %dx%d becomes %dx%d", b, w, h, tw, th)
				}
				if again, h2 := b.Fit(tw, th); again != tw || h2 != th {
					t.Fatalf("%v: %dx%d is made smaller twice: %dx%d", b, tw, th, again, h2)
				}
			}
		}
	}
}

// TestPrepareAsItIs: a PNG or a JPEG that fits goes out byte for byte, as
// what it is.
func TestPrepareAsItIs(t *testing.T) {
	for mime, b := range map[string][]byte{"image/png": pngOf(t, plain(40, 30, red)), "image/jpeg": jpegOf(t, plain(40, 30, red))} {
		p, err := Prepare(b, High)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(p.Bytes, b) || p.MIME != mime || p.Resized() {
			t.Errorf("%s: came back as %s, %d bytes of %d, resized %v", mime, p.MIME, len(p.Bytes), len(b), p.Resized())
		}
		decoded(t, p)
	}
}

// TestPrepareSmaller: one that does not fit is made smaller, in its own
// format; what was where stays there.
func TestPrepareSmaller(t *testing.T) {
	m := plain(400, 200, red)
	draw.Draw(m, image.Rect(200, 0, 400, 200), image.NewUniform(blue), image.Point{}, draw.Src)
	small := Budget{MaxSide: 100, MaxPatches: 100}
	for mime, b := range map[string][]byte{"image/png": pngOf(t, m), "image/jpeg": jpegOf(t, m)} {
		p, err := Prepare(b, small)
		if err != nil {
			t.Fatal(err)
		}
		if p.MIME != mime || p.Width != 100 || p.Height != 50 || p.SourceWidth != 400 || p.SourceHeight != 200 || !p.Resized() {
			t.Errorf("%s: %s, %dx%d from %dx%d", mime, p.MIME, p.Width, p.Height, p.SourceWidth, p.SourceHeight)
		}
		if got := decoded(t, p); !near(got, 20, 25, red) || !near(got, 80, 25, blue) {
			t.Errorf("%s: left %v, right %v", mime, got.At(20, 25), got.At(80, 25))
		}
	}
	// The same file under another budget is another picture: the cache
	// must not mix them up.
	p, err := Prepare(pngOf(t, m), Budget{MaxSide: 200, MaxPatches: 100})
	if err != nil || p.Width != 200 {
		t.Errorf("with a longer side: %+v, %v", p, err)
	}
}

// TestPrepareGIF: a GIF goes as a PNG of its first frame, which may cover
// only a corner of the picture.
func TestPrepareGIF(t *testing.T) {
	pal := color.Palette{color.RGBA{}, red, blue}
	frame := func(r image.Rectangle, i uint8) *image.Paletted {
		m := image.NewPaletted(r, pal)
		for j := range m.Pix {
			m.Pix[j] = i
		}
		return m
	}
	var b bytes.Buffer
	err := gif.EncodeAll(&b, &gif.GIF{
		Image:  []*image.Paletted{frame(image.Rect(40, 20, 60, 30), 1), frame(image.Rect(0, 0, 100, 50), 2)},
		Delay:  []int{0, 0},
		Config: image.Config{ColorModel: pal, Width: 100, Height: 50},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, budget := range []Budget{High, {MaxSide: 50, MaxPatches: 10}} {
		p, err := Prepare(b.Bytes(), budget)
		if err != nil {
			t.Fatal(err)
		}
		m := decoded(t, p)
		k := p.Width * 100 / 100 // in hundredths of the width
		at := func(x, y int) (int, int) { return x * k / 100, y * k / 100 }
		x, y := at(50, 25)
		cx, cy := at(10, 10)
		if p.MIME != "image/png" || p.SourceWidth != 100 || !near(m, x, y, red) || !near(m, cx, cy, color.RGBA{}) {
			t.Errorf("%v: %s, %dx%d, middle %v, corner %v", budget, p.MIME, p.Width, p.Height, m.At(x, y), m.At(cx, cy))
		}
	}
}

// withOrientation puts an EXIF segment that says v in front of a JPEG's.
func withOrientation(jpg []byte, order binary.AppendByteOrder, v uint16) []byte {
	mark := "MM"
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		mark = "II"
	}
	tiff := []byte(mark)
	tiff = order.AppendUint16(tiff, 42)
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 2) // two entries: another one first
	for _, e := range [][2]uint16{{0x0100, 7}, {0x0112, v}} {
		tiff = order.AppendUint16(tiff, e[0])
		tiff = order.AppendUint16(tiff, 3)
		tiff = order.AppendUint32(tiff, 1)
		tiff = order.AppendUint16(tiff, e[1])
		tiff = append(tiff, 0, 0)
	}
	tiff = append(tiff, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, 0xFF, 0xE0, 0, 4, 0, 0) // some other segment before it
	out = append(out, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
	return append(append(out, seg...), jpg[2:]...)
}

// TestPrepareTurnsJPEG: a JPEG that says it is to be turned comes out
// turned, whether it was too big or not, with nothing left to say so.
func TestPrepareTurnsJPEG(t *testing.T) {
	green := color.RGBA{30, 180, 30, 255}
	white := color.RGBA{255, 255, 255, 255}
	// How it is to be seen: 128 wide, 64 high, red green / blue white.
	seen := func(x, y int) color.Color {
		switch {
		case x < 64 && y < 32:
			return red
		case y < 32:
			return green
		case x < 64:
			return blue
		}
		return white
	}
	for v := uint16(1); v <= 8; v++ {
		w, h := 128, 64
		if v >= 5 {
			w, h = h, w
		}
		stored := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range 64 {
			for x := range 128 {
				// The EXIF standard says it as what side of the picture seen
				// the first row and the first column of the file are.
				in := map[uint16][2]int{
					1: {x, y}, 2: {127 - x, y}, 3: {127 - x, 63 - y}, 4: {x, 63 - y},
					5: {y, x}, 6: {y, 127 - x}, 7: {63 - y, 127 - x}, 8: {63 - y, x},
				}[v]
				stored.Set(in[0], in[1], seen(x, y))
			}
		}
		order := binary.AppendByteOrder(binary.BigEndian)
		if v%2 == 0 {
			order = binary.LittleEndian
		}
		b := withOrientation(jpegOf(t, stored), order, v)
		for _, budget := range []Budget{High, {MaxSide: 64, MaxPatches: 100}} {
			p, err := Prepare(b, budget)
			if err != nil {
				t.Fatal(err)
			}
			m := decoded(t, p)
			if p.SourceWidth != 128 || p.SourceHeight != 64 || p.Width != min(budget.MaxSide, 128) {
				t.Errorf("%d: %dx%d from %dx%d", v, p.Width, p.Height, p.SourceWidth, p.SourceHeight)
			}
			for _, at := range [][2]int{{20, 10}, {100, 10}, {20, 50}, {100, 50}} {
				if x, y := at[0]*p.Width/128, at[1]*p.Height/64; !near(m, x, y, seen(at[0], at[1])) {
					t.Errorf("orientation %d, %d wide: at %v %v, want %v", v, p.Width, at, m.At(x, y), seen(at[0], at[1]))
				}
			}
			if o := orientation(p.Bytes); v != 1 && o != upright {
				t.Errorf("orientation %d: the picture is turned, and still says %d", v, o)
			}
		}
	}
	// EXIF that makes no sense turns nothing, and breaks nothing.
	jpg := jpegOf(t, plain(64, 32, red))
	whole := withOrientation(jpg, binary.BigEndian, 6)
	for n := range 60 {
		orientation(whole[:n])
	}
	for _, v := range []uint16{0, 9, 65535} {
		if o := orientation(withOrientation(jpg, binary.BigEndian, v)); o != upright {
			t.Errorf("orientation %d is taken for %d", v, o)
		}
	}
}

// pngHeader is a PNG that says it is w by h, 8-bit RGBA, and has no more
// than some bytes of pixels: what a decoder that trusts it would ask
// memory for.
func pngHeader(w, h uint32) []byte {
	chunk := func(kind string, data []byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		b = append(append(b, kind...), data...)
		return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
	}
	ihdr := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	return append(append([]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", ihdr)...), chunk("IDAT", []byte{0x78, 0x9c})...)
}

// TestPrepareRefuses: what is no picture, what is broken, and what is too
// big to open, each said for what it is.
func TestPrepareRefuses(t *testing.T) {
	whole := pngOf(t, plain(64, 64, red))
	for _, tt := range []struct {
		name string
		b    []byte
		want string
		big  bool
	}{
		{"text", []byte("hello, world\n"), "its content is not an image but text/plain", false},
		{"empty", nil, "its content is not an image but text/plain", false},
		{"SVG", []byte(`<?xml version="1.0"?><svg/>`), "its content is not an image but text/xml", false},
		{"PDF", []byte("%PDF-1.7\n"), "its content is not an image but application/pdf", false},
		{"WebP", []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), "its format is image/webp, which cannot be read here: convert it to PNG or JPEG first", false},
		{"cut off", whole[:len(whole)-20], "the image is broken: ", false},
		{"cut off in the header", whole[:20], "the image is broken: ", false},
		{"60000x60000", pngHeader(60000, 60000), "too large: 60000x60000 pixels take 13732 MiB of memory, more than 512", true},
		{"just over", pngHeader(11586, 11586), "too large: 11586x11586 pixels take 512 MiB", true},
		{"as big as can be", pngHeader(1<<31-1, 1<<31-1), "the image is broken: ", false},
	} {
		p, err := Prepare(tt.b, Original)
		if err == nil {
			t.Errorf("%s: prepared as %s, %dx%d", tt.name, p.MIME, p.Width, p.Height)
			continue
		}
		if !strings.HasPrefix(err.Error(), tt.want) || errors.Is(err, ErrTooLarge) != tt.big {
			t.Errorf("%s: %v (too large: %v); want %q", tt.name, err, errors.Is(err, ErrTooLarge), tt.want)
		}
	}
}

// TestDecodedBytes: what a picture will take is not guessed too low, by
// what the decoders of the standard library make of each kind.
func TestDecodedBytes(t *testing.T) {
	r := image.Rect(0, 0, 100, 100)
	pal := color.Palette{red, blue}
	for _, tt := range []struct {
		m    color.Model
		want uint64
		took int
	}{
		{pal, 1, len(image.NewPaletted(r, pal).Pix)},
		{color.GrayModel, 1, len(image.NewGray(r).Pix)},
		{color.Gray16Model, 2, len(image.NewGray16(r).Pix)},
		{color.RGBAModel, 4, len(image.NewRGBA(r).Pix)},
		{color.NRGBAModel, 4, len(image.NewNRGBA(r).Pix)},
		{color.CMYKModel, 4, len(image.NewCMYK(r).Pix)},
		{color.RGBA64Model, 8, len(image.NewRGBA64(r).Pix)},
		{color.NRGBA64Model, 8, len(image.NewNRGBA64(r).Pix)},
		{color.YCbCrModel, 3, 3 * len(image.NewYCbCr(r, image.YCbCrSubsampleRatio444).Y)},
	} {
		got := decodedBytes(image.Config{ColorModel: tt.m, Width: 100, Height: 100})
		if got != tt.want*10000 || got != uint64(tt.took) {
			t.Errorf("%T: %d bytes, want %d, and it takes %d", tt.m, got, tt.want*10000, tt.took)
		}
	}
	if got := decodedBytes(image.Config{ColorModel: color.NRGBAModel, Width: 11585, Height: 11585}); got > maxDecodedBytes {
		t.Errorf("11585x11585 is over: %d", got) // 11586x11586 is refused, above
	}
}

// TestPrepareOtherFormats: a format some other package registered with
// package image is read too, and goes as a PNG; WebP, which the API takes,
// as it is.
func TestPrepareOtherFormats(t *testing.T) {
	read := func(r io.Reader) (image.Image, error) {
		_, err := io.ReadAll(r)
		return plain(20, 10, red), err
	}
	config := func(io.Reader) (image.Config, error) {
		return image.Config{ColorModel: color.RGBAModel, Width: 20, Height: 10}, nil
	}
	image.RegisterFormat("lesson59", "LESSON59", read, config)
	image.RegisterFormat("webp", "RIFF????WEBPLESSON59", read, config)
	p, err := Prepare([]byte("LESSON59 …"), High)
	if err != nil {
		t.Fatal(err)
	}
	if m := decoded(t, p); p.MIME != "image/png" || !near(m, 5, 5, red) {
		t.Errorf("came out as %s, %v", p.MIME, m.At(5, 5))
	}
	webp := []byte("RIFF\x24\x00\x00\x00WEBPLESSON59 …")
	if p, err = Prepare(webp, High); err != nil || p.MIME != "image/webp" || !bytes.Equal(p.Bytes, webp) {
		t.Errorf("WebP came out as %+v, %v", p, err)
	}
	if p, err = Prepare(webp, Budget{MaxSide: 10, MaxPatches: 10}); err != nil || p.MIME != "image/png" || p.Width != 10 {
		t.Errorf("WebP too big came out as %+v, %v", p, err)
	}
}

// TestCache: the same file under the same budget is prepared once, the
// one used longest ago is the first to go, and what the cache holds is
// bounded, in number and in bytes.
func TestCache(t *testing.T) {
	b := pngOf(t, plain(300, 300, blue))
	small := Budget{MaxSide: 100, MaxPatches: 100}
	first, err := Prepare(b, small)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := Prepare(bytes.Clone(b), small); again != first {
		t.Error("the same file was prepared twice")
	}

	var c cache
	key := func(i int) cacheKey { return cacheKey{budget: Budget{MaxSide: i}} }
	for i := range cacheEntries {
		c.put(key(i), &Prepared{Bytes: []byte{1}})
	}
	c.get(key(0)) // used again: 1 is the oldest now
	c.put(key(99), &Prepared{Bytes: []byte{1}})
	if c.get(key(0)) == nil || c.get(key(1)) != nil || c.get(key(99)) == nil || len(c.kept) != cacheEntries {
		t.Errorf("after one more: 0 kept %v, 1 kept %v, %d in all", c.get(key(0)) != nil, c.get(key(1)) != nil, len(c.kept))
	}
	c.put(key(100), &Prepared{Bytes: make([]byte, cacheBytes-1)})
	if len(c.kept) != 2 || c.bytes != cacheBytes {
		t.Errorf("after a big one: %d kept, %d bytes; want it and one more", len(c.kept), c.bytes)
	}
	c.put(key(101), &Prepared{Bytes: make([]byte, cacheBytes+1)})
	if c.get(key(101)) != nil || len(c.kept) != 2 {
		t.Error("one bigger than the whole cache was kept, or threw the others out")
	}
}

package images

import (
	"bytes"
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

// TestLight: a PNG becomes a JPEG where that saves something and loses no
// transparency; every other file stays what it is.
func TestLight(t *testing.T) {
	noise := func(alpha uint8) *image.NRGBA { // a PNG of it is big, as one of a photograph is
		r := rand.New(rand.NewPCG(1, 2))
		m := image.NewNRGBA(image.Rect(0, 0, 64, 40))
		for i := range m.Pix {
			m.Pix[i] = uint8(100 + r.IntN(40))
			if i%4 == 3 {
				m.Pix[i] = 255
			}
		}
		m.SetNRGBA(3, 3, color.NRGBA{R: 100, G: 100, B: 100, A: alpha})
		return m
	}
	photo := pngOf(t, noise(255))
	light := Light(photo)
	p, err := Prepare(light, High)
	if err != nil || p.MIME != "image/jpeg" || p.Width != 64 || p.Height != 40 || len(light) >= len(photo) {
		t.Fatalf("%+v, %v: %d bytes of %d", p, err, len(light), len(photo))
	}
	for name, file := range map[string][]byte{
		"one pixel shines through": pngOf(t, noise(254)),
		"smaller as it is":         pngOf(t, plain(64, 40, color.White)),
		"a JPEG":                   jpegOf(t, noise(255)),
		"cut short":                photo[:len(photo)/2],
		"no picture":               []byte("GIF of a cat"),
		"nothing":                  nil,
	} {
		if !bytes.Equal(Light(file), file) {
			t.Errorf("%s: changed", name)
		}
	}
}

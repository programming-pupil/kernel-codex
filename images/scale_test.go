package images

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"
)

// slowScale is what scale does, written the way it is defined: for each
// pixel of the result, the weighted average of all the pixels of m.
func slowScale(m *image.RGBA, w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	rx, ry := float64(m.Rect.Dx())/float64(w), float64(m.Rect.Dy())/float64(h)
	weight := func(at, middle, reach float64) float64 { return max(1-math.Abs(at+0.5-middle)/reach, 0) }
	for y := range h {
		for x := range w {
			var sum [4]float64
			var total float64
			for sy := range m.Rect.Dy() {
				for sx := range m.Rect.Dx() {
					v := weight(float64(sx), (float64(x)+0.5)*rx, max(rx, 1)) * weight(float64(sy), (float64(y)+0.5)*ry, max(ry, 1))
					px := m.Pix[m.PixOffset(sx, sy):]
					for k := range sum {
						sum[k] += v * float64(px[k])
					}
					total += v
				}
			}
			for k := range sum {
				out.Pix[out.PixOffset(x, y)+k] = uint8(sum[k]/total + 0.5)
			}
		}
	}
	return out
}

// TestScale: scale gives what its definition gives, to one step of 255.
func TestScale(t *testing.T) {
	r := rand.New(rand.NewPCG(59, 59))
	for _, tt := range [][4]int{{64, 48, 20, 15}, {50, 50, 50, 17}, {33, 9, 7, 9}, {40, 30, 39, 29}, {90, 3, 1, 1}, {12, 12, 12, 12}} {
		m := image.NewRGBA(image.Rect(0, 0, tt[0], tt[1]))
		for i := range m.Pix {
			m.Pix[i] = uint8(r.Uint32())
		}
		for i := 3; i < len(m.Pix); i += 4 {
			m.Pix[i] = 255
		}
		got, want := scale(m, tt[2], tt[3]), slowScale(m, tt[2], tt[3])
		for i := range want.Pix {
			if d := int(got.Pix[i]) - int(want.Pix[i]); d > 1 || d < -1 {
				t.Fatalf("%v: byte %d is %d, want %d", tt, i, got.Pix[i], want.Pix[i])
			}
		}
	}
}

// TestScaleKeepsThinLines: a line one pixel wide in every eight is still
// there at a quarter of the size, fainter: taking one pixel in four would
// lose some of them.
func TestScaleKeepsThinLines(t *testing.T) {
	m := plain(160, 40, color.White)
	for x := 5; x < 160; x += 8 {
		for y := range 40 {
			m.Set(x, y, color.Black)
		}
	}
	out := scale(m, 40, 10)
	for x := 1; x < 39; x += 2 { // two pixels of the result for each line
		if a, b := out.RGBAAt(x, 5).R, out.RGBAAt(x+1, 5).R; min(a, b) > 235 {
			t.Errorf("the line near %d is gone: %d, %d", x*4, a, b)
		}
	}
}

// TestScaleClearPixels: what is clear adds no color to what is beside it,
// whatever color it has under it.
func TestScaleClearPixels(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 40, 10))
	for x := range 40 {
		for y := range 10 {
			if x < 21 {
				m.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
			} else {
				m.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0}) // clear, black under it
			}
		}
	}
	out := scale(m, 10, 3)
	c := color.NRGBAModel.Convert(out.At(5, 1)).(color.NRGBA)
	if c.A == 0 || c.A == 255 || c.R < 250 {
		t.Errorf("at the edge: %+v, want white, half clear", c)
	}
}

// TestScaleFromAnywhere: a picture whose corner is not at 0, 0, a part cut
// out of another.
func TestScaleFromAnywhere(t *testing.T) {
	m := plain(100, 100, red)
	part := m.SubImage(image.Rect(50, 50, 100, 90)).(*image.RGBA)
	for y := 50; y < 90; y++ {
		for x := 50; x < 100; x++ {
			m.Set(x, y, blue)
		}
	}
	out := scale(part, 10, 8)
	for _, at := range [][2]int{{0, 0}, {9, 7}, {5, 4}} {
		if !near(out, at[0], at[1], blue) {
			t.Errorf("at %v: %v, want blue", at, out.At(at[0], at[1]))
		}
	}
}

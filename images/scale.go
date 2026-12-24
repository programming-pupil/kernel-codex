package images

import (
	"image"
	"image/draw"
	"math"
)

// scale is m made w by h pixels. Each pixel of the result is the average
// of all those of m that fall under it, the ones near its middle counting
// most (a triangle, as wide as two pixels of the result). Taking one of
// them instead is quicker, and loses the thin lines: small text above all.
// Codex uses the same filter (FilterType::Triangle).
//
// It is done one direction after the other: each row of m is made w wide,
// and each row of the result is an average of those. Only the rows an
// average needs are kept: a picture is not converted whole, which would
// take its size in memory once more.
func scale(m image.Image, w, h int) *image.RGBA {
	from := m.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	columns, rows := triangle(from.Dx(), w), triangle(from.Dy(), h)

	line := image.NewRGBA(image.Rect(0, 0, from.Dx(), 1))
	narrowed := map[int][]float32{} // row of m → that row, w wide
	narrow := func(y int) []float32 {
		if row, ok := narrowed[y]; ok {
			return row
		}
		// RGBA, the colors multiplied by alpha: a clear pixel, whatever
		// color it has, then adds none of it to its neighbors.
		draw.Draw(line, line.Rect, m, image.Pt(from.Min.X, from.Min.Y+y), draw.Src)
		row := make([]float32, 4*w)
		for x, c := range columns {
			var sum [4]float32
			for i, share := range c.shares {
				px := line.Pix[4*(c.first+i):][:4]
				for k := range sum {
					sum[k] += share * float32(px[k])
				}
			}
			copy(row[4*x:], sum[:])
		}
		narrowed[y] = row
		return row
	}

	sum := make([]float32, 4*w)
	for y, r := range rows {
		clear(sum)
		for i, share := range r.shares {
			for x, v := range narrow(r.first + i) {
				sum[x] += share * v
			}
		}
		for x, v := range sum {
			out.Pix[out.PixOffset(0, y)+x] = uint8(min(max(v+0.5, 0), 255))
		}
		if y+1 < h { // the next average starts further on
			for done := r.first; done < rows[y+1].first; done++ {
				delete(narrowed, done)
			}
		}
	}
	return out
}

// share is what one pixel of the result is made of, along one direction:
// the pixels from first on, each with its part of the sum. The parts add
// up to 1.
type share struct {
	first  int
	shares []float32
}

func triangle(from, to int) []share {
	out := make([]share, to)
	ratio := float64(from) / float64(to)
	reach := max(ratio, 1)
	for i := range out {
		middle := (float64(i) + 0.5) * ratio
		first := max(int(math.Floor(middle-reach)), 0)
		last := min(int(math.Ceil(middle+reach)), from)
		s := share{first: first, shares: make([]float32, last-first)}
		var total float64
		for j := range s.shares {
			far := math.Abs(float64(first+j)+0.5-middle) / reach
			v := max(1-far, 0)
			s.shares[j] = float32(v)
			total += v
		}
		for j := range s.shares {
			s.shares[j] /= float32(total)
		}
		out[i] = s
	}
	return out
}

package images

import "math"

// PatchSize is the side of a patch, in pixels. A model reads a picture as
// patches of 32 by 32, the last ones of a row and of a column cut short,
// and is billed by them.
const PatchSize = 32

// Budget is how big a picture may be: its longest side, in pixels, and how
// many patches cover it. The zero Budget is for a model that takes none.
type Budget struct{ MaxSide, MaxPatches int }

// Codex's budgets (PromptImageMode in utils/image/src/lib.rs), after the
// two levels of detail the API has: High is what most models make of a
// picture sent with detail "high", Original what gpt-5.5 makes of one sent
// with "original". The models after it take more, up to 30,000 patches; at
// 1.2 tokens each, that is more than one picture should cost.
var (
	High     = Budget{MaxSide: 2048, MaxPatches: 2_500}
	Original = Budget{MaxSide: 6000, MaxPatches: 10_000}
)

// Patches is how many patches cover a picture of w by h pixels.
func Patches(w, h int) int {
	up := func(n int) int { return (n + PatchSize - 1) / PatchSize }
	return up(w) * up(h)
}

// Tokens is how many input tokens a picture of w by h pixels takes: 1.2 for
// a patch. OpenAI's guide says so of most of its models that count in
// patches, and gpt-6-luna was seen to count so. It is for estimates: the
// server's count is the one billed, and is sometimes one more.
func Tokens(w, h int) int64 { return (int64(Patches(w, h))*6 + 4) / 5 }

func (b Budget) fits(w, h int) bool {
	return w <= b.MaxSide && h <= b.MaxSide && Patches(w, h) <= b.MaxPatches
}

// Fit is the size to make a picture of w by h pixels so that it is within
// b: its own if it is already, for it is never made bigger. It keeps the
// proportions, to a pixel.
//
// First the longest side is brought down to MaxSide, then the area to
// MaxPatches: the scale by which the area would be right, then a bit less,
// so that the side which falls just past a whole number of patches does
// not pay for one more row of them. This is the server's own arithmetic
// (OpenAI's guide, Calculating costs), and Codex's
// (prompt_image_output_dimensions_for_limits): done here, it leaves the
// server nothing to do.
func (b Budget) Fit(w, h int) (int, int) {
	w, h = max(w, 1), max(h, 1)
	if b.fits(w, h) {
		return w, h
	}
	s := min(float64(b.MaxSide)/float64(max(w, h)), 1)
	w = max(int(math.Round(float64(w)*s)), 1)
	h = max(int(math.Round(float64(h)*s)), 1)
	if b.fits(w, h) {
		return w, h
	}
	fw, fh := float64(w), float64(h)
	s = math.Sqrt(PatchSize * PatchSize * float64(b.MaxPatches) / fw / fh)
	across, down := fw*s/PatchSize, fh*s/PatchSize // in patches
	s *= min(math.Floor(across)/across, math.Floor(down)/down)
	return max(int(fw*s), 1), max(int(fh*s), 1)
}

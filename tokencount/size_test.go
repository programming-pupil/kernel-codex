package tokencount

import "testing"

// TestSize: what is left never goes under nothing, and the percents are
// rounded down: 1% is still some, 0% may be.
func TestSize(t *testing.T) {
	for _, tt := range []struct {
		n       Size
		left    int64
		percent int
	}{
		{Size{Counted: 1_000, Estimated: 292, Window: 258_400}, 257_108, 99},
		{Size{Estimated: 0, Window: 258_400}, 258_400, 100},
		{Size{Counted: 255_000, Estimated: 1_000, Window: 258_400}, 2_400, 0},
		{Size{Counted: 258_400, Estimated: 90, Window: 258_400}, 0, 0},
		{Size{Counted: 1_000}, 0, 0}, // no window known
	} {
		if tt.n.Left() != tt.left || tt.n.PercentLeft() != tt.percent {
			t.Errorf("%+v: %d left, %d%%, want %d, %d%%", tt.n, tt.n.Left(), tt.n.PercentLeft(), tt.left, tt.percent)
		}
	}
}

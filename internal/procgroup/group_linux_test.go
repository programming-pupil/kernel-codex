package procgroup

import "testing"

func TestGroupOf(t *testing.T) {
	for stat, want := range map[string]int{
		"12 (sh) S 1 10 10 0 -1":           10,
		"12 (a) Z 1 99 (x) S 1 10 10 0 -1": 10, // that is its name
		"12 (sh) Z 1 10 10 0 -1":           -1,
		"12 (sh) X 1 10 10 0 -1":           -1,
		"12 (sh":                           -1,
		"":                                 -1,
	} {
		got, runs := groupOf(stat)
		if !runs {
			got = -1
		}
		if got != want {
			t.Errorf("%q: %d, want %d", stat, got, want)
		}
	}
}

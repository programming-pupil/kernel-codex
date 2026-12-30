package excerpt

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/models"
)

func TestMiddleKeepsBothEnds(t *testing.T) {
	s := "token one token two token three token four token five" // 53 bytes
	got := Middle(s, InTokens(4))                                // 16 bytes
	if want := "token on…10 tokens truncated…ken five"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if Middle(s, InTokens(14)) != s {
		t.Error("cut what fits")
	}
}

func TestMiddleCutsBetweenRunes(t *testing.T) {
	s := strings.Repeat("中", 10)  // 30 bytes
	got := Middle(s, InTokens(2)) // 8 bytes: 4 floors to 3, 30-4 ceils to 27
	if want := "中…6 tokens truncated…中"; got != want {
		t.Errorf("tokens: got %q, want %q", got, want)
	}
	got = Middle(s, Limit{Mode: models.Bytes, Limit: 8})
	if want := "中…8 chars truncated…中"; got != want {
		t.Errorf("bytes: got %q, want %q", got, want)
	}
}

func TestLeast(t *testing.T) {
	tokens := models.TruncationPolicy{Mode: models.Tokens, Limit: 10_000}
	bytes := models.TruncationPolicy{Mode: models.Bytes, Limit: 10_000}
	for _, c := range []struct {
		max   int
		model models.TruncationPolicy
		want  Limit
	}{
		{4, tokens, InTokens(4)},
		{Default, tokens, InTokens(10_000)},
		{50_000, tokens, InTokens(10_000)}, // asked for more than the policy: capped
		{1_000, bytes, InTokens(1_000)},    // 4000 bytes < 10000
		{10_000, bytes, bytes},
		{50_000, models.TruncationPolicy{}, InTokens(50_000)}, // no policy: no cap
	} {
		if got := Least(c.max, c.model); got != c.want {
			t.Errorf("Least(%d, %v) = %v, want %v", c.max, c.model, got, c.want)
		}
	}
}

func TestLines(t *testing.T) {
	for s, want := range map[string]int{"": 0, "a": 1, "a\n": 1, "a\nb": 2, "\n\n": 2} {
		if got := Lines(s); got != want {
			t.Errorf("Lines(%q) = %d, want %d", s, got, want)
		}
	}
}

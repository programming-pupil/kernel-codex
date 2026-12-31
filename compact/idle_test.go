package compact_test

import (
	"math"
	"testing"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/promptcache"
)

// TestBet: what it costs is read from the cache, what it saves is written to it; and against it
// stands what can be had for nothing.
func TestBet(t *testing.T) {
	luna, sol := promptcache.RatesOf("gpt-6-luna", ""), promptcache.RatesOf("gpt-6.2-sol", "")
	for _, tt := range []struct {
		name   string
		b      compact.Bet
		chance float64
		worth  bool
	}{
		// a conversation of 250,000 tokens
		{"nothing to shorten", compact.Bet{Kept: 250_000, New: 300, Without: 250_000, With: 20_000, Rates: luna}, 0.114, true},
		{"outputs to shorten", compact.Bet{Kept: 250_000, New: 300, Without: 105_000, With: 20_000, Rates: luna}, 0.309, true},
		{"mostly outputs", compact.Bet{Kept: 250_000, New: 300, Without: 60_000, With: 20_000, Rates: luna}, 0.658, false},
		{"a dearer model, which reads for less", compact.Bet{Kept: 250_000, New: 300, Without: 105_000, With: 20_000, Rates: sol}, 0.192, true},
		// and shorter ones
		{"50,000", compact.Bet{Kept: 50_000, New: 300, Without: 27_000, With: 14_600, Rates: luna}, 0.831, false},
		{"50,000, dear", compact.Bet{Kept: 50_000, New: 300, Without: 27_000, With: 14_600, Rates: sol}, 0.669, false},
		{"it is short already", compact.Bet{Kept: 20_000, New: 300, Without: 13_000, With: 14_000, Rates: luna}, 2, false},
		{"for twelve hours", compact.Bet{Kept: 250_000, New: 300, Without: 105_000, With: 20_000, Rates: promptcache.RatesOf("gpt-6-luna", promptcache.TTL12h)}, 0.156, true},
	} {
		if got := tt.b.Chance(); math.Abs(got-tt.chance) > 0.001 || tt.b.Worth() != tt.worth {
			t.Errorf("%s: pays from %.3f on, worth it: %v; want %.3f, %v", tt.name, got, tt.b.Worth(), tt.chance, tt.worth)
		}
	}
}

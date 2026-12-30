package compact_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestLine: where the line is, for a window of 100,000 of which 95,000 are for the
// input. Lesson 96.
func TestLine(t *testing.T) {
	const never = 1 << 40
	for _, tc := range []struct {
		name  string
		when  compact.When
		limit int64 // model_auto_compact_token_limit
		first int64
		want  int64 // the first total that is over it
		after int64 // and at a turn's end
	}{
		{"as it comes: 90% of the window", compact.When{}, 0, 9_000, 90_000, never},
		{"the user's own", compact.When{}, 40_000, 9_000, 40_000, never},
		{"which 90% holds", compact.When{}, 99_000, 9_000, 90_000, never},
		{"off", compact.When{Off: true, AfterTurn: 10}, 40_000, 9_000, never, never},
		{"what came since", compact.When{Counts: compact.Since}, 40_000, 9_000, 49_000, never},
		{"what came since, and the window", compact.When{Counts: compact.Since}, 99_000, 9_000, 95_000, never},
		{"what came since, past 90%", compact.When{Counts: compact.Since}, 93_000, 1_000, 94_000, never},
		{"what came since, by itself", compact.When{Counts: compact.Since}, 0, 2_000, 92_000, never},
		{"nothing came since", compact.When{Counts: compact.Since}, 40_000, 0, 95_000, never},
		{"after a turn", compact.When{AfterTurn: 50}, 0, 9_000, 90_000, 47_500},
		{"after a turn, the line all the same", compact.When{AfterTurn: 99}, 0, 9_000, 90_000, 90_000},
	} {
		l := tc.when.Line(models.Info{ContextWindow: 100_000, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: tc.limit})
		for what, c := range map[string]struct {
			passed func(total, first int64) (counted, at int64)
			want   int64
		}{"": {l.Passed, tc.want}, " (a turn's end)": {l.PassedAfterTurn, tc.after}} {
			if counted, at := c.passed(c.want-1, tc.first); counted != 0 || at != 0 {
				t.Errorf("%s%s: %d is over the line at %d", tc.name, what, c.want-1, at)
			}
			if c.want == never {
				continue
			}
			if counted, at := c.passed(c.want, tc.first); at == 0 || counted != at || at != c.want && at != c.want-tc.first {
				t.Errorf("%s%s: at %d, %d counted, the line at %d", tc.name, what, c.want, counted, at)
			}
		}
	}
}

// TestWhenCheck: what cannot be is said to be wrong before a session starts with it.
func TestWhenCheck(t *testing.T) {
	for w, ok := range map[compact.When]bool{{}: true, {Counts: compact.Since, AfterTurn: 100}: true, {Counts: "body"}: false, {AfterTurn: 101}: false, {AfterTurn: -1}: false} {
		if err := w.Check(); (err == nil) != ok {
			t.Errorf("%+v: %v", w, err)
		}
	}
}

// TestLineNoWindow: of a model nobody knows the window of there is no line, but the
// one the user draws.
func TestLineNoWindow(t *testing.T) {
	w := compact.When{AfterTurn: 50}
	at := func(_, at int64) int64 { return at }
	if l := w.Line(models.Info{}); at(l.Passed(1<<40, 1)) != 0 || at(l.PassedAfterTurn(1<<40, 1)) != 0 {
		t.Errorf("a line at %+v", l)
	}
	if l := w.Line(models.Info{AutoCompactTokenLimit: 500}); at(l.Passed(499, 1)) != 0 || at(l.Passed(500, 1)) != 500 || at(l.PassedAfterTurn(500, 1)) != 500 {
		t.Errorf("no line at 500: %+v", l)
	}
}

// TestLineAbove: a line under what stays in any case counts what comes after that.
// One that counts so already, or is over it, is what it was.
func TestLineAbove(t *testing.T) {
	all, since := compact.Line{At: 40_000, Counts: compact.Everything, Window: 95_000}, compact.Line{At: 40_000, Counts: compact.Since, Window: 95_000}
	for _, tc := range []struct {
		l     compact.Line
		least int64
		want  compact.Line
	}{{all, 39_999, all}, {all, 40_000, since}, {since, 90_000, since}, {compact.Line{}, 90_000, compact.Line{}}} {
		if got := tc.l.Above(tc.least); got != tc.want {
			t.Errorf("%+v above %d: %+v", tc.l, tc.least, got)
		}
	}
}

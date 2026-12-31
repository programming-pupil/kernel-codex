package compact_test

import (
	"testing"
	"time"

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
	for w, ok := range map[compact.When]bool{{}: true, {Counts: compact.Since, AfterTurn: 100}: true, {Counts: "body"}: false, {AfterTurn: 101}: false, {AfterTurn: -1}: false,
		{Ahead: 1}: true, {Ahead: 89}: true, {Ahead: 90}: false, {Ahead: -1}: false,
		{Idle: time.Second, IdleFrom: 1}: true, {Idle: 29 * time.Minute}: true, {Idle: 30 * time.Minute}: false, {Idle: -1}: false, {IdleFrom: -1}: false} { // Lesson 105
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

// TestLineAhead: where a summary is begun, for a window of 100,000: at so many percent of it,
// and always some way before the line, wherever the user has that. Lesson 104.
func TestLineAhead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		when  compact.When
		limit int64 // model_auto_compact_token_limit
		want  int64 // the first total that is near it, of a conversation that began with 9,000
	}{
		{"not said", compact.When{}, 0, 0},
		{"80%, and the line at 90%", compact.When{Ahead: 80}, 0, 80_000},
		{"65%, Codex's", compact.When{Ahead: 65}, 0, 65_000},
		{"89%, which is too near", compact.When{Ahead: 89}, 0, 80_000},
		{"the line further down", compact.When{Ahead: 80}, 45_000, 40_000},
		{"both of the user's", compact.When{Ahead: 30}, 45_000, 30_000},
		{"no line, none before it", compact.When{Ahead: 80, Off: true}, 0, 0},
		{"what came since", compact.When{Ahead: 80, Counts: compact.Since}, 45_000, 49_000},
	} {
		l := tc.when.Line(models.Info{ContextWindow: 100_000, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: tc.limit})
		if tc.want == 0 {
			if l.Nears(1<<40, 9_000) {
				t.Errorf("%s: near %+v", tc.name, l)
			}
			continue
		}
		if l.Nears(tc.want-1, 9_000) || !l.Nears(tc.want, 9_000) {
			t.Errorf("%s: %d is not the first near %+v", tc.name, tc.want, l)
		}
		if _, over := l.Passed(tc.want, 9_000); over != 0 {
			t.Errorf("%s: over the line of %+v by then", tc.name, l)
		}
	}
	l := compact.When{Ahead: 80, Counts: compact.Since}.Line(models.Info{ContextWindow: 100_000, AutoCompactTokenLimit: 45_000})
	if l.Nears(90_000, 0) {
		t.Error("near, and nobody knows yet what the first request came to")
	}
	if l := (compact.When{Ahead: 80}).Line(models.Info{}); l.Ahead != 0 {
		t.Errorf("of a model nobody knows the window of: %+v", l)
	}
}

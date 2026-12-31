package compact_test

import (
	"math/rand/v2"
	"testing"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/models"
)

func TestLeft(t *testing.T) {
	big := compact.Line{At: 244_800, Counts: compact.Everything, Window: 258_400}
	since := compact.Line{At: 50_000, Counts: compact.Since, Window: 258_400}
	for name, tt := range map[string]struct {
		line         compact.Line
		total, first int64
		left         int64
		known        bool
	}{
		"to the line":                    {big, 200_000, 9_000, 44_800, true},
		"over the line":                  {big, 250_000, 9_000, 0, true},
		"since the first request":        {since, 60_000, 20_000, 10_000, true},
		"before the first reply":         {since, 60_000, 0, 50_000, true},
		"the window comes first":         {since, 250_000, 240_000, 8_400, true},
		"no line, so the window":         {compact.Line{Window: 30_400}, 30_000, 0, 400, true},
		"no window, so the line":         {compact.Line{At: 8_000}, 1_000, 0, 7_000, true},
		"neither: nobody knows, not all": {compact.Line{}, 1_000, 0, 0, false},
	} {
		if left, known := tt.line.Left(tt.total, tt.first); left != tt.left || known != tt.known {
			t.Errorf("%s: %d, %v, want %d, %v", name, left, known, tt.left, tt.known)
		}
	}
}

// TestNoneLeftIsPassed: there are two ways to ask whether it is time to make a conversation
// short, and they never disagree.
func TestNoneLeftIsPassed(t *testing.T) {
	r := rand.New(rand.NewPCG(106, 1))
	some := func(n int64) int64 { return r.Int64N(4) * r.Int64N(n) / 3 }
	for range 20_000 {
		l := compact.Line{At: some(3_000), Window: some(3_000), Counts: compact.Everything}
		if r.IntN(2) == 0 {
			l.Counts = compact.Since
		}
		total, first := some(4_000), some(2_000)
		left, known := l.Left(total, first)
		_, at := l.Passed(total, first)
		if known != (l.At > 0 || l.Window > 0) || known && (left == 0) != (at > 0) || left < 0 {
			t.Fatalf("%+v, %d tokens, the first request %d: %d left (known: %v), and it is over at %d", l, total, first, left, known, at)
		}
		if more, _ := l.Left(total+1, first); known && more > left {
			t.Fatalf("%+v: %d left of %d tokens, and %d of one more", l, left, total, more)
		}
	}
}

// TestLeftToRemind: what the user says goes; what the entry says, or everybody's number, no
// further than an eighth of what there is.
func TestLeftToRemind(t *testing.T) {
	entry := models.Info{ModelMessages: models.ModelMessages{TokenBudget: models.TokenBudgetMessages{ReminderThresholdTokens: 4_000}}}
	big, small, ends := compact.Line{At: 244_800, Window: 258_400}, compact.Line{At: 18_000, Window: 19_000}, compact.Line{Window: 258_400}
	for name, tt := range map[string]struct {
		w    compact.When
		m    models.Info
		l    compact.Line
		want int64
	}{
		"nobody says":           {compact.When{}, models.Info{}, big, 6_144},
		"with no line":          {compact.When{}, models.Info{}, ends, 6_144},
		"the entry says":        {compact.When{}, entry, big, 4_000},
		"a small window":        {compact.When{}, models.Info{}, small, 2_250},
		"and the entry's":       {compact.When{}, entry, small, 2_250},
		"the user says, and so": {compact.When{Remind: 9_000}, entry, small, 9_000},
	} {
		if got := tt.w.LeftToRemind(tt.m, tt.l); got != tt.want {
			t.Errorf("%s: %d, want %d", name, got, tt.want)
		}
	}
	if err := (compact.When{Remind: -1}).Check(); err == nil {
		t.Error("told with fewer than none left")
	}
}

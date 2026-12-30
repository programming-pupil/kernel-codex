package quota

import (
	"slices"
	"testing"
	"time"
)

// TestRemind: a window that fills up, starts over, and fills up again. Codex's
// levels, once each, for every window anew.
func TestRemind(t *testing.T) {
	end := noon.Add(5 * time.Hour)
	for _, c := range []struct {
		name string
		used []float64 // one a minute; a number below the one before begins a new window, unless back
		back bool
		want []float64
	}{
		{"each level once", []float64{10, 49.9, 50, 60, 74, 75, 80, 90, 94.9, 95, 97, 99}, false, []float64{50, 75, 90, 95}},
		{"several at once: one word", []float64{10, 92, 93}, false, []float64{92}},
		{"at once to the end", []float64{10, 100, 100}, false, []float64{100}},
		{"again after it starts over", []float64{76, 91, 96, 3, 40, 78, 91}, false, []float64{76, 91, 96, 78, 91}},
		{"over at once again", []float64{96, 96.5, 95.5}, false, []float64{96, 95.5}},
		{"rounding is no news", []float64{75, 74.6, 75, 74, 76}, true, []float64{75}},
		{"some was bought back", []float64{96, 30, 52, 74, 76}, true, []float64{96, 52, 76}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, resets, was, got := &Board{}, end, 0.0, []float64(nil)
			for i, used := range c.used {
				now := noon.Add(time.Duration(i) * time.Minute)
				if used < was && !c.back {
					resets = resets.Add(5 * time.Hour)
				}
				was = used
				for _, n := range b.Take(Group{ID: "codex", Primary: &Window{Used: used, Minutes: 300, Resets: resets, Span: Span{now, now}}}, now) {
					got = append(got, n.Window.Used)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("told at %v, want at %v", got, c.want)
			}
		})
	}
}

// TestRemindEachWindow: the two windows have their levels each, and half of a
// week is not worth a word.
func TestRemindEachWindow(t *testing.T) {
	b := &Board{}
	take := func(five, week float64, c *Credits) (said []string) {
		now := noon.Add(time.Second)
		for _, n := range b.Take(Group{ID: "codex", Primary: &Window{Used: five, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(0, 1)},
			Secondary: &Window{Used: week, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(0, 1)}, Credits: c}, now) {
			said = append(said, n.Say(now))
		}
		return said
	}
	five, week := "5h limit: 48% left; resets at 13:00, in 59 minutes", "weekly limit: 9% left; resets at 20:00 on 13 Mar, in 3 days"
	if got := take(52, 60, nil); !slices.Equal(got, []string{five}) {
		t.Errorf("52 and 60: %q", got)
	}
	if got := take(55, 91, nil); !slices.Equal(got, []string{week}) {
		t.Errorf("55 and 91: %q", got)
	}
	// With credits the work goes on: nothing to say. Without them again, there is.
	if got := take(91, 96, &Credits{Has: true, Span: at(0, 1)}); got != nil {
		t.Errorf("with credits: %q", got)
	}
	if got := take(91, 96, &Credits{Span: at(0, 1)}); len(got) != 2 {
		t.Errorf("without them: %q", got)
	}
}

// TestRemindOfTheNew: an end that wanders by a few seconds is not a new
// window; a number of the window that is just over is no news of anything.
func TestRemindOfTheNew(t *testing.T) {
	b := &Board{}
	take := func(used float64, resets, now time.Time) int {
		return len(b.Take(Group{ID: "codex", Primary: &Window{Used: used, Minutes: 300, Resets: resets, Span: Span{now, now}}}, now))
	}
	end := noon.Add(time.Hour)
	for i, c := range []struct {
		used         float64
		resets, when time.Time
		want         int
	}{
		{91, end, noon, 1},
		{92, end.Add(3 * time.Second), noon.Add(time.Minute), 0},
		{99, end, end.Add(time.Second), 0}, // the window it is of is over
		{51, end.Add(5 * time.Hour), end.Add(time.Minute), 1},
	} {
		if got := take(c.used, c.resets, c.when); got != c.want {
			t.Errorf("%d: told %d times, want %d", i, got, c.want)
		}
	}
}

// TestRemindWithoutAnEnd: a server that never says when the window resets.
func TestRemindWithoutAnEnd(t *testing.T) {
	b := &Board{}
	var got []float64
	for i, used := range []float64{91, 92, 4, 60, 91} {
		now := noon.Add(time.Duration(i) * time.Minute)
		for _, n := range b.Take(Group{ID: "codex", Primary: &Window{Used: used, Minutes: 300, Span: Span{now, now}}}, now) {
			got = append(got, n.Window.Used)
		}
	}
	if want := []float64{91, 60, 91}; !slices.Equal(got, want) {
		t.Errorf("told at %v, want at %v", got, want)
	}
}

// TestNoticeReadLate: a notice nobody read for an hour is not read out.
func TestNoticeReadLate(t *testing.T) {
	n := Notice{Label: "5h limit", Window: Window{Used: 91, Minutes: 300, Resets: noon.Add(4 * time.Hour), Span: then}}
	if n.Say(noon) == "" || n.Say(noon.Add(time.Hour)) != "" {
		t.Errorf("%q, and an hour later %q", n.Say(noon), n.Say(noon.Add(time.Hour)))
	}
}

// TestTakeCopies: what a caller put on the board is still the caller's.
func TestTakeCopies(t *testing.T) {
	w := &Window{Used: 91, Minutes: 300, Span: then}
	(&Board{}).Take(Group{ID: "codex", Primary: w}, noon)
	if w.Told != 0 {
		t.Error("the board wrote in it")
	}
}

// TestRemindLeavesReaders: what somebody got from the board stays as it was,
// though the user is told of that very window later: its credits ran out.
func TestRemindLeavesReaders(t *testing.T) {
	b := &Board{}
	b.Take(Group{ID: "codex", Primary: &Window{Used: 91, Minutes: 300, Span: then}, Credits: &Credits{Has: true, Span: then}}, noon)
	read := slices.Clone(b.Groups)
	if n := len(b.Take(Group{ID: "codex", Credits: &Credits{Span: at(0, 1)}}, noon.Add(time.Second))); n != 1 {
		t.Fatalf("told %d times", n)
	}
	if read[0].Primary.Told != 0 || b.Groups[0].Primary.Told != 90 {
		t.Errorf("the reader has %d, the board %d", read[0].Primary.Told, b.Groups[0].Primary.Told)
	}
}

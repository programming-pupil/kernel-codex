package quota

import (
	"strconv"
	"testing"
	"time"
)

// at is a Span that begins and ends so many seconds after noon.
func at(asked, got int) Span {
	return Span{Asked: noon.Add(time.Duration(asked) * time.Second), Got: noon.Add(time.Duration(got) * time.Second)}
}

func board(gs ...Group) *Board {
	b := &Board{}
	for _, g := range gs {
		b.Take(g, g.Heard())
	}
	return b
}

// TestSilenceKeeps: what a reply does not speak of stays as it was, each with
// the time it was said.
func TestSilenceKeeps(t *testing.T) {
	five := &Window{Used: 72, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(0, 1)}
	week := &Window{Used: 31, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(0, 1)}
	credits := &Credits{Has: true, Balance: "12.50", Span: at(0, 1)}
	b := board(Group{ID: "codex", Name: "Codex", Plan: "plus", Primary: five, Secondary: week, Credits: credits},
		Group{ID: "codex", Secondary: &Window{Used: 32, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(60, 61)}})
	same(t, b.Groups, []Group{{ID: "codex", Name: "Codex", Plan: "plus", Primary: five, Credits: credits,
		Secondary: &Window{Used: 32, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(60, 61)}}})

	// Its hour over, a window nobody speaks of any more is gone: the plan may
	// not have it now.
	b.Take(Group{ID: "codex", Secondary: week}, noon.Add(2*time.Hour))
	if b.Groups[0].Primary != nil {
		t.Errorf("the 5h window is over, and there still: %s", asJSON(b.Groups[0].Primary))
	}
}

// TestGapsAreFilled: a window said without its length or its end has those it
// was said with before, as long as they can be the same.
func TestGapsAreFilled(t *testing.T) {
	whole := Window{Used: 42, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(0, 1)}
	b := board(Group{ID: "codex", Primary: &whole}, Group{ID: "codex", Primary: &Window{Used: 43, Span: at(5, 6)}})
	same(t, b.Groups[0].Primary, &Window{Used: 43, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(5, 6)})
	b.Take(Group{ID: "codex", Primary: &Window{Used: 2, Span: at(8, 9)}}, noon.Add(9*time.Second))
	same(t, b.Groups[0].Primary, &Window{Used: 2, Minutes: 300, Span: at(8, 9)}) // less than before: another window, with an end not said
}

// TestGroupsApart: what is said of one group is not said of another, nor of
// one model's rates of another's.
func TestGroupsApart(t *testing.T) {
	b := board(Group{ID: "codex", Primary: &Window{Used: 72, Span: at(0, 1)}}, Group{ID: "codex_other", Primary: &Window{Used: 0, Minutes: 300, Span: at(2, 3)}},
		Group{Model: "a", Tokens: &Rate{Limit: 10, Left: 1, Span: at(4, 5)}}, Group{Model: "b", Tokens: &Rate{Limit: 20, Left: 2, Span: at(6, 7)}})
	if len(b.Groups) != 4 || b.Groups[0].Primary.Used != 72 || b.Groups[2].Tokens.Left != 1 {
		t.Error(asJSON(b))
	}
}

// TestWhichIsLater: two words on one window, in either order.
func TestWhichIsLater(t *testing.T) {
	end, next := noon.Add(time.Hour), noon.Add(6*time.Hour)
	win := func(used float64, resets time.Time, s Span) *Window {
		return &Window{Used: used, Minutes: 300, Resets: resets, Span: s}
	}
	for _, c := range []struct {
		name          string
		first, second *Window // the second is the later
	}{
		{"asked after the other came: more used", win(40, end, at(0, 1)), win(41, end, at(1, 2))},
		{"asked after the other came: less used, somebody bought it back", win(90, end, at(0, 1)), win(5, end, at(1, 2))},
		{"asked after the other came: the end moved back by days", win(99, next, at(0, 1)), win(27, end, at(1, 2))},
		{"at the same time, asked first and came last", win(40, end, at(0, 9)), win(41, end, at(1, 2))},
		{"at the same time, asked last and came first", win(41, end, at(1, 2)), win(43, end, at(0, 9))},
		{"at the same time, across the reset", win(95, end, at(0, 9)), win(1, next, at(1, 2))},
		{"at the same time, across the reset, the new one asked first", win(95, end, at(1, 2)), win(1, next, at(0, 9))},
		{"at the same time, and it started over an hour before its end", win(95, end, at(0, 9)), win(1, end.Add(4*time.Hour), at(1, 2))},
		{"at the same time, and it started over just after it began", win(9, end, at(0, 9)), win(1, end.Add(20*time.Minute), at(1, 2))},
		{"at the same time, the end a few seconds off", win(40, end.Add(3*time.Second), at(0, 9)), win(42, end, at(1, 2))},
	} {
		for _, order := range [][2]*Window{{c.first, c.second}, {c.second, c.first}} {
			b := &Board{}
			for _, w := range order {
				b.Take(Group{ID: "codex", Primary: w}, noon.Add(10*time.Second))
			}
			if got := b.Groups[0].Primary; got.Used != c.second.Used {
				t.Errorf("%s: %v%% stays, want %v%%", c.name, got.Used, c.second.Used)
			}
		}
	}
}

// TestAnotherWindow: where there was a window of five hours there is one of a
// week now, and the week next to it is no window of its own any more.
func TestAnotherWindow(t *testing.T) {
	b := board(Group{ID: "codex", Primary: &Window{Used: 72, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(0, 1)}, Secondary: &Window{Used: 31, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(0, 1)}},
		Group{ID: "codex", Primary: &Window{Used: 8, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(5, 6)}})
	same(t, b.Groups, []Group{{ID: "codex", Primary: &Window{Used: 8, Minutes: 10080, Resets: noon.Add(80 * time.Hour), Span: at(5, 6)}}})
	b.Take(Group{ID: "codex", Primary: &Window{Used: 72, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(3, 4)}}, noon.Add(7*time.Second))
	if b.Groups[0].Primary.Minutes != 10080 {
		t.Error("an older word on the window that was there before took its place")
	}
}

// TestClockPutBack: what was written down while the clock was an hour fast
// does not keep out all that is said in the hour after it is put right.
func TestClockPutBack(t *testing.T) {
	fast := at(3600, 3601)
	b := &Board{Groups: []Group{{ID: "codex", Primary: &Window{Used: 72, Span: fast}, Credits: &Credits{Has: true, Span: fast}, Requests: &Rate{Limit: 5, Span: fast}}}}
	b.Take(Group{ID: "codex", Primary: &Window{Used: 73, Span: at(0, 1)}, Credits: &Credits{Span: at(0, 1)}, Requests: &Rate{Limit: 6, Span: at(0, 1)}}, noon.Add(time.Second))
	if g := b.Groups[0]; g.Primary.Used != 73 || g.Credits.Has || g.Requests.Limit != 6 {
		t.Error(asJSON(g))
	}
}

// TestLatest: of a balance, and of a rate, the one said last stays.
func TestLatest(t *testing.T) {
	g := func(left int64, s Span) Group {
		return Group{Model: "m", Tokens: &Rate{Limit: 100, Left: left, Span: s}, Credits: &Credits{Balance: strconv.FormatInt(left, 10), Span: s}}
	}
	for _, c := range []struct{ a, b Group }{{g(50, at(0, 1)), g(90, at(2, 3))}, {g(50, at(1, 2)), g(90, at(0, 3))}} {
		for _, order := range [][]Group{{c.a, c.b}, {c.b, c.a}} {
			b := &Board{}
			for _, g := range order {
				b.Take(g, noon.Add(5*time.Second))
			}
			if got := b.Groups[0]; got.Tokens.Left != 90 || got.Credits.Balance != "90" {
				t.Error(asJSON(got))
			}
		}
	}
}

// TestBoardIsBounded: the groups nobody spoke of for the longest go.
func TestBoardIsBounded(t *testing.T) {
	b := &Board{}
	for i := range maxBoard + 10 {
		b.Take(Group{Model: strconv.Itoa(i), Tokens: &Rate{Limit: 1, Span: at(i, i)}}, noon.Add(time.Duration(i)*time.Second))
	}
	if len(b.Groups) != maxBoard || b.Groups[0].Model != "10" {
		t.Errorf("%d groups, the first %q", len(b.Groups), b.Groups[0].Model)
	}
}

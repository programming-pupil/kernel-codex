package quota

import (
	"cmp"
	"slices"
	"time"
)

// Board is the last that was said of each limit of an account. Codex keeps
// one snapshot for all of them (latest_rate_limits in core/src/state/
// session.rs): what is said of one group takes the place of another's.
type Board struct {
	Groups []Group `json:"groups"`
}

// maxBoard is how many groups a Board holds; past that, the one nobody spoke
// of for the longest goes.
const maxBoard = 64

// Take puts on the board what g says, at now, of each thing it speaks of. It
// leaves what g is silent about: a reply that has no credits in it does not
// say there are none. Codex's merge_rate_limit_fields does so with the
// credits, the plan and the spending limit, and not with the windows: a reply
// without a word on them, any over HTTP that went through a proxy that drops
// the headers, wipes out the two it had. Here they stay, each with its own
// time, until they are over.
//
// What it returns is what the user is to be told now.
func (b *Board) Take(g Group, now time.Time) []Notice {
	i := slices.IndexFunc(b.Groups, func(had Group) bool { return had.ID == g.ID && had.Model == g.Model })
	if i < 0 {
		b.Groups = append(b.Groups, Group{ID: g.ID, Model: g.Model})
		i = len(b.Groups) - 1
	}
	had := &b.Groups[i]
	g.Primary, g.Secondary = own(g.Primary), own(g.Secondary)
	had.Name, had.Plan = cmp.Or(g.Name, had.Name), cmp.Or(g.Plan, had.Plan)
	had.Primary, had.Secondary = mergeWindow(had.Primary, g.Primary, g.Secondary, now), mergeWindow(had.Secondary, g.Secondary, g.Primary, now)
	had.Credits = latest(had.Credits, g.Credits, now)
	had.Requests, had.Tokens = latest(had.Requests, g.Requests, now), latest(had.Tokens, g.Tokens, now)
	had.ProjectTokens = latest(had.ProjectTokens, g.ProjectTokens, now)
	news := had.remind(now)
	if len(b.Groups) > maxBoard {
		oldest := 0
		for i, g := range b.Groups {
			if g.Heard().Before(b.Groups[oldest].Heard()) {
				oldest = i
			}
		}
		b.Groups = slices.Delete(b.Groups, oldest, oldest+1)
	}
	return news
}

// own is a copy of w, to note in what was told.
func own(w *Window) *Window {
	if w == nil {
		return nil
	}
	c := *w
	return &c
}

// Heard is when g was last spoken of.
func (g Group) Heard() time.Time {
	var last time.Time
	for _, s := range g.spans() {
		if s.Got.After(last) {
			last = s.Got
		}
	}
	return last
}

func (g Group) spans() []Span {
	var all []Span
	for _, w := range []*Window{g.Primary, g.Secondary} {
		if w != nil {
			all = append(all, w.Span)
		}
	}
	if g.Credits != nil {
		all = append(all, g.Credits.Span)
	}
	for _, r := range []*Rate{g.Requests, g.Tokens, g.ProjectTokens} {
		if r != nil {
			all = append(all, r.Span)
		}
	}
	return all
}

// said is what a server says at some moment.
type said interface{ *Credits | *Rate }

func span[T said](v T) Span {
	switch v := any(v).(type) {
	case *Credits:
		return v.Span
	case *Rate:
		return v.Span
	}
	return Span{}
}

// latest is the later of what was said and what is said now. Where the spans
// do not tell, the one that came last: with a balance that goes up and down
// there is nothing else to go by.
func latest[T said](had, new T, now time.Time) T {
	switch {
	case new == nil:
		return had
	case had == nil, unlikely(span(had), now):
		return new
	case span(new).Before(span(had)) || span(new).Got.Before(span(had).Got):
		return had
	}
	return new
}

// unlikely reports whether s is in the future: it was written down before
// somebody put the clock back. Nothing said now would ever be later.
func unlikely(s Span, now time.Time) bool { return s.Got.After(now.Add(ahead)) }

// mergeWindow is what is known of a window, now that new was said of it, nil
// for nothing, and other of the one next to it.
func mergeWindow(had, new, other *Window, now time.Time) *Window {
	switch {
	case had == nil:
		return new
	case unlikely(had.Span, now):
		return new
	case new == nil:
		if had.State(now) == Over || other != nil && had.Minutes != 0 && near(had.Minutes, other.Minutes) {
			return nil // it is over; or it is not gone but has moved next door
		}
		return had
	case had.Minutes != 0 && new.Minutes != 0 && !near(had.Minutes, new.Minutes):
		if new.Before(had.Span) { // another window in the same place: the plan is another
			return had
		}
		return new
	case !later(new, had):
		return had
	}
	w := *new // what new leaves out, had may have said
	if w.Minutes == 0 {
		w.Minutes = had.Minutes
	}
	if w.Resets.IsZero() && w.Used >= had.Used && had.Resets.After(new.Got) {
		w.Resets = had.Resets
	}
	w.Told = told(&w, had)
	return &w
}

// later reports whether a was said after b, both of one window. The numbers
// alone do not tell: after a reset the later one is the smaller. Nor does the
// order they come in: the answer to a question asked first may come last. Nor
// the order they were asked in, for the same reason.
//
// If one was asked after the other had come, that is the order. If not, the
// two were on their way at the same time, and then the window itself tells:
// the one of the window that ends later is the later; and within one window
// what is used only goes up.
func later(a, b *Window) bool {
	switch {
	case b.Before(a.Span):
		return true
	case a.Before(b.Span):
		return false
	case !a.Resets.IsZero() && !b.Resets.IsZero():
		if d := a.Resets.Sub(b.Resets); d.Abs() > a.apart() {
			return d > 0
		}
		if a.Used != b.Used {
			return a.Used > b.Used
		}
	}
	return !a.Got.Before(b.Got)
}

// apart is how far apart the ends of two windows are that are not one. Some
// servers work the end out anew each time, and are off by a few seconds; and
// what is known of this computer's clock (Skew) is off by the time a reply was
// on its way. But a window can also start over long before its end: somebody
// moved to a larger plan, or spent a reset. So not much more than that.
func (w *Window) apart() time.Duration {
	return min(max(w.length()/2, time.Minute), 10*time.Minute)
}

package quota

import "time"

// When to speak up unasked. Codex's TUI does at 50, 75, 90 and 95 percent,
// once each, the highest only if several are passed at once
// (RateLimitWarningState, tui/src/chatwidget/rate_limits.rs). It counts the
// levels up and never down: once a window was at 95, the next five hours go by
// without a word, as long as the TUI runs. Here each window that starts over
// has its levels to go through again.

var levels = []int{50, 75, 90, 95}

const (
	// halfHours is how long a window may be at most for half of it to be
	// worth a word: half of five hours can go in one piece of work, and half
	// of a week is Wednesday. Codex says it on some plans only, and only of
	// the 5h limit too.
	halfHours = 6 * time.Hour
	// backBy is how far a number has to fall within one window for the
	// levels above it to count anew: somebody bought some back. Less is the
	// server rounding.
	backBy = 5
)

// level is the highest level w has reached that is worth a word; 0: none yet.
func (w *Window) level() int {
	at := 0
	for _, l := range levels {
		if w.Used >= float64(l) && (l != 50 || w.Minutes > 0 && w.length() <= halfHours) {
			at = l
		}
	}
	return at
}

// told is what the user was told of already, of the window w is one of; other
// is what else is known, of the same one or not.
func told(w, other *Window) int {
	t := w.Told
	if w.same(other) {
		t = max(t, other.Told)
	}
	if w.Used < float64(t-backBy) {
		return w.level()
	}
	return t
}

// same reports whether a and b are of one window, not of two that follow each
// other.
func (a *Window) same(b *Window) bool {
	switch {
	case a.Resets.IsZero():
		return b.Resets.IsZero() || a.Got.Before(b.Resets)
	case b.Resets.IsZero():
		return b.Got.Before(a.Resets)
	}
	return a.Resets.Sub(b.Resets).Abs() <= a.apart()
}

// Notice is a word on a limit that nobody asked for: it is nearly used up.
type Notice struct {
	Label  string
	Window Window
}

// Say is n in words, at now; "" if it is no news any more: the number is old,
// or of a window that is over. Whoever reads a queue may read it late.
func (n Notice) Say(now time.Time) string {
	if n.Window.State(now) != Fresh {
		return ""
	}
	return n.Label + ": " + n.Window.Say(now)
}

// remind is what to say of g now, each window for itself. It notes in them
// what was said.
//
// An account with credits goes on once a window is used up, and is told
// nothing, as in Codex. If they run out, the next word on the window tells.
func (g *Group) remind(now time.Time) []Notice {
	if g.Credits != nil && (g.Credits.Has || g.Credits.Unlimited) {
		return nil
	}
	var all []Notice
	for _, one := range []struct {
		slot string
		at   **Window
	}{{"first", &g.Primary}, {"second", &g.Secondary}} {
		w := *one.at
		if w == nil || w.State(now) != Fresh || w.level() <= w.Told {
			continue
		}
		w = own(w) // somebody may be reading the one there (Keeper.Groups)
		w.Told = w.level()
		*one.at = w
		all = append(all, Notice{Label: w.Label(one.slot) + g.of(), Window: *w})
	}
	return all
}

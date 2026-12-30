package quota

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"
)

// What was said, as it may be said again now. This is the only place that
// decides whether a number still holds: whoever shows one, shows what comes
// from here.

// StaleAfter is how long a number passes for the present one. Codex's
// RATE_LIMIT_STALE_THRESHOLD_MINUTES, tui/src/status/rate_limits.rs.
const StaleAfter = 15 * time.Minute

// ahead is how far in the future a time may be that was written down in the
// past, by a clock that is right.
const ahead = time.Minute

// State is what a number is worth now.
type State int

const (
	// Fresh: said a moment ago.
	Fresh State = iota
	// Old: said a while ago. Others may have used more since: it is no less
	// than that by now, as long as the window is the same.
	Old
	// Over: the window it was said of is over. It says nothing of the one
	// that runs now, neither that it is as full nor that it is empty.
	Over
)

// State is what w is worth at now.
func (w *Window) State(now time.Time) State {
	age := now.Sub(w.Got)
	switch {
	case !w.Resets.IsZero() && !now.Before(w.Resets):
		return Over
	case w.Resets.IsZero() && w.Minutes > 0 && age >= w.length():
		return Over // whenever it began, it has ended
	case age > StaleAfter || age < -ahead: // or the clock was put back
		return Old
	}
	return Fresh
}

// State is what r is worth at now. A rate does not start over at some moment:
// it fills up all the while.
func (r *Rate) State(now time.Time) State {
	age := now.Sub(r.Got)
	switch {
	case !r.Full.IsZero() && !now.Before(r.Full):
		return Over
	case r.Full.IsZero() && age > time.Minute || age > StaleAfter || age < -ahead:
		return Old
	}
	return Fresh
}

// Label is what people call w: the 5h limit, the weekly limit. slot is what
// it is if nobody said how long it is.
func (w *Window) Label(slot string) string {
	const hour, day = 60, 24 * 60
	switch m := w.Minutes; {
	case m == 0:
		return slot + " limit"
	case near(m, 5*hour):
		return "5h limit"
	case near(m, day):
		return "daily limit"
	case near(m, 7*day):
		return "weekly limit"
	case near(m, 30*day):
		return "monthly limit"
	default:
		return howLong(w.length()) + " limit"
	}
}

// Say is w in words, at now, on the clock of now's zone.
func (w *Window) Say(now time.Time) string {
	left := Left(w.Used)
	switch w.State(now) {
	case Over:
		s := "started over"
		if !w.Resets.IsZero() {
			s += " " + clockAt(w.Resets, now) + ", " + Ago(now.Sub(w.Resets))
		}
		return s + "; nothing said of it since"
	case Old:
		if now.Before(w.Got) {
			return left + " when it was last said, but the clock was put back since" + w.ends(now)
		}
		return left + " " + clockAt(w.Got, now) + ", " + Ago(now.Sub(w.Got)) + ", maybe less by now" + w.ends(now)
	}
	return left + w.ends(now)
}

func (w *Window) ends(now time.Time) string {
	if w.Resets.IsZero() {
		return "; not said when it resets"
	}
	return "; resets " + clockAt(w.Resets, now) + ", in " + howLong(w.Resets.Sub(now))
}

// Left is how much is left of a window of which used percent are gone. It
// does not round up, and says 0 only if it is 0.
func Left(used float64) string {
	left := 100 - used
	switch {
	case left <= 0:
		return "none left"
	case left < 1:
		return "less than 1% left"
	}
	return fmt.Sprintf("%.0f%% left", math.Floor(left))
}

// Say is r in words, at now.
func (r *Rate) Say(now time.Time) string {
	s := fmt.Sprintf("%s at most at a time", grouped(r.Limit))
	switch r.State(now) {
	case Over:
		return s + "; full again since " + strings.TrimPrefix(clockAt(r.Full, now), "at ") + ", unless something else used it"
	case Old:
		if r.Full.IsZero() || now.Before(r.Got) {
			return s // what was left then is long since something else
		}
		s += "; " + grouped(r.Left) + " left " + clockAt(r.Got, now) + ", " + Ago(now.Sub(r.Got))
	default:
		s += "; " + grouped(r.Left) + " left"
	}
	if !r.Full.IsZero() {
		s += ", full again in " + howLong(r.Full.Sub(now))
	}
	return s
}

// Say is c in words, at now.
func (c *Credits) Say(now time.Time) string {
	s := "none"
	switch {
	case c.Unlimited:
		s = "unlimited"
	case c.Has && c.Balance != "":
		s = c.Balance + " left"
	case c.Has:
		s = "some left"
	}
	if age := now.Sub(c.Got); age > StaleAfter {
		s += " " + clockAt(c.Got, now) + ", " + Ago(age)
	}
	return s
}

// of says which limit it is of, " of Other models"; "" for the one that
// everybody has.
func (g Group) of() string {
	switch {
	case g.Model != "":
		return " of " + g.Model
	case g.ID != "" && g.ID != "codex":
		return " of " + cmp.Or(g.Name, g.ID)
	}
	return ""
}

// Line is one limit in words.
type Line struct{ Label, Words string }

// Lines is all that may be said of the limits in g at now.
func (g Group) Lines(now time.Time) []Line {
	of := g.of()
	var all []Line
	if g.Primary != nil {
		all = append(all, Line{g.Primary.Label("first") + of, g.Primary.Say(now)})
	}
	if g.Secondary != nil {
		all = append(all, Line{g.Secondary.Label("second") + of, g.Secondary.Say(now)})
	}
	if g.Credits != nil && of == "" { // the account's: once is enough
		all = append(all, Line{"credits", g.Credits.Say(now)})
	}
	for _, r := range []struct {
		what string
		*Rate
	}{{"requests", g.Requests}, {"tokens", g.Tokens}, {"tokens, the project's,", g.ProjectTokens}} {
		if r.Rate != nil {
			all = append(all, Line{r.what + of, r.Say(now)})
		}
	}
	return all
}

// clockAt is t as a clock on the wall in now's zone has it: "at 16:40", "at
// 16:40 on 31 Dec" if that is another day. Codex's format_reset_timestamp.
func clockAt(t, now time.Time) string {
	t = t.In(now.Location())
	switch {
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return t.Format("at 15:04")
	case t.Year() == now.Year():
		return t.Format("at 15:04 on 2 Jan")
	}
	return t.Format("at 15:04 on 2 Jan 2006")
}

// Ago is how long ago something d old was.
func Ago(d time.Duration) string {
	if d < time.Second {
		return "just now"
	}
	return howLong(d) + " ago"
}

// howLong is d the way people say it: two units at most.
func howLong(d time.Duration) string {
	unit := func(n int64, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	switch {
	case d < time.Second:
		return "less than a second"
	case d < time.Minute:
		return unit(int64(d/time.Second), "second")
	case d < time.Hour:
		return unit(int64(d/time.Minute), "minute")
	case d < 48*time.Hour:
		if m := int64(d%time.Hour) / int64(time.Minute); m > 0 {
			return fmt.Sprintf("%dh%02dm", d/time.Hour, m)
		}
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return unit(int64(d/(24*time.Hour)), "day")
}

// grouped is n with a comma every three digits.
func grouped(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (w *Window) length() time.Duration { return time.Duration(w.Minutes) * time.Minute }

// near reports whether minutes is about n: 299 is five hours too.
func near(minutes, n int64) bool { return math.Abs(float64(minutes-n)) <= float64(n)*0.05 }

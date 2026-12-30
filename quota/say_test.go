package quota

import (
	"testing"
	"time"
)

// TestSayLater: one word of the server's, and what may be said of it as time
// goes by.
func TestSayLater(t *testing.T) {
	w := &Window{Used: 72.5, Minutes: 300, Resets: noon.Add(70 * time.Minute), Span: then}
	for _, c := range []struct {
		later time.Duration
		state State
		want  string
	}{
		{0, Fresh, "27% left; resets at 13:10, in 1h10m"},
		{StaleAfter, Fresh, "27% left; resets at 13:10, in 55 minutes"},
		{StaleAfter + time.Second, Old, "27% left at 12:00, 15 minutes ago, maybe less by now; resets at 13:10, in 54 minutes"},
		{70*time.Minute - time.Second, Old, "27% left at 12:00, 1h09m ago, maybe less by now; resets at 13:10, in 1 second"},
		{70 * time.Minute, Over, "started over at 13:10, just now; nothing said of it since"},
		{26 * time.Hour, Over, "started over at 13:10 on 10 Mar, 24h50m ago; nothing said of it since"},
		{-time.Hour, Old, "27% left when it was last said, but the clock was put back since; resets at 13:10, in 2h10m"},
	} {
		now := noon.Add(c.later)
		if got := w.State(now); got != c.state {
			t.Errorf("%v later: state %v, want %v", c.later, got, c.state)
		}
		if got := w.Say(now); got != c.want {
			t.Errorf("%v later:\n got %s\nwant %s", c.later, got, c.want)
		}
	}
}

// TestSayUnsaid: when the window ends was not said.
func TestSayUnsaid(t *testing.T) {
	w := &Window{Used: 99.7, Minutes: 300, Span: then}
	for later, want := range map[time.Duration]string{
		0:             "less than 1% left; not said when it resets",
		4 * time.Hour: "less than 1% left at 12:00, 4h ago, maybe less by now; not said when it resets",
		5 * time.Hour: "started over; nothing said of it since",
	} {
		if got := w.Say(noon.Add(later)); got != want {
			t.Errorf("%v later: %s", later, got)
		}
	}
	w.Minutes = 0
	if got := w.State(noon.Add(1000 * time.Hour)); got != Old {
		t.Errorf("a window of no known length: %v", got)
	}
}

func TestLabel(t *testing.T) {
	for minutes, want := range map[int64]string{0: "first limit", 299: "5h limit", 300: "5h limit", 1440: "daily limit",
		10080: "weekly limit", 43200: "monthly limit", 44640: "monthly limit", 90: "1h30m limit", 20160: "14 days limit"} {
		if got := (&Window{Minutes: minutes}).Label("first"); got != want {
			t.Errorf("%d minutes: %s, want %s", minutes, got, want)
		}
	}
}

// TestLeft: what is left is not rounded up, and is 0 only when it is.
func TestLeft(t *testing.T) {
	for used, want := range map[float64]string{0: "100% left", 0.4: "99% left", 72: "28% left", 98.9: "1% left",
		99.01: "less than 1% left", 99.99: "less than 1% left", 100: "none left", 130: "none left"} {
		if got := Left(used); got != want {
			t.Errorf("Left(%v) = %s, want %s", used, got, want)
		}
	}
}

func TestLines(t *testing.T) {
	g := Group{ID: "codex", Primary: &Window{Used: 5, Minutes: 300, Span: then}, Secondary: &Window{Used: 6, Span: then}, Credits: &Credits{Has: true, Balance: "12.50", Span: then}}
	same(t, g.Lines(noon), []Line{{"5h limit", "95% left; not said when it resets"}, {"second limit", "94% left; not said when it resets"}, {"credits", "12.50 left"}})
	g = Group{ID: "codex_other", Name: "Other models", Primary: &Window{Used: 5, Minutes: 300, Span: then}, Credits: &Credits{Span: then}}
	same(t, g.Lines(noon), []Line{{"5h limit of Other models", "95% left; not said when it resets"}})
	g = Group{Model: "gpt-6-luna", Tokens: &Rate{Limit: 1234567, Left: 1200, Full: noon.Add(40 * time.Second), Span: then}, Requests: &Rate{Limit: 500, Left: 3, Span: then}}
	same(t, g.Lines(noon), []Line{{"requests of gpt-6-luna", "500 at most at a time; 3 left"}, {"tokens of gpt-6-luna", "1,234,567 at most at a time; 1,200 left, full again in 40 seconds"}})
	same(t, g.Lines(noon.Add(2*time.Minute)), []Line{{"requests of gpt-6-luna", "500 at most at a time"}, {"tokens of gpt-6-luna", "1,234,567 at most at a time; full again since 12:00, unless something else used it"}})
}

func TestCreditsSay(t *testing.T) {
	for _, c := range []struct {
		c     Credits
		later time.Duration
		want  string
	}{
		{Credits{}, 0, "none"},
		{Credits{Has: true}, 0, "some left"},
		{Credits{Unlimited: true}, 0, "unlimited"},
		{Credits{Has: true, Balance: "3"}, time.Hour, "3 left at 12:00, 1h ago"},
	} {
		c.c.Span = then
		if got := c.c.Say(noon.Add(c.later)); got != c.want {
			t.Errorf("%+v: %s, want %s", c.c, got, c.want)
		}
	}
}

package quota

import (
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/lines"
)

// A server says it in three ways: a reply to an account signed in with
// ChatGPT has headers x-codex-…; over a WebSocket, where a reply has no
// headers, an event says the same; a reply to an API key has headers
// x-ratelimit-…. One reader for each. What they have in common: a value that
// makes no sense was not said. It is not 0, and does not spoil the others.

const (
	// longest is how far off a time may be that is believed.
	longest = 366 * 24 * time.Hour
	// maxName is how many characters of a name are kept.
	maxName = 60
	// maxGroups is how many groups one reply may tell of.
	maxGroups = 16
)

// Headers is what the headers of a reply say, whatever its status; none if
// nothing. s is when, model the one the request asked, and skew how far this
// computer's clock is ahead of the server's.
func Headers(h http.Header, model string, s Span, skew time.Duration) []Group {
	gs := windows(h, s, skew)
	if g, ok := rates(h, model, s); ok {
		gs = append(gs, g)
	}
	return gs
}

// windows reads x-codex-primary-used-percent and the others, for each group
// there is: Codex's parse_all_rate_limits. That one always has a group
// "codex", with nothing in it if nothing was said, and the caller takes it for
// news; here a group that says nothing is none. And it finds the other groups
// by their primary window; here the secondary will do.
func windows(h http.Header, s Span, skew time.Duration) []Group {
	found := map[string]string{} // the group's id, and how its headers begin
	for _, name := range slices.Sorted(maps.Keys(h)) {
		name = strings.ToLower(name)
		for _, slot := range []string{"-primary-used-percent", "-secondary-used-percent"} {
			if id, ok := strings.CutSuffix(name, slot); ok && strings.HasPrefix(id, "x-") {
				found[groupID(id[2:])] = id
			}
		}
	}
	if _, ok := found["codex"]; !ok {
		found["codex"] = "x-codex" // it may have credits alone
	}
	ids := slices.SortedFunc(maps.Keys(found), func(a, b string) int {
		if a == "codex" || b == "codex" { // the one everybody has, first
			return strings.Compare(strings.TrimPrefix(a, "codex"), strings.TrimPrefix(b, "codex"))
		}
		return strings.Compare(a, b)
	})
	var gs []Group
	for _, id := range ids[:min(len(ids), maxGroups)] {
		window := func(slot string) *Window {
			at := found[id] + slot
			used, err := strconv.ParseFloat(h.Get(at+"-used-percent"), 64)
			if err != nil {
				return nil
			}
			return window(used, whole(h.Get(at+"-window-minutes")), whole(h.Get(at+"-reset-at")), s, skew)
		}
		g := Group{ID: id, Name: lines.Plain(h.Get(found[id]+"-limit-name"), maxName),
			Primary: window("-primary"), Secondary: window("-secondary"), Credits: credits(h, s)}
		if g.says() {
			gs = append(gs, g)
		}
	}
	return gs
}

// groupID is how a group is called, however its name came: x-codex-other-…
// and codex_other are one.
func groupID(name string) string {
	return strings.ReplaceAll(strings.ToLower(lines.Plain(name, maxName)), "-", "_")
}

// window is a Window, if its parts make one: used says something, and there is
// more to it than a 0 with nothing around it, which is how a server that has
// no such window fills the header in. minutes and reset are nil if not said.
func window(used float64, minutes, reset *int64, s Span, skew time.Duration) *Window {
	if math.IsNaN(used) || math.IsInf(used, 0) || used < 0 {
		return nil
	}
	w := &Window{Used: used, Span: s}
	if minutes != nil && *minutes > 0 && *minutes <= int64(longest/time.Minute) {
		w.Minutes = *minutes
	}
	if reset != nil {
		at := time.Unix(*reset, 0).Add(skew).In(s.Got.Location())
		if d := at.Sub(s.Got); d > -longest && d < longest {
			w.Resets = at
		}
	}
	if used == 0 && w.Minutes == 0 && w.Resets.IsZero() {
		return nil
	}
	return w
}

// credits are the account's, not a group's: each group gets them, as in Codex.
func credits(h http.Header, s Span) *Credits {
	has, ok := yes(h.Get("x-codex-credits-has-credits"))
	unlimited, ok2 := yes(h.Get("x-codex-credits-unlimited"))
	if !ok || !ok2 {
		return nil
	}
	return &Credits{Has: has, Unlimited: unlimited, Balance: lines.Plain(h.Get("x-codex-credits-balance"), maxName), Span: s}
}

func yes(v string) (value, ok bool) {
	switch strings.ToLower(v) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

// whole is the whole number v is, nil if it is none.
func whole(v string) *int64 {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// rates reads the headers a reply to an API key has: OpenAI's guide lists
// them under "Rate limits in headers". Codex reads none of them.
//
// Not every reply has them. Asked on 2026-12-30: one from POST /responses
// does; one that says 400, one that only counts tokens, the list of the
// models, and all that comes over a WebSocket do not.
func rates(h http.Header, model string, s Span) (Group, bool) {
	rate := func(of string) *Rate {
		limit, left := whole(h.Get("x-ratelimit-limit-"+of)), whole(h.Get("x-ratelimit-remaining-"+of))
		if limit == nil || left == nil || *limit <= 0 || *left < 0 {
			return nil // half of it says nothing
		}
		r := &Rate{Limit: *limit, Left: *left, Span: s}
		// So long from now, "8.64s", "6m0s", not at what time: no clock of
		// anybody's can make it wrong.
		if d, err := time.ParseDuration(h.Get("x-ratelimit-reset-" + of)); err == nil && d >= 0 && d < longest {
			r.Full = s.Got.Add(d)
		}
		return r
	}
	g := Group{Model: model, Requests: rate("requests"), Tokens: rate("tokens"), ProjectTokens: rate("project-tokens")}
	return g, g.says()
}

// Event is what a codex.rate_limits event says, which comes over a WebSocket
// in place of the headers: Codex's parse_rate_limit_event. That one gives up
// on the event if one value in it is not what it should be.
func Event(data []byte, s Span, skew time.Duration) (Group, bool) {
	type eventWindow struct {
		Used    any `json:"used_percent"`
		Minutes any `json:"window_minutes"`
		Reset   any `json:"reset_at"`
	}
	var e struct {
		Type   string `json:"type"`
		Plan   any    `json:"plan_type"`
		Limits struct {
			Primary   *eventWindow `json:"primary"`
			Secondary *eventWindow `json:"secondary"`
		} `json:"rate_limits"`
		Credits *struct {
			Has       any `json:"has_credits"`
			Unlimited any `json:"unlimited"`
			Balance   any `json:"balance"`
		} `json:"credits"`
		Metered any `json:"metered_limit_name"`
		Limit   any `json:"limit_name"`
	}
	_ = json.Unmarshal(data, &e) // a value of another type is skipped, and the rest read
	if e.Type != "codex.rate_limits" {
		return Group{}, false
	}
	word := func(v any) string {
		w, _ := v.(string)
		return lines.Plain(w, maxName)
	}
	number := func(v any) *int64 {
		f, ok := v.(float64)
		if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return nil
		}
		n := int64(f)
		return &n
	}
	read := func(w *eventWindow) *Window {
		if w == nil {
			return nil
		}
		used, ok := w.Used.(float64)
		if !ok {
			return nil
		}
		return window(used, number(w.Minutes), number(w.Reset), s, skew)
	}
	g := Group{ID: "codex", Plan: word(e.Plan), Primary: read(e.Limits.Primary), Secondary: read(e.Limits.Secondary)}
	for _, name := range []any{e.Limit, e.Metered} { // the second wins
		if id := word(name); id != "" {
			g.ID = groupID(id)
		}
	}
	if c := e.Credits; c != nil {
		has, ok := c.Has.(bool)
		unlimited, ok2 := c.Unlimited.(bool)
		if ok && ok2 {
			g.Credits = &Credits{Has: has, Unlimited: unlimited, Balance: word(c.Balance), Span: s}
		}
	}
	return g, g.says()
}

// Skew is how far the clock of this computer is ahead of the server's: a
// reply says in its Date when it was sent. A window's reset is a time by the
// server's clock. Shown on a computer that is two hours fast, a limit that
// resets in an hour would have been reset an hour ago.
//
// Date is in whole seconds, and the reply was on its way for a moment: less
// than a minute is no difference.
func Skew(h http.Header, got time.Time) (time.Duration, bool) {
	sent, err := http.ParseTime(h.Get("Date"))
	if err != nil {
		return 0, false
	}
	if d := got.Sub(sent); d.Abs() >= time.Minute {
		return d.Round(time.Second), true
	}
	return 0, true
}

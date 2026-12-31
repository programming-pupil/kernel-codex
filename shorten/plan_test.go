package shorten_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

var (
	tenth     = promptcache.RatesOf("gpt-6-luna", "")
	twentieth = promptcache.RatesOf("gpt-6.2-sol", "")
)

// toShort shortens each result to a line, and has no file but in name.
func toShort(items []codexapi.Item) func(int) (codexapi.Item, int64, bool) {
	return func(i int) (codexapi.Item, int64, bool) {
		it := items[i]
		if it.Output == "short" {
			return it, 0, false
		}
		it.Output = "short"
		return it, 0, true
	}
}

// reply is one of the model's: what it thought, and calls; then what those returned, each of
// so many tokens.
func reply(n int, returned ...int) []codexapi.Item {
	items := []codexapi.Item{{Type: "reasoning"}}
	for i := range returned {
		items = append(items, codexapi.Item{Type: "function_call", CallID: fmt.Sprint(n, ".", i), Name: "read"})
	}
	for i, tokens := range returned {
		items = append(items, codexapi.FunctionCallOutput(fmt.Sprint(n, ".", i), strings.Repeat("abcd ", tokens)))
	}
	return items
}

func at(p shorten.Plan) (at []int) {
	for _, o := range p.Old {
		at = append(at, o.At)
	}
	return at
}

// TestLookRecent: what the last three replies asked for is not old, however many calls each
// made, and whatever came between them.
func TestLookRecent(t *testing.T) {
	items := slices.Concat([]codexapi.Item{codexapi.UserMessage("一")}, reply(1, 500, 500), reply(2, 500), []codexapi.Item{
		{Type: "message", Role: "developer"}, codexapi.UserMessage("二"),
		// One reply, with a search of the server's in the middle.
		{Type: "reasoning"}, {Type: "web_search_call"}, {Type: "message", Role: "assistant"},
		codexapi.UserMessage("三"),
	}, reply(4, 500, 500))
	// 0 user, 1 thought, 2 3 calls, 4 5 results; 6 thought, 7 call, 8 result; 9..14; 15 thought, 16 17 calls, 18 19 results
	if p := shorten.Look(items, tenth, toShort(items)); !slices.Equal(at(p), []int{4, 5}) || p.Old[0].Carried != 0 || p.Carried != 0 {
		t.Errorf("old: %+v, want the two of the first reply, just now", p)
	}
	more := append(slices.Clone(items), codexapi.Item{Type: "message", Role: "assistant"})
	p := shorten.Look(more, tenth, toShort(more))
	if !slices.Equal(at(p), []int{4, 5, 8}) || p.Old[0].Carried != 1 || p.Old[2].Carried != 0 {
		t.Errorf("one reply later: %+v, want that of the second too", p)
	}
	if want := 0.1 * float64(p.Old[0].Spares+p.Old[1].Spares); p.Carried != want || p.Spares != p.Old[0].Spares+p.Old[1].Spares+p.Old[2].Spares {
		t.Errorf("carried for %v, want %v: %+v", p.Carried, want, p)
	}
}

// TestLookAnew: to be paid anew is all from the last place before the first that goes where
// the server looks, to the end of the last reply, as it is then: the short ones short, the
// others whole; and nothing that the server has not had. It looks at the last 21 places, and
// at the end of the opening.
func TestLookAnew(t *testing.T) {
	opening := codexapi.Item{Type: "message", Role: "developer", Content: []codexapi.ContentPart{codexapi.TextPart("the rules")}}
	for _, after := range []int{4, 20, 21, 40} { // so many replies after the one with the result that goes
		// 0 the opening, 1 user; 2 thought, 3 call, 4 result; 5 thought, 6 call, 7 the one that goes
		items := slices.Concat([]codexapi.Item{opening, codexapi.UserMessage("看一下")}, reply(1, 300), reply(2, 2_000))
		for i := range after {
			items = append(items, reply(3+i, 700)...)
		}
		short := func(i int) (codexapi.Item, int64, bool) {
			if i != 7 {
				return items[i], 0, false
			}
			return toShort(items)(i)
		}
		from := 5 // that of the reply before
		if after >= 20 {
			from = 1
		}
		then := slices.Clone(items[from : len(items)-1]) // the last result is new
		then[7-from].Output = "short"
		want := 1.15 * float64(tokencount.Items(then))
		if p := shorten.Look(items, tenth, short); p.Anew < want-0.01 || p.Anew > want+0.01 {
			t.Errorf("%d after it: anew %v, want %v", after, p.Anew, want)
		}
		if p := shorten.Look(items, twentieth, short); p.Anew <= want {
			t.Errorf("%d after it: anew %v where the cache is cheaper, want more than %v", after, p.Anew, want)
		}
	}
}

// TestLookLeast: one that has little to spare stays, unless it is a picture.
func TestLookLeast(t *testing.T) {
	items := slices.Concat(reply(1, 100, 400), reply(2, 1), reply(3, 1), reply(4, 1))
	if p := shorten.Look(items, tenth, toShort(items)); !slices.Equal(at(p), []int{4}) {
		t.Errorf("old: %+v, want the long one", p)
	}
	picture := func(i int) (codexapi.Item, int64, bool) { it, _, ok := toShort(items)(i); return it, 5 << 20, ok }
	p := shorten.Look(items, tenth, picture)
	if !slices.Equal(at(p), []int{3, 4}) || p.Bytes != 10<<20 {
		t.Errorf("old: %+v, want both pictures", p)
	}
}

func TestNow(t *testing.T) {
	one := []shorten.Old{{At: 4, Spares: 1_000}}
	for _, tt := range []struct {
		name string
		p    shorten.Plan
		cold bool
		over int64
		want shorten.Why
	}{
		{"nothing old", shorten.Plan{Carried: 9, Anew: 1}, true, 1, ""},
		{"it has cost less", shorten.Plan{Old: one, Spares: 1_000, Carried: 99, Anew: 100}, false, 0, ""},
		{"it has cost as much", shorten.Plan{Old: one, Spares: 1_000, Carried: 100, Anew: 100}, false, 0, shorten.Paid},
		{"it has cost nothing, and would", shorten.Plan{Old: one, Spares: 1_000}, false, 0, ""},
		{"the cache is gone", shorten.Plan{Old: one, Spares: 1_000, Anew: 100}, true, 0, shorten.Cold},
		{"too long, and it helps", shorten.Plan{Old: one, Spares: 1_000, Anew: 100}, false, 1_000, shorten.Full},
		// The summary comes next: it is written from all there is.
		{"too long, and it does not", shorten.Plan{Old: one, Spares: 1_000, Carried: 100, Anew: 100}, true, 1_001, ""},
		{"too heavy", shorten.Plan{Old: one, Bytes: 8 << 20, Anew: 100}, false, 0, shorten.Heavy},
	} {
		if why, now := tt.p.Now(tt.cold, tt.over); why != tt.want || now != (tt.want != "") {
			t.Errorf("%s: %q, %v, want %q", tt.name, why, now, tt.want)
		}
	}
}

func TestGone(t *testing.T) {
	now := time.Now() // with the other clock in it
	for _, tt := range []struct {
		last time.Time
		ttl  string
		want bool
	}{
		{now.Add(-29 * time.Minute), "", false},
		{now.Add(-30 * time.Minute), "", true},
		{now.Add(-31 * time.Minute), "30m", true},
		{now.Add(-31 * time.Minute), "12h", false},
		{now.Add(-12 * time.Hour), "12h", true},
		{time.Time{}, "", false}, // nobody knows
	} {
		if got := shorten.Gone(tt.last, now, tt.ttl); got != tt.want {
			t.Errorf("%v ago, kept for %q: %v", now.Sub(tt.last), tt.ttl, got)
		}
	}
}

// bill is what the input of the requests of a conversation costs, in tokens at their full
// price: rounds are its replies with what came after, and shortens says before each request
// whether what is old goes.
func bill(rounds [][]codexapi.Item, r promptcache.Rates, shortens func(shorten.Plan) bool) (cost float64, times int) {
	items := []codexapi.Item{{Type: "message", Role: "developer", Content: []codexapi.ContentPart{codexapi.TextPart(strings.Repeat("rule ", 1_200))}}}
	sent := 0 // as many of items the server has, as they are now
	for _, round := range rounds {
		items = append(items, round...)
		if p := shorten.Look(items, r, toShort(items)); len(p.Old) > 0 && shortens(p) {
			for _, o := range p.Old {
				items[o.At].Output = "short"
			}
			sent, times = min(sent, promptcache.Reached(items, p.Old[0].At)), times+1
		}
		cost += r.Read*float64(tokencount.Items(items[:sent])) + r.Write*float64(tokencount.Items(items[sent:]))
		sent = len(items)
	}
	return cost, times
}

func byPlan(p shorten.Plan) bool { _, now := p.Now(false, 0); return now }
func always(shorten.Plan) bool   { return true }
func never(shorten.Plan) bool    { return false }

// TestPays: whatever a conversation is like, and wherever it ends, this never costs much more
// than to leave it as it is; and once it is long, much less. To shorten each result as soon
// as it is old costs more than that in nearly all of them, and in short ones more than to do
// nothing.
func TestPays(t *testing.T) {
	worst, dearer, all := 0.0, 0, 0
	for seed := range uint64(18) {
		rnd := rand.New(rand.NewPCG(seed, 101))
		var rounds [][]codexapi.Item
		most := []int{300, 1_500, 6_000}[seed%3]
		for i := range 60 {
			var returned []int
			for range 1 + rnd.IntN(2) {
				returned = append(returned, rnd.IntN(most))
			}
			rounds = append(rounds, reply(i, returned...))
		}
		r := []promptcache.Rates{tenth, twentieth}[seed%2]
		for _, n := range []int{5, 10, 20, 30, 60} {
			plan, _ := bill(rounds[:n], r, byPlan)
			each, _ := bill(rounds[:n], r, always)
			none, _ := bill(rounds[:n], r, never)
			worst = max(worst, plan/none)
			if all++; each > plan {
				dearer++
			}
			if n == 60 && most > 300 && plan > 0.8*none {
				t.Errorf("seed %d, %d requests: %.0f, and %.0f if nothing is done", seed, n, plan, none)
			}
		}
	}
	t.Logf("at the worst %.2f of what it costs to do nothing; each time is dearer in %d of %d", worst, dearer, all)
	if worst > 1.25 {
		t.Errorf("at the worst it costs %.2f of what it costs to do nothing", worst)
	}
	if dearer < all*9/10 {
		t.Errorf("each time is dearer in %d of %d", dearer, all)
	}
}

// TestSettles: a conversation that goes on and on is made short now and then, and less often
// where the cache is cheaper.
func TestSettles(t *testing.T) {
	var rounds [][]codexapi.Item
	for i := range 60 {
		rounds = append(rounds, reply(i, 1_000))
	}
	_, at10 := bill(rounds, tenth, byPlan)
	_, at20 := bill(rounds, twentieth, byPlan)
	if at10 < 4 || at10 > 9 || at20 >= at10 || at20 < 2 {
		t.Errorf("made short %d times in 60 requests, and %d where the cache is cheaper", at10, at20)
	}
}

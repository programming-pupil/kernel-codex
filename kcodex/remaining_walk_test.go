package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// slow is a server that writes a summary on the side for as long as the test wants it to.
type slow struct {
	*modeltest.Model
	side  *modeltest.Model
	mu    sync.Mutex
	r     *rand.Rand
	fails int                     // of ten summaries, so many fail
	held  map[*modeltest.Gate]int // how many more requests go out before each is done
	free  bool                    // somebody waits: nothing is held
}

func newSlow(t *testing.T, r *rand.Rand, fails int) *slow {
	v := &slow{Model: modeltest.NewFunc(t, doer), r: r, fails: fails, held: map[*modeltest.Gate]int{}}
	v.side = modeltest.NewFunc(t, v.write)
	return v
}

func (v *slow) Aside() (model.Model, func()) { return v.side, func() {} }

// toSumUp says whether a request with items in it asks for a summary.
func toSumUp(items []codexapi.Item) bool {
	for range fragment.Said(items[len(items)-1:], fragment.CompactionPrompt) {
		return true
	}
	return false
}

func (v *slow) write(int, model.Prompt) modeltest.Reply {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := modeltest.Answer(summary)
	if v.r.IntN(10) < v.fails {
		r = modeltest.Fail(&codexapi.APIError{StatusCode: 400, Message: "not today"})
	}
	if v.free {
		return r
	}
	g := modeltest.NewGate()
	v.held[g] = v.r.IntN(4)
	return r.Hold(0, g)
}

// let has those done whose time has come, or all.
func (v *slow) let(all bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for g, n := range v.held {
		if v.held[g] = n - 1; all || n <= 0 {
			g.Open()
			delete(v.held, g)
		}
	}
}

func (v *slow) wanted(now bool) {
	v.mu.Lock()
	v.free = now
	v.mu.Unlock()
	if now {
		v.let(true)
	}
}

// TestRemainingWalk goes about at random, with the model told when there is little left: outputs
// long and short, one at a time and several; a summary written on the side that is done soon,
// late, or not at all; another model, with twice the window; /compact; the session resumed, forked
// and taken back. For each request:
//
//   - of what the model was told of the room, no more than the last holds: after "little" comes
//     "again", and only then "little" again;
//   - if "little" holds, it is so: not more than twice as much is left;
//   - it is told just when there is that little left, it does not know, and no room is on its way.
//     Where old outputs may be made short, not told is all right;
//   - the number it is told is what was left;
//   - what the calls of one reply return is no more than there was room for, but for the least
//     each of them gets, unless room is on its way;
//   - no word of the user's is there twice, nor gone but for those taken back;
//   - each call has its result, once.
func TestRemainingWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(60) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				walkRoom(t, seed, func(what string) {
					mu.Lock()
					defer mu.Unlock()
					saw[what]++
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"cut to fit", "the least there is", "little", "little, and it ends", "again", "little again", "on its way", "came to nothing", "summary", "resumed", "forked", "taken back"} {
		if saw[what] < 3 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkRoom(t *testing.T, seed uint64, saw func(string)) {
	r := rand.New(rand.NewPCG(seed, 106))
	home := t.TempDir()
	v := newSlow(t, rand.New(rand.NewPCG(seed, 107)), []int{0, 4, 10}[seed%3])
	page := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "page", Description: "Reads a page.", Parameters: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`)},
		func(_ context.Context, a struct{ N int }) (string, error) {
			return strings.Repeat("七盒龙井在二号柜\n", a.N), nil
		})
	windows := map[string]int64{"gpt-6-luna": 20_000, "gpt-6.2-sol": 40_000}
	var all models.Catalog
	for name, w := range windows {
		one, _ := models.BundledCatalog().Find(name)
		one.ContextWindow, one.MaxContextWindow = w, w
		all.Models = append(all.Models, one)
	}
	cfg := kcodex.Config{Model: v, ModelName: "gpt-6-luna", Catalog: &all, SessionsDir: filepath.Join(home, "sessions"), OutputsDir: filepath.Join(home, "outputs"), Tools: []kcodex.Tool{kcodex.Parallel(page)}}
	shortens, ends, fits := seed%4 == 3, seed%6 == 1, seed%5 != 2
	cfg.Features = map[string]bool{"token_budget": true, "shortened_outputs": shortens, "auto_compaction": !ends, "fitted_outputs": fits}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	t.Cleanup(func() { v.wanted(true) })
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	name := "gpt-6-luna"
	var log, words []string
	var past [][]string // the user's words before each turn
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("seed %d: %s\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"))
	}
	pending := false  // a summary is being written
	low := false      // it was told that little is left, and that holds
	room := int64(-1) // for what the calls of this reply return; -1: it is not held to that
	at := 0           // how many items the request before had
	began := 0        // which of the user's words the last summary had

	check := func(e kcodex.RequestSent) {
		t.Helper()
		is := e.Input
		if err := modeltest.PairingError(is); err != nil {
			fail("%v", err)
		}
		// What it was told of the room, and how much of that is new.
		var told []int64
		var kinds []fragment.Kind
		where := []int{}
		for i := range is {
			for _, k := range []fragment.Kind{fragment.ContextReminder, fragment.ContextRoom} {
				for body := range fragment.Said(is[i:i+1], k) {
					_, body, _ = strings.Cut(body, "bout ")
					body, _, _ = strings.Cut(body, " tokens")
					n, err := strconv.ParseInt(strings.ReplaceAll(body, ",", ""), 10, 64)
					if err != nil {
						fail("%v", err)
					}
					told, kinds, where = append(told, n), append(kinds, k), append(where, i)
				}
			}
		}
		for i, k := range kinds {
			if (k == fragment.ContextReminder) != (i%2 == 0) {
				fail("it is told %q", kinds)
			}
		}
		from := len(is) // what was put in just before this went out
		for from > 0 && (is[from-1].Role == "developer" || is[from-1].Type == "configuration_update") {
			from--
		}
		line, little := windows[name]*9/10, int64(6_144)
		if ends {
			line = windows[name] * 95 / 100
		}
		little = min(little, line/8)
		left := max(line-e.Context.Total(), 0) // with it in the conversation
		before := left + tokencount.Items(is[from:])
		last := len(told) - 1
		isNew := last >= 0 && where[last] >= from
		holds := last >= 0 && kinds[last] == fragment.ContextReminder
		low = holds
		if e.Remaining.Tokens != left || !e.Remaining.Known {
			fail("the program is told that %+v remain, and it is %d", e.Remaining, left)
		}
		switch {
		case isNew && (told[last] > before || told[last] < left-100):
			fail("it is told %d, and it was between %d and %d", told[last], left, before)
		case holds && isNew && (left > little || pending):
			fail("it is told that %d are left, little is %d, and a summary is on its way: %v", told[last], little, pending)
		case holds && !isNew && left > 2*little:
			fail("it was told that %d are left, and now it is %d", told[last], left)
		case !holds && before <= little && !pending && !shortens:
			fail("%d are left, and it is not told", before)
		}
		if isNew {
			what := "again"
			if holds {
				if what = "little"; last > 0 {
					what = "little again"
				} else if ends {
					what = "little, and it ends"
				}
			}
			saw(what)
			log = append(log, fmt.Sprintf("    told: %s, %d", what, told[last]))
		} else if !holds && pending && before <= little {
			saw("on its way")
		}
		if room >= 0 && at < from {
			calls, got := int64(0), int64(0)
			for _, it := range is[at:from] {
				if it.IsToolOutput() {
					calls, got = calls+1, got+tokencount.Item(it)
				}
			}
			if got > room+calls*1_300 { // with what is said of the cut, and where the rest is
				fail("there was room for %d, and %d calls returned %d", room, calls, got)
			}
			if got > room {
				saw("the least there is")
			}
		}
		room, at = -1, len(is)
		if fits && !pending && !shortens {
			room = left
		}
		// The user's words.
		var there []string
		for _, it := range is {
			if it.Role == "user" && strings.HasPrefix(it.Content[0].Text, "page") {
				_, mark, _ := strings.Cut(it.Content[0].Text, "\n\n")
				there = append(there, mark)
			}
		}
		if len(there) > len(words) || !slices.Equal(there, words[len(words)-len(there):]) || len(there) < len(words)-began {
			fail("the user said %q, and there is %q", words, there)
		}
	}

	// does has the session do something, and checks each request of it.
	does := func(do func(func(kcodex.Event)) error) error {
		return do(func(ev kcodex.Event) {
			switch ev := ev.(type) {
			case kcodex.CompactingAhead:
				pending = true
			case kcodex.Compacting:
				v.wanted(true) // the turn waits for it
			case kcodex.OutputCut:
				if ev.ToFit {
					saw("cut to fit")
				}
			case kcodex.AheadDropped:
				pending = false
				saw("came to nothing")
			case kcodex.Compacted:
				v.wanted(false)
				pending, began, room = false, len(words), -1
				saw("summary")
			case kcodex.RequestSent:
				if v.let(false); !toSumUp(ev.Input) {
					check(ev)
				}
			}
		})
	}
	n := 0
	for step := range 24 {
		by := r.IntN(12)
		if low && r.IntN(3) == 0 {
			by = 7 // else it is soon made short, and that is that
		}
		switch {
		case by < 7:
			var lines []string
			for range 1 + r.IntN(7) {
				line := fmt.Sprintf(`page {"n":%d}`, 1+r.IntN(260))
				for r.IntN(5) == 0 {
					line += fmt.Sprintf(` + page {"n":%d}`, 1+r.IntN(260))
				}
				if r.IntN(12) == 0 {
					line = `page {"n":4000}`
				}
				lines = append(lines, line)
			}
			n++
			past = append(past, slices.Clone(words))
			words = append(words, fmt.Sprintf("第 %d 句", n))
			log = append(log, fmt.Sprintf("%d: %q", step, lines))
			if err := does(func(hear func(kcodex.Event)) error {
				_, err := s.Run(t.Context(), strings.Join(lines, "\n")+"\n\n"+words[len(words)-1], hear)
				return err
			}); ends && err != nil && strings.Contains(err.Error(), "make it short") { // for the model with the smaller window
				log = append(log, "    it does not fit") // and what the user said is there all the same
			} else if err != nil {
				fail("%v", err)
			}
			if r.IntN(2) == 0 {
				v.let(true)
			}
		case by == 7 || by == 8:
			if name = []string{"gpt-6-luna", "gpt-6.2-sol"}[r.IntN(2)]; low {
				name = "gpt-6.2-sol"
			}
			log = append(log, fmt.Sprintf("%d: the model is %s", step, name))
			if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(name)}); err != nil {
				fail("%v", err)
			}
		case by == 9:
			log = append(log, fmt.Sprintf("%d: made short", step))
			v.wanted(true)
			err := does(func(hear func(kcodex.Event)) error { _, err := s.Compact(t.Context(), "", hear); return err })
			v.wanted(false)
			if err != nil && !errors.Is(err, kcodex.ErrNotShorter) && !errors.Is(err, kcodex.ErrNothingToCompact) {
				fail("%v", err)
			}
			past = append(past, slices.Clone(words)) // it was a turn, whatever came of it
		case by == 10 && len(past) > 0:
			next, what := a.ResumeID, "resumed"
			if r.IntN(2) == 0 {
				what = "forked"
				next = func(ctx context.Context, id string) (*kcodex.Session, error) {
					return a.Fork(ctx, id, kcodex.ForkParams{})
				}
			}
			log = append(log, fmt.Sprintf("%d: %s", step, what))
			saw(what)
			if err := s.Close(); err != nil {
				fail("%v", err)
			}
			if s, err = next(t.Context(), s.ID()); err != nil {
				fail("%v", err)
			}
			pending, name = false, s.Model().Slug
		case by == 11 && len(past) > 1:
			log = append(log, fmt.Sprintf("%d: taken back", step))
			saw("taken back")
			words, past = past[len(past)-1], past[:len(past)-1]
			if s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}); err != nil {
				fail("%v", err)
			}
			pending, name, began = false, s.Model().Slug, min(began, len(words))
		}
	}
}

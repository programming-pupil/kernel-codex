//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 100.

// looker is puppet, and does more: "find x"; "fruit.x {}", a tool in a namespace; and "look
// at x", with a list at the same time.
func looker(n int, p model.Prompt) modeltest.Reply {
	r := puppet(n, p)
	last := p.Input[len(p.Input)-1]
	if last.Role != "user" || !userinput.ByUser(last) {
		return r
	}
	text := last.Content[0].Text
	if what, ok := strings.CutPrefix(text, "find "); ok {
		return modeltest.Calls(modeltest.ToolSearchCall(fmt.Sprintf("call_%d", n), fmt.Sprintf(`{"query":%q}`, what)))
	}
	if what, ok := strings.CutPrefix(text, "look at "); ok {
		return modeltest.Calls(modeltest.Call(fmt.Sprintf("call_%d", n), "view_image", fmt.Sprintf(`{"path":%q}`, what)),
			modeltest.Call(fmt.Sprintf("call_%d_2", n), "list", fmt.Sprintf(`{"of":%q}`, what)))
	}
	if name, ok := strings.CutPrefix(text, "fruit."); ok {
		c := modeltest.Call(fmt.Sprintf("call_%d", n), strings.TrimSuffix(name, " {}"), "{}")
		c.Namespace = "fruit"
		return modeltest.Calls(c)
	}
	return r
}

// hoard is what the test knows the model was given in a conversation; of each the latest
// is the last.
type hoard struct {
	outputs  []string // the files of saved outputs
	pictures []string // paths
	found    []string // the tools that searches gave it
	called   []string // those it called itself
	used     []string // and those with the ones that its scripts called
	brought  map[string]string
}

func (h hoard) clone() hoard {
	return hoard{slices.Clone(h.outputs), slices.Clone(h.pictures), slices.Clone(h.found), slices.Clone(h.called), slices.Clone(h.used), maps.Clone(h.brought)}
}

func latest(list []string, s string) []string {
	return append(slices.DeleteFunc(list, func(o string) bool { return o == s }), s)
}

// TestHadWalk goes about at random with all that a model can be given: outputs too long to
// read, pictures, tools to look for, what the program brings. Files are deleted, tools taken
// back; the conversation is made short, when the user wants it or in the middle of a turn;
// the session is resumed, forked, taken back a turn. Each time it was made short, the model
// has all of that still: in its conversation, or where it is, and then the file is there.
// Or there was no room, for what the program told it: then the client is told which.
// It is told of each once, and of nothing it never had. All else the next request starts
// with what the model was sent before.
func TestHadWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(30) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				walkHad(t, seed, func(what string, n int) {
					mu.Lock()
					defer mu.Unlock()
					saw[what] += n
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"made short", "made short within a turn", "outputs", "pictures", "a picture nobody looked at", "tools found", "tools in scripts", "brought", "lost", "gone"} {
		if saw[what] < 5 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkHad(t *testing.T, seed uint64, saw func(string, int)) {
	r := rand.New(rand.NewPCG(seed, 100))
	fruit := []string{"apple", "pear", "plum", "fig", "lime"}
	basket := func(names []string) []kcodex.DynamicTool {
		var ts []kcodex.DynamicTool
		for _, n := range names {
			f := kcodex.DynamicFunction(n, "Counts each "+n+".", `{"type":"object","properties":{}}`)
			f.DeferLoading = true
			ts = append(ts, f)
		}
		if len(ts) == 0 {
			return nil
		}
		return []kcodex.DynamicTool{kcodex.DynamicNamespace("fruit", "Fruit.", ts...)}
	}
	window := []int64{14_000, 40_000, 100_000}[seed%3]
	home, m, a := hoarder(t, func(c *kcodex.Config) {
		c.Model.(*noting).Model = modeltest.NewFunc(t, looker)
		c.ToolSearchFrom, c.RunDynamicTool = 1, ranIt
		c.ModelOverrides.ContextWindow = window
		c.Features = map[string]bool{"shortened_outputs": false, // Lesson 101: what was sent once is not the same then
			"async_compaction": false} // Lesson 104: the summary is asked for, and the next request is the one that has it
	})
	for i := range 8 {
		if err := os.WriteFile(filepath.Join(home, fmt.Sprintf("%d.png", i)), gray(t, 8, 8), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	has := slices.Clone(fruit) // the tools there are
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: basket(has)})
	if err != nil {
		t.Fatal(err)
	}
	h := hoard{brought: map[string]string{}}
	type then struct{ h, told hoard }
	var past []then            // before each turn
	known := map[string]bool{} // the calls whose outputs were seen to
	var log []string
	var before []codexapi.Item // what the next request starts with; nil: another
	var told hoard             // since it was made short last: what it was told where to find
	fail := func(format string, args ...any) {
		t.Helper()
		var in []string
		for _, it := range m.now() {
			in = append(in, short(it))
		}
		t.Fatalf("seed %d: %s\n%s\nthe model reads\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"), strings.Join(in, "\n"))
	}
	there := func(paths []string) (left []string) {
		for _, p := range paths {
			if _, err := os.Stat(filepath.Join(home, strings.TrimPrefix(p, home))); err == nil {
				left = append(left, p)
			}
		}
		return left
	}
	given := func(in []codexapi.Item) (names []string) { // the tools it has found
		for _, it := range in {
			for _, lt := range it.LoadedTools() {
				for _, n := range lt.QualifiedNames() {
					names = append(names, strings.TrimPrefix(n, "fruit."))
				}
			}
		}
		return names
	}
	// shortened is what h is once the conversation is short: in is its start, lost what the
	// client is told there was no room for, and again the key the turn itself brings.
	shortened := func(in []codexapi.Item, lost []string, again string) {
		t.Helper()
		var seen []string
		keys := map[string]string{}
		in = in[:fragment.Last(in, fragment.ConversationSummary)]
		found := given(in)
		for i, it := range in {
			for _, p := range it.Content {
				seen = append(seen, userinput.LabelPath(p))
			}
			if it.IsToolOutput() && it.Result().HasImage() {
				var args struct{ Path, Code string }
				_ = json.Unmarshal([]byte(in[i-1].Arguments), &args)
				_, code, _ := strings.Cut(args.Code, `path: "`)
				code, _, _ = strings.Cut(code, `"`)
				seen = append(seen, args.Path+code)
				saw("a picture nobody looked at", 1)
			}
			if key, ok := fragment.HostKey(it); ok {
				keys[key] = fragment.HostText(it)
			}
		}
		if len(lost) > 0 && window > 14_000 {
			fail("no room for %q", lost)
		}
		for key := range h.brought { // what is told again after the summary is not lost
			if _, ok := keys[key]; ok == slices.Contains(lost, key) && (ok || key != again) {
				fail("it has %q of what the program told it, and what is lost is %q", keys, lost)
			} else if !ok {
				delete(h.brought, key)
			}
		}
		if !maps.Equal(keys, h.brought) {
			fail("the program told it %q, and it has %q", h.brought, keys)
		}
		saw("lost", len(lost))
		saw("brought", len(keys))
		no := func(names []string) func(string) bool {
			return func(n string) bool { return !slices.Contains(names, n) }
		}
		want := slices.DeleteFunc(slices.DeleteFunc(slices.Sorted(slices.Values(h.called)), no(h.found)), no(has))
		slices.Sort(found)
		if !slices.Equal(found, want) {
			fail("it found and called %q, and has %q", want, found)
		}
		saw("tools found", len(found))
		h.found, h.called = found, found
		h.used = slices.DeleteFunc(h.used, no(has))
		scripts := slices.DeleteFunc(slices.Clone(h.used), func(n string) bool { return slices.Contains(found, n) })

		var stay []string
		h.outputs = there(h.outputs)
		h.outputs = h.outputs[max(0, len(h.outputs)-5):]
		told = hoard{outputs: slices.Clone(h.outputs), used: scripts}
		for _, p := range h.pictures {
			if slices.Contains(seen, p) {
				stay = append(stay, p)
			} else if len(there([]string{p})) > 0 {
				told.pictures = append(told.pictures, p)
			}
		}
		told.pictures = told.pictures[max(0, len(told.pictures)-5):]
		h.pictures = append(slices.Clone(told.pictures), stay...)
		saw("outputs", len(told.outputs))
		saw("pictures", len(told.pictures))
		saw("tools in scripts", len(told.used))
	}

	for step := range 26 {
		in, change, key := kcodex.Input{}, func() {}, ""
		words := func(format string, args ...any) { in = append(in, kcodex.InputText(fmt.Sprintf(format, args...))) }
		n := r.IntN(8)
		one := fruit[r.IntN(len(fruit))]
		by := r.IntN(24)
		if step == 0 {
			by = -1
		}
		switch {
		case by < 0:
			words("say 0")
		case by <= 1:
			words(`list {"of":"%d"}`, step)
		case by == 2:
			words(`exec {"code":"text(await tools.list({of: \"%d\"}));"}`, step)
		case by == 3:
			words("look at %d.png", n)
			change = func() { h.pictures = latest(h.pictures, fmt.Sprintf("%d.png", n)) }
		case by == 4:
			words(`view_image {"path":"%d.png"}`, n)
			change = func() { h.pictures = latest(h.pictures, fmt.Sprintf("%d.png", n)) }
		case by == 5:
			words(`exec {"code":"image(await tools.view_image({path: \"%d.png\"}));"}`, n)
			change = func() { h.pictures = latest(h.pictures, fmt.Sprintf("%d.png", n)) }
		case by == 6 || by == 7:
			words("find %s", one)
		case by == 8 || by == 9:
			loaded := slices.DeleteFunc(given(m.now()), func(n string) bool { return !slices.Contains(has, n) })
			if len(loaded) == 0 {
				continue
			}
			one = loaded[r.IntN(len(loaded))]
			words("fruit.%s {}", one)
			change = func() { h.called, h.used = latest(h.called, one), latest(h.used, one) }
		case by == 10 || by == 11:
			words(`exec {"code":"await tools.fruit__%s?.();"}`, one)
			change = func() { h.used = latest(h.used, one) }
		case by == 12 || by > 18:
			key = []string{"open_file", "ticket", "page"}[r.IntN(3)]
			long := fmt.Sprint(step, strings.Repeat(" and it goes on, much the same as before", 95)) // about as long as may be
			c := kcodex.Context{Key: key, Text: []string{"", "a </external_ticket> " + fmt.Sprint(step), long, long}[r.IntN(4)]}
			in = append(in, kcodex.InputContext(c))
			words("say %d", step)
			change = func() {
				if h.brought[key] = c.Text; c.Text == "" {
					delete(h.brought, key)
				}
			}
		case by == 13:
			words("see %d", step)
			in = append(in, kcodex.InputFile(filepath.Join(home, fmt.Sprintf("%d.png", n))), kcodex.InputImage(gray(t, 9, 9)))
			change = func() { h.pictures = latest(h.pictures, filepath.Join(home, fmt.Sprintf("%d.png", n))) }
		case by == 14: // a file goes, or a tool: or it comes back
			if r.IntN(2) == 0 && len(h.outputs) > 0 {
				path := h.outputs[r.IntN(len(h.outputs))]
				log = append(log, fmt.Sprintf("%d: %s is deleted", step, filepath.Base(path)))
				_ = os.Remove(path)
			} else {
				if i := slices.Index(has, one); i >= 0 {
					has = slices.Delete(slices.Clone(has), i, i+1)
				} else {
					has = append(has, one)
				}
				log = append(log, fmt.Sprintf("%d: the tools are %q", step, has))
				if err := s.ReplaceDynamicTools(t.Context(), basket(has)); err != nil {
					fail("%v", err)
				}
			}
			saw("gone", 1)
			continue
		case by <= 16:
			log = append(log, fmt.Sprintf("%d: made short", step))
			past = append(past, then{h.clone(), told})
			c, err := s.Compact(t.Context(), "", nil)
			if errors.Is(err, kcodex.ErrNothingToCompact) || errors.Is(err, kcodex.ErrNotShorter) {
				continue
			} else if err != nil {
				fail("%v", err)
			}
			saw("made short", 1)
			if _, err := s.Run(t.Context(), "say so", nil); err != nil { // and what it is now
				fail("%v", err)
			}
			shortened(m.now(), lostIn(c), "")
			past, before = append(past, then{h.clone(), told}), nil
		case by == 17:
			next, old := a.ResumeID, s
			if r.IntN(2) == 0 {
				next = func(ctx context.Context, id string) (*kcodex.Session, error) {
					return a.Fork(ctx, id, kcodex.ForkParams{})
				}
			}
			log = append(log, fmt.Sprintf("%d: closed, and another", step))
			if err := old.Close(); err != nil {
				fail("%v", err)
			}
			if s, err = next(t.Context(), old.ID()); err != nil {
				fail("%v", err)
			}
			continue
		case by == 18 && len(past) > 1:
			log = append(log, fmt.Sprintf("%d: taken back", step))
			h, told, past = past[len(past)-1].h, past[len(past)-1].told, past[:len(past)-1]
			if s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}); err != nil {
				fail("%v", err)
			}
			if err := s.ReplaceDynamicTools(t.Context(), basket(has)); err != nil {
				fail("%v", err)
			}
			before = nil
			continue
		default:
			words("say %d", step)
		}
		if len(in) > 0 {
			log = append(log, fmt.Sprintf("%d: %s", step, in[len(in)-1].Text))
			past = append(past, then{h.clone(), told})
			sent := len(m.all())
			var phases []engine.Phase // of each time it was made short
			var lost [][]string
			if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, func(ev kcodex.Event) {
				if c, ok := ev.(kcodex.Compacted); ok {
					phases, lost = append(phases, c.Phase), append(lost, lostIn(c))
				}
			}); err != nil {
				fail("%v", err)
			}
			all := m.all()
			var first [][]codexapi.Item // the requests that have a new summary
			for i, req := range all[sent:] {
				if last := req[len(req)-1]; last.Role == "developer" && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
					first = append(first, all[sent+i+1])
				}
			}
			if len(first) != len(phases) {
				fail("made short %d times, and asked %d", len(phases), len(first))
			}
			if first := all[sent]; before != nil && len(phases) == 0 && (len(first) < len(before) || !reflect.DeepEqual(first[:len(before)], before)) {
				fail("the request does not start with the last one")
			}
			if len(phases) > 0 && phases[0] == engine.BeforeTurn {
				saw("made short before a turn", 1)
				shortened(first[0], lost[0], key)
				first, lost = first[1:], lost[1:]
			}
			change()
			for _, n := range given(all[len(all)-1]) {
				h.found = latest(h.found, n)
			}
			for _, req := range all[sent:] {
				for _, it := range req {
					if !it.IsToolOutput() || known[it.CallID] {
						continue
					}
					known[it.CallID] = true
					for _, n := range spill.Notes(it.Result().String()) {
						h.outputs = latest(h.outputs, n.Path)
					}
				}
			}
			for i, req := range first {
				saw("made short within a turn", 1)
				shortened(req, lost[i], "")
			}
		}
		before = m.now()

		// What it is told.
		var paths, pictures, scripts []string
		notes := 0
		for _, it := range before {
			if key, _ := fragment.HostKey(it); key != fragment.HadEarlier {
				continue
			}
			notes++
			for _, l := range strings.Split(fragment.HostText(it), "\n") {
				i := strings.LastIndex(l, `: "`)
				switch {
				case strings.HasPrefix(l, "picture"):
					pictures = append(pictures, strings.Trim(l[i+2:], `"`))
				case strings.HasPrefix(l, "all 3,000 lines of "):
					paths = append(paths, strings.Trim(l[i+2:], `"`))
				case strings.HasPrefix(l, "tools.fruit__"):
					name, _, _ := strings.Cut(strings.TrimPrefix(l, "tools.fruit__"), "(")
					scripts = append(scripts, name)
				}
			}
		}
		if fragment.Last(before, fragment.ConversationSummary) < 0 {
			told = hoard{}
		}
		if notes > 1 || !slices.Equal(paths, told.outputs) || !slices.Equal(pictures, told.pictures) || !slices.Equal(scripts, told.used) {
			fail("%d notes, of\n%q\n%q\n%q\nwant\n%q\n%q\n%q", notes, paths, pictures, scripts, told.outputs, told.pictures, told.used)
		}
	}
}

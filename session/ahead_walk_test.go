package session

import (
	"bytes"
	"context"
	"fmt"
	"iter"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// scribe is a server that takes its time. All that is said has a mark in it, and what it writes
// down of a conversation, or makes of it, has each mark that it read: so where one is, is where
// what it stands for is.
type scribe struct {
	t       *testing.T
	mu      sync.Mutex
	r       *rand.Rand
	marks   []string
	n       int
	flying  int  // how many requests are under way
	beside  int  // of those, on the side
	asides  int  // how many there were of those sent on the side that were taken
	open    int  // how many ways there are to the side that nobody has let go of
	fails   bool // some of those fail
	shorten bool // outputs have no marks, for they do not stay
	// of is the session it is asked by. What a request on the side has after what its summary is
	// of, the answer with which the turn ended, say, is to stay (Lesson 105).
	of *Session
	// shelf is what it has in its cache, and sees what is asked of it; nil: it has none. Lesson 105.
	shelf *shelf
	calm  int // how many times in a row the file was not read
}

// calmly is that the file need not be read after a turn with evs. To read it takes longer than all
// else in a walk, the more so the further it goes. So it is read after a turn that was stopped, which
// may have written half of what is in memory; after every fourth one, or second one if the
// conversation is another since; when the session is closed, and at the end. In between, what is
// wrong in it stays wrong: nothing is written twice. calm counts what went by unread. Lesson 107.
func calmly(evs []Event, stopped bool, calm *int) bool {
	*calm++
	for _, ev := range evs {
		te, _ := ev.Msg.(TurnEvent)
		switch te.Event.(type) {
		case engine.Compacted, engine.Shortened:
			*calm++
		}
	}
	if stopped || *calm > 3 {
		*calm = 0
	}
	return *calm > 0
}

// onTheSide is v for what is sent beside the turn's requests.
type onTheSide struct{ v *scribe }

func (v *scribe) Aside() (model.Model, func()) {
	add := func(n int) {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.open += n
	}
	add(1)
	return onTheSide{v}, func() { add(-1) }
}

func (o onTheSide) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if !asksToSum(p) && !modeltest.Triggered(p.Input) {
		o.v.t.Errorf("sent on the side: %q", describeItems(p.Input))
	}
	return o.v.stream(ctx, p, true)
}

func (v *scribe) is(s *Session) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.of = s
}

func (v *scribe) mark(kind string) string {
	v.n++
	m := fmt.Sprintf("[%s %d]", kind, v.n)
	v.marks = append(v.marks, m)
	return m
}

func (v *scribe) lookup(name string) models.Info {
	if v.shelf != nil {
		return v.shelf.lookup(name)
	}
	m := models.Info{Slug: name, ContextWindow: 20_000, EffectiveContextWindowPercent: 95, CompHash: "x"}
	switch name {
	case "b":
		m.ContextWindow = 14_000
	case "c":
		m.ContextWindow, m.CompHash = 30_000, "y"
	}
	return m
}

func (v *scribe) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	return v.stream(ctx, p, false)
}

// stream answers after some seconds, unless ctx ends before.
func (v *scribe) stream(ctx context.Context, p model.Prompt, aside bool) (model.Stream, error) {
	if err := modeltest.PairingError(p.Input); err != nil {
		v.t.Errorf("to %s: %v", p.Model, err)
	}
	had := 0
	v.mu.Lock()
	old := p.Input
	if aside {
		a := &v.of.ahead
		a.mu.Lock()
		if old = old[:len(old)-1]; compact.Open(old) {
			v.t.Errorf("a summary is asked for, and the last thing there is what the user said: %q", describeItems(old))
		}
		if a.job != nil {
			old = old[:a.job.n]
		}
		a.mu.Unlock()
	}
	v.mu.Unlock()
	if v.shelf != nil {
		had = v.shelf.ask(p, old, aside)
	}
	v.mu.Lock()
	v.flying++
	wait := time.Duration(1+v.r.IntN(3)) * time.Second
	if aside {
		v.asides++
		v.beside++
		wait = time.Duration(1+v.r.IntN(30)) * time.Second
	}
	if v.flying > 2 || v.beside > 1 {
		v.t.Errorf("%d requests are under way, %d of them on the side", v.flying, v.beside)
	}
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.flying--; aside {
			v.beside--
		}
	}()
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return modeltest.NewFunc(v.t, func(int, model.Prompt) modeltest.Reply {
		r := v.reply(p, old, aside)
		if v.shelf != nil {
			r = found(r, had)
		}
		return r
	}).Stream(ctx, p)
}

func (v *scribe) reply(p model.Prompt, old []codexapi.Item, aside bool) modeltest.Reply {
	v.mu.Lock()
	defer v.mu.Unlock()
	size := int(tokencount.Items(p.Input) + tokencount.Tools(p.Tools))
	if aside && v.fails {
		switch v.r.IntN(6) {
		case 0:
			v.asides-- // the server did not take it up
			return modeltest.Fail(&codexapi.APIError{StatusCode: 500, Message: "down"})
		case 1:
			return withUsage(modeltest.Calls(modeltest.Call("call_x", "lookup", `{}`)), size)
		case 2:
			return withUsage(modeltest.Answer(aSummary+strings.Join(marksIn(old), "")+strings.Repeat("改 main.go。", 6_000)), size)
		}
	}
	if modeltest.Triggered(p.Input) {
		return withUsage(modeltest.Items(codexapi.Item{Type: "compaction", ID: fmt.Sprint("cmp_", v.n), EncryptedContent: "mine:" + p.Model + ":" + strings.Join(marksIn(old), "")}), size)
	}
	if asksToSum(p) {
		return withUsage(modeltest.Answer(aSummary+strings.Join(marksIn(old), "")), size)
	}
	items := []codexapi.Item{{Type: "reasoning", ID: fmt.Sprint("rs_", v.n), EncryptedContent: strings.Repeat("A", 200)}}
	if v.r.IntN(4) == 0 {
		return withUsage(modeltest.Items(append(items, modeltest.Message("final_answer", v.mark("answer")))...), size)
	}
	for range 1 + v.r.IntN(2) {
		m := v.mark("call")
		items = append(items, modeltest.Call(fmt.Sprint("call_", v.n), "lookup", fmt.Sprintf(`{"q":%q}`, m)))
	}
	return withUsage(modeltest.Items(items...), size)
}

// marksIn are the marks in items, each once.
func marksIn(items []codexapi.Item) (out []string) {
	for m := range marksOf(items) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// marksOf goes over the marks in items, as often as they are there.
func marksOf(items []codexapi.Item) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, it := range items {
			for text := inShortAll([]codexapi.Item{it}) + it.EncryptedContent; ; {
				i := strings.IndexByte(text, '[')
				if i < 0 {
					break
				}
				text = text[i:]
				j := strings.IndexByte(text, ']')
				if !yield(text[:j+1]) {
					return
				}
				text = text[j+1:]
			}
		}
	}
}

// keeps checks that nothing is lost of what was said in s, or there twice, after evs: that each
// mark is in the conversation or was read by whoever made it short; and, but not each time (calmly),
// that the file at path has the same. stop: the turn was stopped.
func (v *scribe) keeps(t *testing.T, s *Session, path string, evs []Event, stop bool) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	if stop { // what came in as it was may have been lost
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		v.marks = slices.DeleteFunc(v.marks, func(m string) bool { return !bytes.Contains(b, []byte(m)) })
	}
	if !calmly(evs, stop, &v.calm) {
		v.filed(t, s, path)
	}
	items := s.history.ForPrompt()
	if err := modeltest.PairingError(items); err != nil {
		t.Error(err)
	}
	i := compact.Last(items)
	if i < 0 {
		return
	}
	made, rest := marksIn(items[i:i+1]), marksOf(slices.Concat(items[:i], items[i+1:]))
	there := map[string]int{}
	for m := range rest {
		there[m]++
	}
	for _, m := range v.marks {
		in := slices.Contains(made, m)
		switch n := there[m]; {
		case n == 0 && !in:
			t.Errorf("%s is lost: %q", m, happened(evs))
		case n > 1, n == 1 && in && !strings.HasPrefix(m, "[user"):
			t.Errorf("%s is there twice: %q", m, happened(evs))
		}
	}
}

// filed checks that the file at path has what s has in memory.
func (v *scribe) filed(t *testing.T, s *Session, path string) {
	t.Helper()
	items := s.history.ForPrompt()
	if _, saved := fromFile(t, path); saved != onFile(t, items) {
		t.Fatalf("the file has\n%.3000s\nwant\n%.3000s", saved, onFile(t, items))
	}
}

// TestAheadWalk: a session goes on for many turns, on three models, made short by the server or
// the model, with the summary written on the side while it works: which takes a second, or half a
// minute, or fails. The user stops turns, says something meanwhile, asks for a summary, goes away
// for an hour, closes the session and opens it again. Whatever comes of it,
//
//   - all that was said and done is in the conversation, or was read by whoever made it short;
//   - and not in both: what came after what was summed up is there once;
//   - each call has its output, and no output is alone;
//   - there is one on the side at a time, and one for each time the conversation was made short;
//   - each of them is paid for, whether it was put to use or not;
//   - the file has what the session has; and once the session is closed, nothing is under way.
func TestAheadWalk(t *testing.T) {
	var put, waited, dropped, begun, stopped atomic.Int64
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(48) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					r := rand.New(rand.NewPCG(seed, 104))
					v := &scribe{t: t, r: rand.New(rand.NewPCG(seed, 1040)), fails: seed%2 == 1, shorten: seed%3 == 0}
					on, outputs := "a", filepath.Join(t.TempDir(), "tool_outputs")
					make := func() Config {
						cfg := config(v)
						cfg.ID = "019b4a2e-0000-7000-8000-000000000038" // the file's
						cfg.Engine.ModelName, cfg.Lookup = on, v.lookup
						cfg.Engine.RunTool = func(ctx context.Context, _ codexapi.Item) string {
							v.mu.Lock()
							wait, n, m := time.Duration(v.r.IntN(2_000))*time.Millisecond, v.r.IntN(3_000), ""
							v.mu.Unlock()
							select {
							case <-time.After(wait):
							case <-ctx.Done():
								return ""
							}
							v.mu.Lock()
							defer v.mu.Unlock()
							if !v.shorten && ctx.Err() == nil {
								m = v.mark("output")
							}
							return m + lines(n)
						}
						cfg.AutoCompact.Ahead = compact.AheadPercent
						if seed%4 < 2 {
							cfg.CompactBy = compact.ByServer
						}
						cfg.ShortenOutputs, cfg.OutputsDir = v.shorten, outputs
						return cfg
					}
					cfg := make()
					cfg.Rollout = newRollout(t, t.TempDir(), nil)
					path := cfg.Rollout.Path()
					s := Start(t.Context(), cfg)
					v.is(s)
					ahead := map[int64]int{}
					shut := func() {
						v.filed(t, s, path)
						if err := s.ShutdownAndWait(context.Background()); err != nil {
							t.Fatal(err)
						}
						v.mu.Lock()
						defer v.mu.Unlock()
						if v.flying > 0 || v.open > 0 {
							t.Errorf("the session is closed, and %d requests are under way, and %d ways to the side open", v.flying, v.open)
						}
						paid := 0
						for _, what := range paidFor(t, s.id, path) {
							if strings.HasPrefix(what, string(spend.Ahead)) {
								paid++
							}
						}
						if paid != v.asides {
							t.Errorf("%d were sent on the side, and %d paid for", v.asides, paid)
						}
						clear(ahead)
					}
					defer shut()
					check := func(evs []Event, stop bool) {
						t.Helper()
						window := s.window // counted back
						for _, ev := range slices.Backward(evs) {
							te, _ := ev.Msg.(TurnEvent)
							switch e := te.Event.(type) {
							case engine.Compacted:
								if window--; e.Ahead != nil {
									put.Add(1)
									if e.Ahead.Waited > 0 {
										waited.Add(1)
									}
								}
							case engine.CompactingAhead:
								begun.Add(1)
								if ahead[window]++; ahead[window] > 1 {
									t.Errorf("a second one is begun for window %d", window)
								}
							case engine.AheadDropped:
								dropped.Add(1)
							}
						}
						v.keeps(t, s, path, evs, stop)
					}
					turn := func(stop, steer bool) {
						v.mu.Lock()
						m := v.mark("user")
						v.mu.Unlock()
						start, err := s.StartTurn(context.Background(), m)
						if err != nil {
							t.Fatal(err)
						}
						if stop || steer {
							time.Sleep(time.Duration(r.IntN(20_000)) * time.Millisecond)
						}
						if steer {
							v.mu.Lock()
							m := v.mark("user")
							v.mu.Unlock()
							if st, err := s.Steer(context.Background(), m, start.TurnID); err != nil || st.TurnID == "" {
								v.mu.Lock()
								v.marks = slices.DeleteFunc(v.marks, func(o string) bool { return o == m }) // the turn was over
								v.mu.Unlock()
							}
						}
						if stop {
							stopped.Add(1)
							submit(t, s, Interrupt{})
						}
						evs := toEnd(t, s, start.TurnID)
						if done := ended(evs); done.Err != nil && !stop {
							t.Errorf("%v: %q", done.Err, happened(evs))
						}
						check(evs, stop)
					}
					turn(false, false) // there is a file from here on
					for range 25 {
						switch r.IntN(10) {
						case 0:
							on = []string{"a", "b", "c"}[r.IntN(3)]
							switchTo(t, s, on)
						case 1:
							keep := ""
							if r.IntN(2) == 0 {
								keep = "别的都不要"
							}
							evs, _ := compactNow(t, s, keep)
							check(evs, false)
						case 2:
							time.Sleep(time.Hour)
						case 3:
							shut()
							cfg := make()
							s, _ = resume(t, path, cfg)
							v.is(s)
						}
						turn(r.IntN(6) == 0, r.IntN(4) == 0)
					}
				})
			})
		}
	})
	t.Logf("%d begun, %d put in, %d of them waited for, %d dropped; %d turns stopped", begun.Load(), put.Load(), waited.Load(), dropped.Load(), stopped.Load())
	if begun.Load() < 200 || put.Load() < 100 || waited.Load() < 10 || dropped.Load() < 20 {
		t.Error("the walks go nowhere near")
	}
}

package session

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
)

// jumpy is a scribe that asks for a new window every now and then, and keeps its own books of what
// is to be in it. It goes by the marks alone, and not by what kcodex says it did.
type jumpy struct {
	*scribe
	// gone are the marks left behind with a window: they are to be nowhere any more. stood are
	// the answers that only a summary has: they go with it.
	gone, stood map[string]bool
	ask         *wantsNew // the new window its last reply asked for
	windows     int       // how many there were that way
}

type wantsNew struct {
	id, turn string
	at       int // the marks up to here were there before the reply
}

// numberOf is the n in "[kind n]".
func numberOf(mark string) (n int) {
	_, _ = fmt.Sscanf(mark[strings.IndexByte(mark, ' ')+1:], "%d]", &n)
	return n
}

// leave: a new window was started, and the marks up to at were there before.
func (j *jumpy) leave(at int) {
	for _, m := range j.marks {
		switch {
		case numberOf(m) > at, strings.HasPrefix(m, "[user"), strings.HasPrefix(m, "[answer") && !j.stood[m]:
		default:
			j.gone[m] = true
		}
	}
}

// asks: its last reply asked for a new window, and there was none yet that it knows of.
func (j *jumpy) asks() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.ask != nil
}

// sees goes through items, which the model reads next, or would, in the turn.
func (j *jumpy) sees(items []codexapi.Item, turn string) {
	for i, it := range items {
		if k, _ := fragment.KindOf(it); k == fragment.ConversationSummary || it.IsSealed() {
			for m := range marksOf(items[i : i+1]) {
				if strings.HasPrefix(m, "[answer") {
					j.stood[m] = true
				}
			}
		}
	}
	if a := j.ask; a != nil {
		at := slices.IndexFunc(items, func(it codexapi.Item) bool { return it.IsToolOutput() && it.CallID == a.id })
		wants := at >= 0 && items[at].Output == tools.NewContextStarts && turn == a.turn
		has := at >= 0 && fragment.Last(items, fragment.NewWindow) > at
		switch {
		case has && !wants:
			j.t.Errorf("a new window, which %s did not get, or in a turn that is over", a.id)
		case has:
			j.leave(a.at)
			j.windows++
			j.ask = nil
		case wants:
			j.t.Errorf("no new window, and %s has asked for one: %q", a.id, describeItems(items))
		}
	}
	for m := range marksOf(items) {
		if j.gone[m] {
			j.t.Errorf("%s was left behind, and is there: %q", m, describeItems(items))
		}
	}
}

func (j *jumpy) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if asksToSum(p) || modeltest.Triggered(p.Input) {
		return j.scribe.Stream(ctx, p)
	}
	if err := modeltest.PairingError(p.Input); err != nil {
		j.t.Errorf("to %s: %v", p.Model, err)
	}
	j.mu.Lock()
	j.sees(p.Input, p.Meta.TurnID)
	j.ask = nil
	wait := time.Duration(1+j.r.IntN(3)) * time.Second
	j.mu.Unlock()
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return modeltest.NewFunc(j.t, func(int, model.Prompt) modeltest.Reply { return j.next(p) }).Stream(ctx, p)
}

func (j *jumpy) next(p model.Prompt) modeltest.Reply {
	j.mu.Lock()
	defer j.mu.Unlock()
	size, at := int(tokencount.Items(p.Input)+tokencount.Tools(p.Tools)), j.n
	items := []codexapi.Item{{Type: "reasoning", ID: fmt.Sprint("rs_", j.n), EncryptedContent: strings.Repeat("A", 200)}}
	if j.r.IntN(4) == 0 {
		return withUsage(modeltest.Items(append(items, modeltest.Message("final_answer", j.mark("answer")))...), size)
	}
	if j.r.IntN(3) == 0 {
		items = append(items, modeltest.Message("commentary", j.mark("word")))
	}
	anew, calls := j.r.IntN(5) == 0, []codexapi.Item(nil)
	for range 1 + j.r.IntN(2) {
		if anew && j.r.IntN(3) == 0 {
			continue // it asks for that alone, maybe
		}
		m := j.mark("call")
		calls = append(calls, modeltest.Call(fmt.Sprint("call_", j.n), "lookup", fmt.Sprintf(`{"q":%q}`, m)))
	}
	if anew {
		m := j.mark("note")
		id := fmt.Sprint("call_", j.n)
		calls = slices.Insert(calls, j.r.IntN(len(calls)+1), newWindow(id, m))
		j.ask = &wantsNew{id: id, turn: p.Meta.TurnID, at: at}
	}
	return withUsage(modeltest.Items(append(items, calls...)...), size)
}

// TestNewWindowWalk: a session goes on for many turns, and the model asks for a new window now
// and then, alone or among other calls, or the user starts one. All that happens elsewhere happens
// here, too: turns are stopped, or put away and gone on with in another process; the user says
// something meanwhile, has the conversation summed up, takes another model, comes back after an
// hour; it gets too long, a summary of it is being written on the side; the session is closed
// and opened again. Whatever comes of it,
//
//   - what was done before is not in the new window, nor in any request after that;
//   - what the user said is, and the answers they got, once each, and so is all of the reply that
//     asked for it, with what its calls returned;
//   - there is one if the model asked for it and was not refused, in that turn, at once; and none
//     that nobody asked for;
//   - each call has its output, and what was sent on the side is paid for;
//   - the file has what the session has, and, cut before any turn, what the session had then.
func TestNewWindowWalk(t *testing.T) {
	var asked, refused, started, byUser, stopped, away, dues, summed, cut atomic.Int64
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(20) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					r := rand.New(rand.NewPCG(seed, 107))
					j := &jumpy{scribe: &scribe{t: t, r: rand.New(rand.NewPCG(seed, 1070)), fails: seed%2 == 1}, gone: map[string]bool{}, stood: map[string]bool{}}
					on, reg := "a", tools.MustRegistry(tools.NewContext())
					make := func() Config {
						cfg := config(j)
						cfg.ID = "019b4a2e-0000-7000-8000-000000000038" // the file's
						cfg.Engine.ModelName, cfg.Lookup = on, j.lookup
						cfg.Engine.Tools = []codexapi.Tool{lookup, tools.NewContext().Spec()}
						cfg.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
							if call.Name == tools.NewContextName {
								return reg.Run(ctx, call)
							}
							j.mu.Lock()
							wait, n := time.Duration(j.r.IntN(2_000))*time.Millisecond, j.r.IntN(3_000)
							j.mu.Unlock()
							select {
							case <-time.After(wait):
							case <-ctx.Done():
								return ""
							}
							j.mu.Lock()
							defer j.mu.Unlock()
							if ctx.Err() != nil {
								return ""
							}
							return j.mark("output") + lines(n)
						}
						cfg.AutoCompact.Ahead = compact.AheadPercent
						if seed%4 < 2 {
							cfg.CompactBy = compact.ByServer
						}
						return cfg
					}
					cfg := make()
					cfg.Rollout = newRollout(t, t.TempDir(), nil)
					path := cfg.Rollout.Path()
					s := Start(t.Context(), cfg)
					j.is(s)
					was := map[string]string{} // what the session had before each turn
					shut := func() {
						j.filed(t, s, path)
						if err := s.ShutdownAndWait(context.Background()); err != nil {
							t.Fatal(err)
						}
						j.mu.Lock()
						defer j.mu.Unlock()
						paid := 0
						for _, what := range paidFor(t, s.id, path) {
							if strings.HasPrefix(what, string(spend.Ahead)) {
								paid++
							}
						}
						if paid != j.asides || j.flying > 0 || j.open > 0 {
							t.Errorf("%d were sent on the side, and %d paid for; %d under way", j.asides, paid, j.flying)
						}
						saved, err := rollout.Load(path)
						if err != nil {
							t.Fatal(err)
						}
						starts := threadstore.TurnStarts(saved.Lines)
						id := starts[r.IntN(len(starts))].ID
						at, err := threadstore.RollbackCut(saved.Lines, threadstore.RollbackParams{Before: id})
						if err != nil {
							t.Fatal(err)
						}
						saved.Lines = saved.Lines[:at]
						if got := onFile(t, Restore(saved).items); got != was[id] {
							t.Errorf("cut before %s, the file has\n%.2000s\nwant\n%.2000s", id, got, was[id])
						}
						cut.Add(1)
					}
					defer shut()
					check := func(evs []Event, turn string, lost, over bool) {
						t.Helper()
						j.mu.Lock()
						defer j.mu.Unlock()
						items := s.history.ForPrompt()
						if lost { // what came in as it was stopped may have been lost
							b, err := os.ReadFile(path)
							if err != nil {
								t.Fatal(err)
							}
							j.marks = slices.DeleteFunc(j.marks, func(m string) bool { return !bytes.Contains(b, []byte(m)) })
						}
						if !calmly(evs, lost, &j.calm) {
							j.filed(t, s, path)
						}
						model := 0
						for _, e := range of[engine.Compacted](evs) {
							switch {
							case e.New == nil:
								summed.Add(1)
							case e.New.ByUser:
								byUser.Add(1)
								j.leave(j.n)
							default:
								model++
								started.Add(1)
								if !strings.HasPrefix(e.New.Note, "[note ") {
									t.Errorf("it noted %q", e.New.Note)
								}
							}
						}
						for _, e := range of[engine.ToolDone](evs) {
							if e.Call.Name != tools.NewContextName {
								continue
							}
							if asked.Add(1); e.Output != tools.NewContextStarts {
								refused.Add(1)
							}
						}
						var due *wantsNew // the turn was put away before there was one: it goes on with that
						if a := j.ask; a != nil && fragment.Last(items, fragment.NewWindow) < slices.IndexFunc(items, func(it codexapi.Item) bool { return it.IsToolOutput() && it.CallID == a.id }) {
							if j.ask = nil; !over {
								due = a
								dues.Add(1)
							}
						}
						j.sees(items, turn)
						if due != nil {
							j.ask = due
						}
						if model != j.windows {
							t.Errorf("%d new windows, and it asked for %d", model, j.windows)
						}
						j.windows = 0
						made := map[string]bool{}
						if i := compact.Summarized(items); i >= 0 {
							for m := range marksOf(items[i : i+1]) {
								made[m] = true
							}
							items = slices.Delete(slices.Clone(items), i, i+1)
						}
						there := map[string]int{}
						for m := range marksOf(items) {
							there[m]++
						}
						for _, m := range j.marks {
							switch n := there[m]; {
							case j.gone[m]:
							case n == 0 && !made[m]:
								t.Errorf("%s is lost: %q", m, happened(evs))
							case n > 1, n == 1 && made[m] && !strings.HasPrefix(m, "[user"):
								t.Errorf("%s is there twice: %q", m, happened(evs))
							}
						}
					}
					turn := func(stop, steer, put bool) {
						j.mu.Lock()
						m := j.mark("user")
						j.mu.Unlock()
						before := onFile(t, s.history.ForPrompt())
						start, err := s.StartTurn(context.Background(), m)
						if err != nil {
							t.Fatal(err)
						}
						was[start.TurnID] = before
						switch {
						case (stop || put) && r.IntN(2) == 0: // just when it has asked for a new window, if it does: other calls may be going yet
							for i := 0; i < 1_000 && !j.asks(); i++ {
								time.Sleep(20 * time.Millisecond)
							}
						case stop || steer || put:
							time.Sleep(time.Duration(r.IntN(20_000)) * time.Millisecond)
						}
						if steer {
							j.mu.Lock()
							m := j.mark("user")
							j.mu.Unlock()
							if st, err := s.Steer(context.Background(), m, start.TurnID); err != nil || st.TurnID == "" {
								j.mu.Lock()
								j.marks = slices.DeleteFunc(j.marks, func(o string) bool { return o == m }) // the turn was over
								j.mu.Unlock()
							}
						}
						if stop {
							stopped.Add(1)
							submit(t, s, Interrupt{})
						}
						if put {
							out, err := s.Suspend(context.Background())
							if err != nil {
								t.Fatal(err)
							}
							if out.TurnID != "" {
								away.Add(1)
								var evs []Event // the session is closed, and has these still
								for {
									ev, err := s.NextEvent(context.Background())
									if err != nil {
										break
									}
									evs = append(evs, ev)
								}
								check(evs, start.TurnID, true, false)
								s, _ = resume(t, path, make())
								j.is(s)
								if _, err := s.RecoverTurn(context.Background(), start.TurnID); err != nil {
									t.Fatal(err)
								}
							}
						}
						evs := toEnd(t, s, start.TurnID)
						if done := ended(evs); done.Err != nil && !stop {
							t.Errorf("%v: %q", done.Err, happened(evs))
						}
						check(evs, start.TurnID, stop || put, true)
					}
					turn(false, false, false) // there is a file from here on
					for range 20 {
						switch r.IntN(10) {
						case 0:
							on = []string{"a", "b", "c"}[r.IntN(3)]
							switchTo(t, s, on)
						case 1:
							before := onFile(t, s.history.ForPrompt())
							evs, _ := compactNow(t, s, []string{"", "别的都不要"}[r.IntN(2)])
							was[evs[0].ID] = before
							check(evs, "", false, true)
						case 2:
							time.Sleep(time.Hour)
						case 3:
							shut()
							s, _ = resume(t, path, make())
							j.is(s)
						case 4, 5:
							before := onFile(t, s.history.ForPrompt())
							start, err := s.StartNewWindow(context.Background())
							if err != nil {
								t.Fatal(err)
							}
							was[start.TurnID] = before
							check(toEnd(t, s, start.TurnID), "", false, true)
						}
						n := r.IntN(12)
						turn(n < 2, r.IntN(4) == 0, n == 2 || n == 3)
					}
				})
			})
		}
	})
	t.Logf("%d asked for, %d refused, %d started; %d by the user; %d turns stopped, %d put away, %d of them with one due; %d summed up; %d cut", asked.Load(), refused.Load(), started.Load(), byUser.Load(), stopped.Load(), away.Load(), dues.Load(), summed.Load(), cut.Load())
	if started.Load() < 100 || refused.Load() < 15 || byUser.Load() < 30 || away.Load() < 5 || dues.Load() < 5 || summed.Load() < 40 {
		t.Error("the walks go nowhere near")
	}
}

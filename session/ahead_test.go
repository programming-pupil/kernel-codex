package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/quota"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 104: the summary written while the turn goes on.

// desk is a server that is asked two things at a time: turns has the replies to what the turns
// ask, in order, and sums those to what asks for a summary, or to have one made.
type desk struct {
	t           *testing.T
	mu          sync.Mutex
	turns, sums []modeltest.Reply
	// asked are the requests of the turns, and side those for a summary.
	asked, side []model.Prompt
}

func (d *desk) answer(_ int, p model.Prompt) modeltest.Reply {
	d.mu.Lock()
	defer d.mu.Unlock()
	to, from := &d.asked, &d.turns
	if asksToSum(p) || modeltest.Triggered(p.Input) {
		to, from = &d.side, &d.sums
	}
	*to = append(*to, p)
	if len(*from) == 0 {
		d.t.Errorf("there is no reply left for %q", describeItems(p.Input))
		return modeltest.Fail(errors.New("no reply left"))
	}
	r := (*from)[0]
	*from = (*from)[1:]
	return r
}

func (d *desk) left() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.turns) + len(d.sums)
}

// step is a reply that calls the tool, call_n, with which the conversation has total tokens.
func step(n, total int) modeltest.Reply {
	return withUsage(modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", fmt.Sprintf(`{"q":"q%d"}`, n))), total)
}

func answers(text string, total int) modeltest.Reply { return withUsage(modeltest.Answer(text), total) }

// atDesk is a session with d for its server. The line is at 2,000 tokens, and a summary is
// begun ahead from 1,778 on. during is what goes on while the tool runs for a call; nil:
// nothing.
func atDesk(t *testing.T, d *desk, during map[string]func(*Session), change func(*Config)) *Session {
	t.Helper()
	d.t = t
	var s *Session
	cfg := config(modeltest.NewFunc(t, d.answer))
	cfg.Engine.RunTool = func(_ context.Context, c codexapi.Item) string {
		if f := during[c.CallID]; f != nil {
			f(s)
		}
		return "ok " + c.CallID
	}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	window(100_000, 2_000)(&cfg)
	cfg.AutoCompact.Ahead = compact.AheadPercent
	if change != nil {
		change(&cfg)
	}
	s = Start(t.Context(), cfg)
	t.Cleanup(func() {
		_ = s.ShutdownAndWait(context.Background())
		if n := d.left(); n > 0 {
			t.Errorf("%d replies were never asked for", n)
		}
	})
	return s
}

// written waits until the draft there is is over.
func written(s *Session) {
	if d := s.ahead.of(s.window); d != nil {
		<-d.done
	}
}

// then is what goes on while a tool runs: the summary that g holds is written now. It was not
// before, however fast the machine, so the turn has gone on by one request since it was begun.
func then(g *modeltest.Gate) func(*Session) {
	return func(s *Session) {
		g.Open()
		written(s)
	}
}

// aheads is happened with what became of the summary on the side.
func aheads(evs []Event) (out []string) {
	for _, ev := range evs {
		te, _ := ev.Msg.(TurnEvent)
		switch e := te.Event.(type) {
		case engine.CompactingAhead:
			out = append(out, "begun")
		case engine.AheadDropped:
			out = append(out, "dropped: "+e.Err.Error())
		case engine.Compacted:
			if e.Ahead != nil {
				out = append(out, fmt.Sprintf("put in, %d after it", e.Ahead.Kept))
			} else {
				out = append(out, "compacted")
			}
		case engine.Compacting:
			if e.Ahead {
				out = append(out, "waits")
			} else {
				out = append(out, "compacting")
			}
		case engine.RequestSent:
			out = append(out, fmt.Sprint("request ", e.N))
		}
		if _, ok := ev.Msg.(TurnAborted); ok {
			out = append(out, "aborted")
		}
	}
	return out
}

// order is what items are, a word each.
func order(items []codexapi.Item) (out []string) {
	for _, it := range items {
		k, _ := fragment.KindOf(it)
		switch {
		case k != "":
			out = append(out, string(k))
		case it.IsToolCall():
			out = append(out, it.CallID)
		case it.IsToolOutput():
			out = append(out, "→"+it.CallID)
		case it.Type == "message":
			out = append(out, it.Role+" "+textOf(it))
		default:
			out = append(out, it.Type)
		}
	}
	return out
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%q, want\n%q", what, got, want)
	}
}

// which is one of those there are, from 0 on. The test is over if there are not so many.
func which[E any](t *testing.T, those []E, n int) E {
	t.Helper()
	if n >= len(those) {
		t.Fatalf("there are %d of %T, and no number %d", len(those), those, n)
	}
	return those[n]
}

// TestAhead: the turn goes on while the summary is written, by the model or by the server, and
// it takes its place between two requests. It is of what the server had read: what came after
// that stays, after it. The file, read back, has the same; and all that was said, once.
func TestAhead(t *testing.T) {
	for name, by := range map[string]compact.By{"model": compact.ByModel, "server": compact.ByServer} {
		t.Run(name, func(t *testing.T) {
			g := modeltest.NewGate()
			d := &desk{turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 1_850), answers("都改完了。", 900)}}
			what := "conversation_summary"
			d.sums = []modeltest.Reply{sums(1_900).Hold(0, g)}
			if by == compact.ByServer {
				what = "compaction"
				d.sums = []modeltest.Reply{withUsage(modeltest.Items(modeltest.Sealed("gpt-6-luna", 400)), 1_900).Hold(0, g)}
			}
			s := atDesk(t, d, map[string]func(*Session){"call_3": func(s *Session) {
				select {
				case <-g.Reached(): // it was asked for, and the turn has gone on
				case <-time.After(5 * time.Second):
					t.Error("no summary was asked for")
				}
				g.Open()
				written(s)
			}}, func(c *Config) { c.CompactBy = by })
			evs := hears(t, s, "把 a 和 b 都改了")
			same(t, "events", aheads(evs), []string{"request 1", "request 2", "begun", "request 3", "put in, 4 after it", "request 4"})
			if done := ended(evs); done.Err != nil || done.Result.Requests != 4 {
				t.Errorf("TurnComplete %+v", done)
			}
			if in := order(which(t, d.side, 0).Input); len(in) != 5 || !slices.Equal(in[:4], []string{"instructions", "user 把 a 和 b 都改了", "call_1", "→call_1"}) {
				t.Errorf("the summary is asked for with %q", in)
			}
			same(t, "the turn goes on with", order(which(t, d.asked, 3).Input), []string{"instructions", "user 把 a 和 b 都改了", what, "call_2", "→call_2", "call_3", "→call_3"})
			if _, saved := fromFile(t, s.rec.Path()); saved != now(t, s) {
				t.Errorf("the file has\n%s", saved)
			}
			if by == compact.ByServer { // Lesson 103: a model that cannot open it reads what was said
				o, err := asSaid(s)
				if err != nil {
					t.Fatal(err)
				}
				same(t, "what was said", order(o.items), []string{"instructions", "user 把 a 和 b 都改了", "call_1", "→call_1", "call_2", "→call_2", "call_3", "→call_3", "assistant 都改完了。"})
			}
			c := which(t, of[engine.Compacted](evs), 0)
			if c.Ahead == nil {
				t.Fatal("it was not written ahead")
			}
			if c.Phase != engine.WithinTurn || c.Ahead.Took <= 0 || c.Ahead.Waited > c.Ahead.Took || c.Ahead.By != "" || (c.Sealed != nil) != (by == compact.ByServer) {
				t.Errorf("%+v, %+v", c, c.Ahead)
			}
			if c.Before.Total() < 1_850 || c.After.Total() > 1_000 {
				t.Errorf("%d tokens → %d", c.Before.Total(), c.After.Total())
			}
			same(t, "paid for", paidFor(t, s.id, s.rec.Path()), []string{"turn 1000", "turn 1800", "turn 1850", "compact_ahead 1900", "turn 900"})
		})
	}
}

// TestAheadWaits: the line is there before the summary is. The turn waits for that one, and
// asks for no other.
func TestAheadWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		d := &desk{
			turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 2_100), answers("都改完了。", 900)},
			sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
		}
		s := atDesk(t, d, map[string]func(*Session){"call_3": func(*Session) {
			time.Sleep(3 * time.Second)
			time.AfterFunc(5*time.Second, g.Open)
		}}, nil)
		evs := hears(t, s, "把 a 和 b 都改了")
		same(t, "events", aheads(evs), []string{"request 1", "request 2", "begun", "request 3", "waits", "put in, 4 after it", "request 4"})
		if a := which(t, of[engine.Compacted](evs), 0).Ahead; a == nil || a.Took != 8*time.Second || a.Waited != 5*time.Second {
			t.Errorf("%+v", a)
		}
		if w := which(t, of[engine.Compacting](evs), 0); w.Counted < 2_000 || w.Line != 2_000 || w.Phase != engine.WithinTurn {
			t.Errorf("%+v", w)
		}
	})
}

// TestAheadOfNoUse: nothing comes of it. The conversation is made short at the line, as if there
// had been none; and it is not begun a second time before that.
func TestAheadOfNoUse(t *testing.T) {
	down := &codexapi.APIError{StatusCode: 400, Message: "no"}
	for _, tt := range []struct {
		name string
		by   compact.By
		sum  modeltest.Reply
		why  string
	}{
		{"refused", compact.ByModel, modeltest.Fail(down), "no"},
		{"a call", compact.ByModel, step(9, 1_900), "it called lookup"},
		{"cut short", compact.ByModel, modeltest.Reply{Events: []codexapi.Event{codexapi.OutputItemDone{Item: modeltest.Message("final_answer", aSummary)}}, End: &codexapi.StreamError{Code: "server_error", Message: "gone"}}, "gone"},
		{"too long", compact.ByModel, withUsage(modeltest.Answer(aSummary+strings.Repeat("改 main.go。", 300)), 1_900), errSavesLittle.Error()},
		{"the server makes nothing", compact.ByServer, sums(1_900), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &desk{turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 1_850), step(4, 2_100), answers("都改完了。", 900)}, sums: []modeltest.Reply{tt.sum, sums(2_200)}}
			s := atDesk(t, d, map[string]func(*Session){"call_3": written}, func(c *Config) { c.CompactBy = tt.by })
			evs := hears(t, s, "把 a 和 b 都改了")
			got := aheads(evs)
			i := slices.IndexFunc(got, func(s string) bool { return strings.HasPrefix(s, "dropped: ") })
			if i < 0 || !strings.Contains(got[i], tt.why) {
				t.Fatalf("events %q", got)
			}
			// It is said, and let go of, as soon as it is over, and not only at the line. It may have
			// been over before the third request went out, or not.
			if i > slices.Index(got, "request 4") {
				t.Errorf("events %q", got)
			}
			same(t, "events", slices.Delete(got, i, i+1), []string{"request 1", "request 2", "begun", "request 3", "request 4", "compacting", "request 5", "compacted", "request 6"})
			if done := ended(evs); done.Err != nil {
				t.Errorf("TurnComplete %+v", done)
			}
			if modeltest.Triggered(which(t, d.side, 1).Input) || len(d.side) != 2 {
				t.Errorf("%d requests for a summary, the second of the server or not", len(d.side))
			}
			if e := which(t, of[engine.AheadDropped](evs), 0); e.Written != (tt.name == "too long") {
				t.Errorf("%+v", e)
			}
		})
	}
}

// TestAheadAgain: one for each time the conversation was made short.
func TestAheadAgain(t *testing.T) {
	g, g2 := modeltest.NewGate(), modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 1_850), step(4, 1_000), step(5, 1_800), step(6, 1_850), answers("都改完了。", 900)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g), sums(1_900).Hold(0, g2)},
	}
	s := atDesk(t, d, map[string]func(*Session){"call_3": then(g), "call_6": then(g2)}, nil)
	evs := hears(t, s, "把 a 和 b 都改了")
	same(t, "events", aheads(evs), []string{"request 1", "request 2", "begun", "request 3", "put in, 4 after it",
		"request 4", "request 5", "begun", "request 6", "put in, 4 after it", "request 7"})
	same(t, "the turn goes on with", order(which(t, d.asked, 6).Input), []string{"instructions", "user 把 a 和 b 都改了", "conversation_summary", "call_5", "→call_5", "call_6", "→call_6"})
}

// TestAheadRefusedStill: put in, and the server finds the conversation too long even so. That one
// was not made of all there is, so there is another to be made: the turn goes on.
func TestAheadRefusedStill(t *testing.T) {
	long := modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"})
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 10_000), step(2, 18_000), step(3, 18_100), long, answers("都改完了。", 900)},
		sums:  []modeltest.Reply{sums(18_100).Hold(0, g), sums(5_000)},
	}
	s := atDesk(t, d, map[string]func(*Session){"call_3": then(g)}, func(c *Config) {
		window(100_000, 20_000)(c)
		run := c.Engine.RunTool
		c.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
			out := run(ctx, call)
			if call.CallID == "call_3" {
				return strings.Repeat("改 main.go。\n", 600)
			}
			return out
		}
	})
	evs := hears(t, s, "把 a 和 b 都改了")
	if got := aheads(evs); ended(evs).Err != nil || !slices.Equal(got[max(len(got)-5, 0):], []string{"request 4", "compacting", "request 5", "compacted", "request 6"}) {
		t.Fatalf("%q: %v", got, ended(evs).Err)
	}
	same(t, "the turn goes on with", order(which(t, d.asked, 4).Input), []string{"instructions", "user 把 a 和 b 都改了", "conversation_summary"})
}

// TestAheadMadeHere: the server makes the conversation short by itself while the summary is being
// written. What it made is of more than that: it stays.
func TestAheadMadeHere(t *testing.T) {
	own := step(3, 1_850)
	own.Events = append([]codexapi.Event{codexapi.OutputItemDone{Item: modeltest.Sealed("gpt-6-luna", 400)}}, own.Events...)
	g := modeltest.NewGate()
	d := &desk{turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), own, answers("都改完了。", 900)}, sums: []modeltest.Reply{sums(1_900).Hold(0, g)}}
	s := atDesk(t, d, map[string]func(*Session){"call_3": then(g)}, nil)
	same(t, "events", aheads(hears(t, s, "把 a 和 b 都改了")), []string{"request 1", "request 2", "begun", "request 3", "dropped: " + errMadeHere.Error(), "request 4"})
}

// TestAheadTidied: the answer is there, and the conversation is to be made short now, while the
// user reads it (compact.When.AfterTurn). One is on its way: no other is begun.
func TestAheadTidied(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), answers("都改完了。", 1_900)}, sums: []modeltest.Reply{sums(1_900).Hold(0, g)}}
	s := atDesk(t, d, nil, func(c *Config) { c.AutoCompact.AfterTurn = 1 })
	time.AfterFunc(200*time.Millisecond, g.Open)
	same(t, "events", aheads(hears(t, s, "把 a 和 b 都改了")), []string{"request 1", "request 2", "begun", "request 3", "waits", "put in, 3 after it"})
}

// TestAheadStopped: the user stops the turn, and the summary is written all the same. The next
// turn starts with it, and with all that came after what it is of: the one that was stopped, that
// it was, and what the user says now.
func TestAheadStopped(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 1_850), answers("好。", 700)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
	}
	s := atDesk(t, d, nil, func(c *Config) {
		run := c.Engine.RunTool
		c.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
			if call.CallID == "call_3" {
				<-ctx.Done() // till the user stops it
			}
			return run(ctx, call)
		}
	})
	r, err := s.StartTurn(t.Context(), "把 a 和 b 都改了")
	if err != nil {
		t.Fatal(err)
	}
	for ev := next(t, s); ; ev = next(t, s) {
		if te, _ := ev.Msg.(TurnEvent); te.Event != nil {
			if b, ok := te.Event.(engine.ToolStarted); ok && b.Call.CallID == "call_3" {
				break
			}
		}
	}
	submit(t, s, Interrupt{})
	evs := toEnd(t, s, r.TurnID)
	if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok {
		t.Fatalf("%q", happened(evs))
	}
	g.Open()
	written(s)
	evs = hears(t, s, "只改 a")
	same(t, "events", aheads(evs), []string{"put in, 5 after it", "request 1"})
	if e := which(t, of[engine.Compacted](evs), 0); e.Phase != engine.BeforeTurn {
		t.Errorf("%+v", e)
	}
	same(t, "the next turn asks with", order(which(t, d.asked, 3).Input), []string{"instructions", "user 把 a 和 b 都改了", "conversation_summary", "call_2", "→call_2", "call_3", "→call_3", "turn_aborted", "user 只改 a"})
	if _, saved := fromFile(t, s.rec.Path()); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestAheadStoppedWaiting: the user stops a turn that waits for the summary. It ends there and
// then, and is not left behind to wait on; and the next one has the summary.
func TestAheadStoppedWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		d := &desk{
			turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 2_100), answers("好。", 700)},
			sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
		}
		s := atDesk(t, d, nil, nil)
		r, err := s.StartTurn(t.Context(), "把 a 和 b 都改了")
		if err != nil {
			t.Fatal(err)
		}
		for ev := next(t, s); ; ev = next(t, s) {
			if te, _ := ev.Msg.(TurnEvent); te.Event != nil {
				if c, ok := te.Event.(engine.Compacting); ok && c.Ahead {
					break
				}
			}
		}
		at := time.Now()
		submit(t, s, Interrupt{})
		evs := toEnd(t, s, r.TurnID)
		if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok || time.Since(at) > 0 {
			t.Errorf("after %v: %q", time.Since(at), happened(evs))
		}
		g.Open()
		written(s)
		same(t, "events", aheads(hears(t, s, "只改 a")), []string{"put in, 5 after it", "request 1"})
		if err := s.ShutdownAndWait(context.Background()); err != nil {
			t.Error(err)
		}
	})
}

// TestAheadClosed: the session is over while the summary is being written. It is not waited for,
// and what it may have cost is in the file.
func TestAheadClosed(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), answers("都改完了。", 1_850)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
	}
	s := atDesk(t, d, nil, nil)
	hears(t, s, "把 a 和 b 都改了")
	g.Wait(t)
	late := time.AfterFunc(5*time.Second, g.Open) // so that this ends, if it is not stopped
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !late.Stop() {
		t.Error("it went on")
	}
	if job := s.ahead.of(0); job != nil {
		t.Error("it is still there")
	}
	same(t, "paid for", paidFor(t, s.id, s.rec.Path()), []string{"turn 1000", "turn 1800", "turn 1850", "compact_ahead 0"})
	if s.ahead.begin(&draft{window: 7}, func(context.Context) (standIn, error) { return standIn{}, nil }) {
		t.Error("one is begun after that")
	}
}

// TestAheadOvertaken: the user wants a summary with something in it that the one that is being
// written does not know of. Theirs is made, and the other is stopped.
func TestAheadOvertaken(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), answers("a 改完了。", 1_800), answers("好。", 700)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g), sums(1_900)},
	}
	s := atDesk(t, d, nil, nil)
	same(t, "events", aheads(hears(t, s, "把 a 改了")), []string{"request 1", "request 2", "begun"})
	g.Wait(t)
	evs, done := compactNow(t, s, "b 还没改")
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	same(t, "events", aheads(evs), []string{"request 1", "dropped: " + errOvertaken.Error(), "compacted"})
	late := time.AfterFunc(5*time.Second, g.Open)
	if s.ahead.wait(); !late.Stop() {
		t.Error("the other went on")
	}
	if evs := hears(t, s, "还有 b"); ended(evs).Err != nil || s.window != 1 {
		t.Errorf("%q", happened(evs))
	}
}

// TestAheadAsked: the user asks for the conversation to be made short, and that is on its way.
func TestAheadAsked(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), answers("a 改完了。", 1_800)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
	}
	s := atDesk(t, d, nil, nil)
	hears(t, s, "把 a 改了")
	g.Wait(t)
	g.Open()
	evs, done := compactNow(t, s, "")
	got := aheads(evs)
	if got = slices.DeleteFunc(got, func(s string) bool { return s == "waits" }); done.Err != nil || done.Result.Requests != 0 {
		t.Errorf("%+v", done)
	}
	same(t, "events", got, []string{"put in, 1 after it"})
	if s.lastRead != (lastRead{}) {
		t.Errorf("the server has read %+v of a conversation it was never sent", s.lastRead)
	}
	same(t, "the conversation is", order(s.history.ForPrompt()), []string{"instructions", "user 把 a 改了", "conversation_summary", "assistant a 改完了。"})
}

// TestAheadForNext: what was begun as a turn ended is there when the next one starts, over the
// line or not; the user has waited for nothing. A program that says there is no next turn has none
// begun.
func TestAheadForNext(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int
		one  bool
	}{{"before the line", 1_800, false}, {"over it", 2_500, false}, {"over it, and not there yet", 2_500, false}, {"one turn", 1_800, true}} {
		t.Run(tt.name, func(t *testing.T) {
			g, waits := modeltest.NewGate(), strings.HasSuffix(tt.name, "yet")
			d := &desk{turns: []modeltest.Reply{step(1, 1_000), answers("a 改完了。", tt.size)}}
			if !tt.one {
				d.turns, d.sums = append(d.turns, answers("b 改完了。", 700)), []modeltest.Reply{sums(1_900)}
			}
			if waits {
				d.sums[0] = d.sums[0].Hold(0, g)
			}
			s := atDesk(t, d, nil, func(c *Config) { c.OneTurn = tt.one })
			hears(t, s, "把 a 改了")
			if tt.one {
				if s.ahead.of(0) != nil {
					t.Error("it was begun")
				}
				return
			}
			want := []string{"put in, 1 after it", "request 1"}
			if waits {
				want = append([]string{"waits"}, want...)
				g.Wait(t)
				time.AfterFunc(50*time.Millisecond, g.Open)
			} else {
				written(s)
			}
			evs := hears(t, s, "还有 b")
			same(t, "events", aheads(evs), want)
			same(t, "it asks with", order(which(t, d.asked, 2).Input), []string{"instructions", "user 把 a 改了", "conversation_summary", "assistant a 改完了。", "user 还有 b"})
		})
	}
}

// TestAheadNotBegun: when none is, though the conversation is long enough for it.
func TestAheadNotBegun(t *testing.T) {
	full := quota.NewKeeper()
	says(full, 96)
	for _, tt := range []struct {
		name   string
		first  int
		change func(*Config)
	}{
		{"it is not wanted", 1_000, func(c *Config) { c.AutoCompact.Ahead = 0 }},
		{"nothing is made short unasked", 1_000, func(c *Config) { c.AutoCompact.Off = true }},
		{"it was as long when it was made short last", 1_600, nil},
		{"no room to ask: it is at the line that the request is cut to what fits", 1_000, window(2_200, 0)},
		{"the account's limit is as good as reached", 1_000, func(c *Config) { c.Limits = full }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &desk{turns: []modeltest.Reply{step(1, tt.first), step(2, 1_800), step(3, 1_850), answers("都改完了。", 1_900)}}
			s := atDesk(t, d, nil, tt.change)
			same(t, "events", aheads(hears(t, s, "把 a 和 b 都改了")), []string{"request 1", "request 2", "request 3", "request 4"})
			if s.ahead.last != 0 {
				t.Error("one was begun")
			}
		})
	}
}

// TestAheadOldEnough: at the line, what tools returned long ago is to be made short, and that is
// enough (Lesson 101): no summary is begun. It is if that is not enough.
func TestAheadOldEnough(t *testing.T) {
	for _, tt := range []struct {
		line int64
		want bool
	}{{7_500, false}, {4_000, true}} {
		pl := town()
		var mu sync.Mutex // it is asked two things at a time here
		s, _ := inPlace(t, pl, func(c *Config) {
			c.Engine.Model = modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
				mu.Lock()
				defer mu.Unlock()
				return pl.answer(n, p)
			})
			c.AutoCompact.Ahead = compact.AheadPercent
			c.Lookup = func(name string) models.Info {
				m := pl.lookup(name)
				m.AutoCompactTokenLimit = tt.line
				return m
			}
		})
		evs := hears(t, s, "8")
		if done := ended(evs); done.Err != nil {
			t.Fatal(done.Err)
		}
		if begun := len(of[engine.CompactingAhead](evs)) > 0; begun != tt.want {
			t.Errorf("the line at %d: %q", tt.line, aheads(evs))
		}
		// What was made short since, the server has not read.
		if s.shortenOutputs("", nil, 0, engine.Shortened{}); s.lastRead != (lastRead{}) {
			t.Errorf("the server has read %+v, and that is another by now", s.lastRead)
		}
	}
}

// TestAheadInWords: the server is not asked on the side where it would not be at the line: some
// model of this session could not open what it had made; or it was asked once, on the side, and
// does no such thing.
func TestAheadInWords(t *testing.T) {
	refused := &codexapi.APIError{StatusCode: 400, Message: "unknown item type"}
	for _, inWords := range []bool{true, false} {
		d := &desk{turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 1_850), answers("都改完了。", 900)}, sums: []modeltest.Reply{sums(1_900)}}
		if !inWords {
			d.turns = []modeltest.Reply{step(1, 1_000), step(2, 1_800), step(3, 2_100), answers("都改完了。", 900)}
			d.sums = []modeltest.Reply{modeltest.Fail(refused), sums(1_900)}
		}
		asks := d.sums
		s := atDesk(t, d, map[string]func(*Session){"call_3": written}, func(c *Config) { c.CompactBy = compact.ByServer })
		s.inWords.Store(inWords)
		if evs := hears(t, s, "把 a 和 b 都改了"); ended(evs).Err != nil || len(of[engine.Compacted](evs)) != 1 {
			t.Errorf("%q", happened(evs))
		}
		if in := which(t, d.side, len(asks)-1).Input; modeltest.Triggered(in) || modeltest.Triggered(d.side[0].Input) == inWords {
			t.Errorf("in words %v: %d requests, the last %q", inWords, len(d.side), order(in))
		}
	}
}

// TestAheadOnAnother: the user goes on with a model that has less room. The summary is there
// already, and the one before is not asked. What the server made is for its own family.
func TestAheadOnAnother(t *testing.T) {
	for _, tt := range []struct {
		name string
		by   compact.By
		to   string
		want []string
	}{
		{"in words", compact.ByModel, "gpt-5.5", []string{"put in, 1 after it", "request 1"}},
		{"in words, and not there yet", compact.ByModel, "gpt-5.5", []string{"waits", "put in, 1 after it", "request 1"}},
		{"sealed, of its family", compact.ByServer, "gpt-6-sol", []string{"put in, 1 after it", "request 1"}},
		{"sealed, of another", compact.ByServer, "gpt-5.5", []string{"dropped: " + errNotAnyones.Error(), "compacting", "request 1", "compacted", "request 2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g, waits := modeltest.NewGate(), tt.want[0] == "waits"
			d := &desk{turns: []modeltest.Reply{step(1, 1_000), answers("a 改完了。", 1_800), answers("b 改完了。", 700)}, sums: []modeltest.Reply{sums(1_900)}}
			if tt.by == compact.ByServer {
				d.sums = []modeltest.Reply{withUsage(modeltest.Items(modeltest.Sealed("gpt-6-luna", 400)), 1_900)}
				if tt.to == "gpt-5.5" {
					d.sums = append(d.sums, sums(1_900))
				}
			}
			if waits {
				d.sums[0] = d.sums[0].Hold(0, g)
			}
			s := atDesk(t, d, nil, func(c *Config) {
				c.CompactBy = tt.by
				c.Lookup = func(name string) models.Info {
					m := models.Info{Slug: name, ContextWindow: 100_000, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: 2_000, CompHash: compHashOf(name)}
					if name != "gpt-6-luna" {
						m.ContextWindow, m.AutoCompactTokenLimit = 50_000, 1_500
					}
					return m
				}
			})
			hears(t, s, "把 a 改了")
			if waits {
				g.Wait(t)
				time.AfterFunc(50*time.Millisecond, g.Open)
			} else {
				written(s)
			}
			switchTo(t, s, tt.to)
			evs := hears(t, s, "还有 b")
			same(t, "events", aheads(evs), tt.want)
			if done := ended(evs); done.Err != nil {
				t.Error(done.Err)
			}
			if c := which(t, of[engine.Compacted](evs), 0); c.Ahead != nil && c.Ahead.By != "gpt-6-luna" {
				t.Errorf("%+v", c.Ahead)
			}
		})
	}
}

func compHashOf(name string) string {
	m, _ := models.BundledCatalog().Find(name)
	return m.CompHash
}

// TestSince: what of what came after goes after the summary, and what is told anew.
func TestSince(t *testing.T) {
	call, script := modeltest.Call("c1", "lookup", `{}`), modeltest.CustomCall("c0", "exec", "")
	text := codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "想"}}}
	brought := codexapi.ContextOutput("open_file", "a.go")
	all := []codexapi.Item{
		modeltest.Thought(""), text, call, codexapi.ToolOutput(call, "ok"),
		codexapi.ConfigurationUpdate("high"),
		fragment.New(fragment.EnvironmentContext, "x"), fragment.New(fragment.AgentsMD, "x"), fragment.New(fragment.ModelInstructions, "x"), fragment.New(fragment.Permissions, "x"),
		fragment.New(fragment.RemovedTools, "x"), {Type: "additional_tools"},
		fragment.Low(fragment.LowSummedUp, 5_000), fragment.RoomAgain(20_000), // Lesson 106: neither is so any more
		fragment.New(fragment.TurnAborted, "x"), brought, codexapi.UserMessage("接着干"),
		codexapi.ScriptNotice(script, 3, "done"),
	}
	got := since(all)
	same(t, "what stays", order(got), []string{"reasoning", "c1", "→c1", "turn_aborted", order([]codexapi.Item{brought})[0], "user 接着干", "→c0"})
	if got[1].ID != "" || all[2].ID == "" {
		t.Errorf("the call is %q, and was %q", got[1].ID, all[2].ID)
	}
	// The script's call is in what was summed up: what it says comes on its own.
	short := []codexapi.Item{fragment.New(fragment.ConversationSummary, "x")}
	if in := follows(short, got, false); modeltest.PairingError(in) != nil || len(in) != 1+len(got) || slices.ContainsFunc(in, func(it codexapi.Item) bool { return it.CallID == "c0" }) {
		t.Errorf("%q: %v", order(in), modeltest.PairingError(in))
	}
}

// TestBegunIn: the model is told of what it started before the summary, and not of what it has
// before it.
func TestBegunIn(t *testing.T) {
	run, poll := modeltest.Call("c1", "exec_command", `{}`), modeltest.Call("c2", "write_stdin", `{}`)
	script, wait := modeltest.CustomCall("c3", "exec", ""), modeltest.Call("c4", "wait", `{}`)
	items := []codexapi.Item{
		run, codexapi.ToolOutput(run, "Wall time: 1 seconds\n"+unifiedexec.RunsOn(12)+"\nOutput:\n"),
		poll, codexapi.ToolOutput(poll, unifiedexec.RunsOn(1)+"\nOutput:\n"),
		script, codexapi.ToolOutput(script, "Script running with cell ID 4\n"),
		wait, codexapi.ToolOutput(wait, "Script running with cell ID 3\n"),
	}
	command := func(id int) worldstate.StartedCommand {
		return worldstate.StartedCommand{Command: worldstate.Command{ID: id}}
	}
	got := begunIn(items, worldstate.Started{Commands: []worldstate.StartedCommand{command(1), command(12)}, Scripts: []worldstate.StartedScript{{Cell: 3}, {Cell: 4}}})
	if len(got.Commands) != 1 || got.Commands[0].ID != 1 || len(got.Scripts) != 1 || got.Scripts[0].Cell != 3 {
		t.Errorf("%+v", got)
	}
}

// TestAheadTold: the model was told that it works somewhere else after what the summary is of,
// as one who knew the rest. That is gone, so it is told all of it, at the end.
func TestAheadTold(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), answers("a 改完了。", 1_800), step(3, 1_850), answers("b 改完了。", 900)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
	}
	s := atDesk(t, d, map[string]func(*Session){"call_3": func(s *Session) { g.Open(); written(s) }}, func(c *Config) {
		c.Cwd, c.Environment = t.TempDir(), &environment.Config{NoTime: true}
	})
	hears(t, s, "把 a 改了")
	dir := t.TempDir()
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Cwd: Value(dir)}); err != nil {
		t.Fatal(err)
	}
	evs := hears(t, s, "还有 b")
	same(t, "events", aheads(evs), []string{"request 1", "put in, 4 after it", "request 2"})
	in := which(t, d.asked, 3).Input
	same(t, "the turn goes on with", order(in), []string{"instructions", "user 把 a 改了", "conversation_summary", "assistant a 改完了。", "user 还有 b", "call_3", "→call_3", "environment_context"})
	if env := textOf(in[len(in)-1]); !strings.Contains(env, dir) || !strings.Contains(env, "shell") {
		t.Errorf("it is told %q", env)
	}
	if _, saved := fromFile(t, s.rec.Path()); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

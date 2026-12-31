package session

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 107: a new context window, and no summary.

// newWindow is a call of new_context, with note.
func newWindow(id, note string) codexapi.Item {
	args, _ := json.Marshal(map[string]string{"note": note})
	return modeltest.Call(id, tools.NewContextName, string(args))
}

func oneCall(id string) codexapi.Item {
	return modeltest.Call(id, "lookup", fmt.Sprintf(`{"q":%q}`, id))
}

// canStartAnew gives the model new_context, and has run do its other calls; nil: "found id".
func canStartAnew(run func(codexapi.Item) string) func(*Config) {
	reg := tools.MustRegistry(tools.NewContext())
	return func(c *Config) {
		c.Engine.Tools = []codexapi.Tool{lookup, tools.NewContext().Spec()}
		c.Engine.RunTool = func(ctx context.Context, call codexapi.Item) string {
			switch {
			case call.Name == tools.NewContextName:
				return reg.Run(ctx, call)
			case run != nil:
				return run(call)
			}
			return "found " + call.CallID
		}
	}
}

// shortly is items in a few words each, for who reads them.
func shortly(items []codexapi.Item) (out []string) {
	for _, it := range items {
		key, own := fragment.HostKey(it)
		switch tag, _, marked := strings.Cut(textOf(it), ">"); {
		case marked && tag[0] == '<': // what kcodex says, in a word
			out = append(out, tag[1:])
		case own:
			out = append(out, key)
		case it.IsToolCall():
			out = append(out, "calls "+it.CallID)
		case it.IsToolOutput():
			out = append(out, it.CallID+": "+it.Output)
		case len(it.Content) > 0:
			out = append(out, it.Role+": "+it.Content[0].Text)
		default:
			out = append(out, it.Type)
		}
	}
	return out
}

func alike(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// asFiled fails the test if the session's file does not say what the session has.
func asFiled(t *testing.T, s *Session, path string) {
	t.Helper()
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s\nand the session\n%s", saved, now(t, s))
	}
}

// TestNewWindow: the user wants the next thing done in a new window. The model asks for one among
// other calls, and its next request has it: what was said, what the reply's calls returned, and
// nothing of the work before. No request was spent on that.
func TestNewWindow(t *testing.T) {
	s, m, path := worked(t, canStartAnew(nil),
		withUsage(modeltest.Calls(oneCall("c2")), 1_600),
		withUsage(modeltest.Items(modeltest.Message("commentary", "换一个。"), oneCall("c3"), newWindow("c4", "先看 b。"), oneCall("c5")), 1_700),
		withUsage(modeltest.Calls(oneCall("c6")), 300),
		withUsage(modeltest.Answer("b 改好了。"), 400))
	evs := hears(t, s, "换个新窗口，再改 b")
	alike(t, "events", happened(evs), []string{"request 1", "request 2", "compacted mid_turn", "request 3", "request 4", "complete"})
	if done := ended(evs); done.Err != nil || done.Result.Requests != 4 || done.Result.LastMessage != "b 改好了。" {
		t.Errorf("TurnComplete %+v", done)
	}
	in := m.Prompts()[4].Input
	alike(t, "the new window", shortly(in), []string{"developer: 回答只用一句话。", "user: 查一下 a，别动 legacy/", "assistant: 找到了。", "user: 换个新窗口，再改 b",
		"assistant: 换一个。", "calls c3", "calls c4", "calls c5", "c3: found c3", "c4: " + tools.NewContextStarts, "c5: found c5", "new_context_window"})
	if text := textOf(in[len(in)-1]); !strings.Contains(text, "You asked for it with new_context") || !strings.Contains(text, "what the last of them still asks for, and take those before") {
		t.Error(text)
	}
	ev := of[engine.Compacted](evs)[0]
	if ev.New == nil || *ev.New != (engine.NewWindow{Note: "先看 b。", Answers: 1, Calls: 2}) || ev.Summary != "" || ev.Said != 2 || ev.Left != 0 || ev.Before.Total() < 1_700 || ev.After.Total() > 1_000 {
		t.Errorf("%+v, %+v", ev, ev.New)
	}
	var windows []string
	for _, md := range m.Metas() {
		_, n, _ := strings.Cut(md.WindowID, ":")
		windows = append(windows, n)
	}
	alike(t, "windows", windows, []string{"0", "0", "0", "0", "1", "1"})
	asFiled(t, s, path)
	if c := lastWindow(t, path); c.NewWindow != "model" || c.Message != "" || c.Window != 1 {
		t.Errorf("the file has %+v", c)
	}
}

// lastWindow is the last line in the file at path that has another conversation go on.
func lastWindow(t *testing.T, path string) (c rollout.Compacted) {
	t.Helper()
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range saved.Lines {
		if got, ok := rollout.CompactedIn(l); ok {
			c = got
		}
	}
	return c
}

// TestNewWindowTold: how things are, the model is told anew, after the window's first words and
// before what the user said meanwhile.
func TestNewWindowTold(t *testing.T) {
	var s *Session
	var turn string
	said := func(codexapi.Item) string {
		if _, err := s.Steer(t.Context(), "快点", turn); err != nil {
			t.Error(err)
		}
		return "ok"
	}
	m := modeltest.New(t, modeltest.Calls(oneCall("c1")), modeltest.Answer("a 好了。"),
		modeltest.Calls(newWindow("c2", "b 还没动。"), oneCall("steer")), modeltest.Answer("b 好了。"))
	cfg := config(m)
	canStartAnew(func(c codexapi.Item) string {
		if c.CallID == "steer" {
			return said(c)
		}
		return "found"
	})(&cfg)
	cfg.Environment = &environment.Config{NoTime: true}
	s = Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	hears(t, s, "改 a")
	r, err := s.StartTurn(t.Context(), "换个新窗口，改 b")
	if err != nil {
		t.Fatal(err)
	}
	turn = r.TurnID
	if done := ended(toEnd(t, s, turn)); done.Err != nil {
		t.Fatal(done.Err)
	}
	alike(t, "the new window", shortly(m.Prompts()[3].Input), []string{"developer: 回答只用一句话。", "user: 改 a", "assistant: a 好了。", "user: 换个新窗口，改 b",
		"calls c2", "calls steer", "c2: " + tools.NewContextStarts, "steer: ok", "new_context_window", "environment_context", "user: 快点"})
}

// TestNewWindowStopped: the user presses Esc when the model has asked for a new window, and
// another call of that reply runs still. Then they say something else. The conversation is all
// there: the next turn does not start with a window that the last one wanted.
func TestNewWindowStopped(t *testing.T) {
	running := make(chan struct{})
	block := make(chan struct{})
	defer close(block)
	s, m, path := worked(t, canStartAnew(func(c codexapi.Item) string {
		if c.CallID == "slow" {
			close(running)
			<-block
		}
		return "found " + c.CallID
	}), modeltest.Calls(newWindow("c2", "先看 b。"), oneCall("slow")), modeltest.Calls(oneCall("c3")), modeltest.Answer("好。"))
	r, err := s.StartTurn(t.Context(), "换个新窗口，再改 b")
	if err != nil {
		t.Fatal(err)
	}
	<-running
	submit(t, s, Interrupt{})
	if evs := toEnd(t, s, r.TurnID); evs[len(evs)-1].Msg != nil && len(of[engine.Compacted](evs)) != 0 {
		t.Errorf("%q", happened(evs))
	}
	evs := hears(t, s, "算了，接着改 a")
	alike(t, "events", happened(evs), []string{"request 1", "request 2", "complete"})
	ps := m.Prompts()
	for _, p := range ps[3:] {
		if w := shortly(p.Input); !slices.Contains(w, "calls call_1") || slices.Contains(w, "new_context_window") {
			t.Errorf("the next turn has %q", w)
		}
	}
	asFiled(t, s, path)
}

// TestNewWindowSuspended: the turn is put away at that moment, and goes on in another process.
// There it has its new window: the model had asked for it, and nobody has said anything since.
func TestNewWindowSuspended(t *testing.T) {
	running := make(chan struct{})
	s, _, path := worked(t, canStartAnew(func(c codexapi.Item) string {
		if c.CallID == "slow" {
			close(running)
			<-t.Context().Done()
		}
		return "found " + c.CallID
	}), modeltest.Calls(newWindow("c2", "先看 b。"), oneCall("slow")))
	r, err := s.StartTurn(t.Context(), "换个新窗口，再改 b")
	if err != nil {
		t.Fatal(err)
	}
	<-running
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != r.TurnID {
		t.Fatalf("Suspend = %+v, %v", out, err)
	}
	m := modeltest.New(t, modeltest.Answer("b 好了。"))
	cfg := config(m)
	canStartAnew(nil)(&cfg)
	s, _ = resume(t, path, cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	if _, err := s.RecoverTurn(t.Context(), r.TurnID); err != nil {
		t.Fatal(err)
	}
	evs := toEnd(t, s, r.TurnID)
	alike(t, "events", happened(evs), []string{"compacted mid_turn", "request 1", "complete"})
	if w := shortly(m.Prompts()[0].Input); slices.Contains(w, "calls call_1") || !slices.Contains(w, "calls c2") || w[len(w)-1] != "new_context_window" {
		t.Errorf("it goes on with %q", w)
	}
	asFiled(t, s, path)
}

// TestNewWindowRefused: when there is none, and what the model is told then. It goes on with
// what it has.
func TestNewWindowRefused(t *testing.T) {
	refused := func(evs []Event) (out []string) {
		for _, e := range of[engine.ToolDone](evs) {
			if e.Call.Name == tools.NewContextName {
				out = append(out, e.Output)
			}
		}
		return out
	}
	t.Run("nothing was done before", func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(oneCall("c1"), newWindow("c2", "b")), modeltest.Calls(newWindow("c3", "b")), modeltest.Calls(newWindow("c4", "b")), modeltest.Answer("好。"))
		cfg := config(m)
		canStartAnew(nil)(&cfg)
		s := Start(t.Context(), cfg)
		t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
		evs := hears(t, s, "换个新窗口，改 b")
		// The first is refused: there was nothing but the user's words. The second leaves what c1
		// found. The third comes at once, in the window that one started.
		alike(t, "outputs", refused(evs), []string{"error: " + errBlank.Error(), tools.NewContextStarts, "error: " + errBlank.Error()})
		if n := len(of[engine.Compacted](evs)); n != 1 {
			t.Errorf("%d new windows", n)
		}
	})
	t.Run("not without the user", func(t *testing.T) {
		s, _, _ := worked(t, func(c *Config) {
			canStartAnew(nil)(c)
			window(100_000, 0)(c)
			c.AutoCompact.Off = true
		}, modeltest.Calls(newWindow("c2", "b")), modeltest.Answer("好。"))
		alike(t, "outputs", refused(hears(t, s, "换个新窗口，改 b")), []string{"error: " + errKept.Error()})
		if s.window != 0 {
			t.Error("there was one all the same")
		}
	})
	t.Run("too many", func(t *testing.T) {
		var replies []modeltest.Reply
		for i := range mostWindows + 1 {
			replies = append(replies, modeltest.Calls(oneCall(fmt.Sprint("a", i))), modeltest.Calls(newWindow(fmt.Sprint("b", i), "下一件")))
		}
		s, _, _ := worked(t, canStartAnew(nil), append(replies, modeltest.Answer("好。"), modeltest.Calls(newWindow("c", "再来")), modeltest.Answer("好。"))...)
		evs := hears(t, s, "一件一件做，每件换个新窗口")
		out := refused(evs)
		if len(out) != mostWindows+1 || out[mostWindows-1] != tools.NewContextStarts || out[mostWindows] != "error: "+errMany.Error() || len(of[engine.Compacted](evs)) != mostWindows {
			t.Errorf("%q", out)
		}
		if out := refused(hears(t, s, "换个新窗口")); !slices.Equal(out, []string{tools.NewContextStarts}) {
			t.Errorf("the next turn: %q", out)
		}
	})
}

// TestNewWindowOverLine: what the user says meanwhile is so long that the new window is over the
// line with it. There is nothing in it to sum up yet, so the request goes out, once.
func TestNewWindowOverLine(t *testing.T) {
	var s *Session
	var turn string
	long := "照这份改：" + about(4_000)
	s, m, _ := worked(t, func(c *Config) {
		canStartAnew(func(call codexapi.Item) string {
			if call.CallID == "steer" {
				if _, err := s.Steer(t.Context(), long, turn); err != nil {
					t.Error(err)
				}
			}
			return "ok"
		})(c)
		window(100_000, 3_000)(c)
	}, withUsage(modeltest.Calls(newWindow("c2", "b"), oneCall("steer")), 1_600), withUsage(modeltest.Answer("好。"), 4_500))
	r, err := s.StartTurn(t.Context(), "换个新窗口，再改 b")
	if err != nil {
		t.Fatal(err)
	}
	turn = r.TurnID
	evs := toEnd(t, s, turn)
	alike(t, "events", happened(evs), []string{"request 1", "compacted mid_turn", "warning", "input " + long, "request 2", "complete"})
	if in := m.Prompts()[3].Input; textOf(in[len(in)-1]) != long {
		t.Errorf("what the user said is not all there: %.60q", shortly(in))
	}
}

// TestNewWindowAsked: which conversations have a new window next. The last reply has to have asked
// for it, and nobody may have said anything since.
func TestNewWindowAsked(t *testing.T) {
	done := func(id, out string) codexapi.Item { return codexapi.ToolOutput(oneCall(id), out) }
	asks, yes := newWindow("n", "b"), codexapi.ToolOutput(newWindow("n", "b"), tools.NewContextStarts)
	first := []codexapi.Item{codexapi.UserMessage("改 a，再改 b"), oneCall("a"), done("a", "好")}
	for what, tt := range map[string]struct {
		then []codexapi.Item
		from int // -1: it was not asked for
	}{
		"nothing more":           {nil, -1},
		"alone":                  {[]codexapi.Item{asks, yes}, 3},
		"in the middle":          {[]codexapi.Item{modeltest.Message("commentary", "换。"), oneCall("b"), asks, oneCall("c"), done("b", "二"), yes, done("c", "三")}, 3},
		"the last to come back":  {[]codexapi.Item{asks, oneCall("b"), done("b", "二"), yes}, 3},
		"refused":                {[]codexapi.Item{asks, codexapi.ToolOutput(asks, errBlank.Error())}, -1},
		"another says that":      {[]codexapi.Item{oneCall("n"), yes}, -1},
		"no answer yet":          {[]codexapi.Item{asks}, -1},
		"cut off by the filter":  {[]codexapi.Item{asks, yes, fragment.New(fragment.ContentFilter, "断了")}, 3},
		"the user said more":     {[]codexapi.Item{asks, yes, codexapi.UserMessage("等等")}, -1},
		"stopped":                {[]codexapi.Item{asks, yes, fragment.New(fragment.TurnAborted, "停了")}, -1},
		"it did something since": {[]codexapi.Item{asks, yes, oneCall("b"), done("b", "二")}, -1},
	} {
		items := append(slices.Clone(first), tt.then...)
		note, from, to, ok := asksAnew(items)
		if ok != (tt.from >= 0) || ok && (note != "b" || from != tt.from || to < len(items)-1) {
			t.Errorf("%s: %q, %d to %d, %v", what, note, from, to, ok)
		}
	}
}

// TestNewWindowAfterSummary: a summary is something to leave behind, though no work came after it.
func TestNewWindowAfterSummary(t *testing.T) {
	s, m, _ := worked(t, canStartAnew(nil), withUsage(sums(0), 1_600), withUsage(modeltest.Calls(newWindow("n", "b")), 400), withUsage(modeltest.Answer("好。"), 300))
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	evs := hears(t, s, "这份交接不对，换个新窗口，再改 b")
	alike(t, "events", happened(evs), []string{"request 1", "compacted mid_turn", "request 2", "complete"})
	in := m.Prompts()[4].Input
	if fragment.Last(in, fragment.ConversationSummary) >= 0 {
		t.Errorf("the summary is there still: %q", shortly(in))
	}
}

// TestNewWindowPictures: the model of the turn takes no pictures. A tool showed one beside the call:
// the next model, which takes them, has it in the new window.
func TestNewWindowPictures(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(newWindow("n0", "")), modeltest.Calls(lookCall, newWindow("n", "b")), modeltest.Answer("看不到。"), modeltest.Answer("是张图表。"))
	cfg := config(m)
	canStartAnew(nil)(&cfg)
	own := cfg.Engine.RunTool
	cfg = showing(cfg, codexapi.TextPart("a chart"), codexapi.ImagePart(images.FileURL(flat(t, 320, 192))))
	show := cfg.Engine.RunOutput
	cfg.Engine.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
		if call.Name == tools.NewContextName {
			return codexapi.Result{Text: own(ctx, call)}, true
		}
		return show(ctx, call)
	}
	cfg.Lookup = sighted
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	next(t, s)
	switchTo(t, s, "blind")
	if evs := hears(t, s, "看看这张，再换个新窗口"); ended(evs).Err != nil || len(of[engine.Compacted](evs)) != 1 {
		t.Fatalf("events %q", happened(evs))
	}
	switchTo(t, s, "gpt-6-luna")
	if done := turn(t, s, "现在呢？"); done.Err != nil {
		t.Fatal(done.Err)
	}
	for i, want := range []string{"image content omitted", "PNG, 320x192"} {
		if got := parts(m.Prompts()[i+2].Input); len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("request %d has %q, want %q", i+3, got, want)
		}
	}
}

// TestNewWindowStopsWarmup: what the next request was to go on from is not there any more.
func TestNewWindowStopsWarmup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w *warming
		s, _, _ := worked(t, func(c *Config) {
			w = &warming{Model: c.Engine.Model.(*modeltest.Model), gate: modeltest.NewGate()}
			c.Engine.Model = w
		})
		submit(t, s, Prewarm{})
		w.gate.Wait(t)
		start, err := s.StartNewWindow(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if done := complete(t, s, start.TurnID); done.Err != nil {
			t.Fatal(done.Err)
		}
		synctest.Wait()
		if !w.stopped.Load() {
			t.Error("the warmup goes on")
		}
	})
}

// TestNewWindowLineAgain: no summary made the turn's conversation shorter, so its line was put
// higher. A new window has nothing to do with that: it is made short at the line as it was.
func TestNewWindowLineAgain(t *testing.T) {
	summed := 0
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		switch {
		case asksToSum(p):
			if summed++; summed == 1 { // longer than what it is to replace
				return weighed(p, modeltest.Items(modeltest.Message("final_answer", "## Task\n"+about(8_000))))
			}
			return weighed(p, sums(0))
		case n == 5:
			return weighed(p, modeltest.Calls(newWindow("n", "b")))
		case n < 9:
			return weighed(p, modeltest.Calls(oneCall(fmt.Sprint("c", n))))
		}
		return weighed(p, modeltest.Answer("好。"))
	})
	cfg := config(m)
	canStartAnew(func(codexapi.Item) string { return about(1_900) })(&cfg) // three times that is not over the line, but with what the user says
	window(100_000, 6_000)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	evs := hears(t, s, "把 a 改了，换个新窗口，再改 b。"+about(600))
	alike(t, "events", happened(evs), []string{"request 1", "request 2", "request 3", "compacting mid_turn", "request 4", "warning", "request 5", "compacted mid_turn",
		"request 6", "request 7", "request 8", "compacting mid_turn", "request 9", "compacted mid_turn", "request 10", "complete"})
}

// TestNewWindowDropsAhead: a summary of the old window is being written on the side (Lesson 104).
// It is stopped, and paid for; the new window does not get it later.
func TestNewWindowDropsAhead(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 1_000), step(2, 1_800), withUsage(modeltest.Calls(newWindow("n", "b 还没动。"), oneCall("wait")), 1_850), answers("b 好了。", 300), answers("好。", 400)},
		sums:  []modeltest.Reply{sums(1_900).Hold(0, g)},
	}
	s := atDesk(t, d, map[string]func(*Session){"wait": func(*Session) { g.Wait(t) }}, func(c *Config) {
		run := c.Engine.RunTool
		canStartAnew(func(call codexapi.Item) string { return run(context.Background(), call) })(c)
	})
	evs := hears(t, s, "把 a 改了，换个新窗口，再改 b")
	alike(t, "events", aheads(evs), []string{"request 1", "request 2", "begun", "request 3", "dropped: " + errOvertaken.Error(), "compacted", "request 4"})
	if evs := hears(t, s, "还有吗"); ended(evs).Err != nil || s.window != 1 {
		t.Errorf("%q", happened(evs))
	}
	tc, done := s.asTurn() // how long would a summary be? There is none here to go by
	defer done()
	m := tc.cfg.model()
	items := tc.history.ForPrompt()
	if got, least := tc.withSummary(m, len(items), false), tc.least(m, items, false).size.Total(); got != least+compact.Words {
		t.Errorf("with a summary it would have %d tokens; without, %d", got, least)
	}
	paid := paidFor(t, s.id, s.rec.Path())
	slices.Sort(paid) // the one on the side when it has stopped, sooner or later
	alike(t, "paid for", paid, []string{"compact_ahead 0", "turn 1000", "turn 1800", "turn 1850", "turn 300", "turn 400"})
}

// TestNewWindowByUser: the user starts one between two turns. No request goes out; the next
// turn has what was said, and what they say now; and taken back, it is all there again. While a
// turn runs, there is none.
func TestNewWindowByUser(t *testing.T) {
	asked := modeltest.NewGate()
	s, m, path := worked(t, nil, modeltest.Answer("好。").Hold(1, asked))
	before := s.history.ForPrompt()
	start := func() ([]Event, TurnComplete) {
		r, err := s.StartNewWindow(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		evs := toEnd(t, s, r.TurnID)
		return evs, ended(evs)
	}
	evs, done := start()
	if done.Err != nil || done.Result.Requests != 0 || len(m.Prompts()) != 2 {
		t.Fatalf("TurnComplete %+v, %d requests", done, len(m.Prompts()))
	}
	if ev := of[engine.Compacted](evs)[0]; ev.New == nil || *ev.New != (engine.NewWindow{ByUser: true, Answers: 1, Calls: 1}) || ev.Phase != engine.Asked {
		t.Errorf("%+v", ev.New)
	}
	if c := lastWindow(t, path); c.NewWindow != "user" {
		t.Errorf("the file has %+v", c)
	}
	asFiled(t, s, path)
	if evs, done := start(); done.Err == nil || !strings.Contains(done.Err.Error(), ErrNothingToLeave.Error()) || len(of[engine.Compacted](evs)) != 0 {
		t.Errorf("a second one: %+v", done)
	}
	turn, err := s.StartTurn(t.Context(), "改 b")
	if err != nil {
		t.Fatal(err)
	}
	asked.Wait(t)
	if got, err := s.StartNewWindow(t.Context()); err != nil || got != (TurnStart{NotStarted: NotIdle, Running: turn.TurnID}) {
		t.Errorf("beside a turn: %+v, %v", got, err)
	}
	asked.Open()
	if done := complete(t, s, turn.TurnID); done.Err != nil {
		t.Error(done.Err)
	}
	alike(t, "the next turn has", shortly(m.Prompts()[2].Input), []string{"developer: 回答只用一句话。", "user: 查一下 a，别动 legacy/", "assistant: 找到了。", "new_context_window", "user: 改 b"})
	if n := compact.Last(s.history.ForPrompt()); n != 3 {
		t.Errorf("it starts at %d", n)
	}
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Up to the turn that started it, it is the long one.
	for i, l := range saved.Lines {
		if _, ok := rollout.CompactedIn(l); ok {
			saved.Lines = saved.Lines[:i]
			break
		}
	}
	if got := onFile(t, Restore(saved).items); got != onFile(t, before) {
		t.Errorf("before it the file has\n%s", got)
	}
}

// TestNewWindowWhileOthersRun: the calls beside it are done before the window changes, and one
// that is slow is waited for.
func TestNewWindowWhileOthersRun(t *testing.T) {
	g := make(chan struct{})
	var once sync.Once
	s, m, _ := worked(t, canStartAnew(func(c codexapi.Item) string {
		if c.CallID == "slow" {
			<-g
		}
		return "found " + c.CallID
	}), modeltest.Calls(newWindow("n", "b"), oneCall("slow")), modeltest.Answer("好。"))
	r, err := s.StartTurn(t.Context(), "换个新窗口")
	if err != nil {
		t.Fatal(err)
	}
	for {
		ev := next(t, s)
		if te, ok := ev.Msg.(TurnEvent); ok {
			switch e := te.Event.(type) {
			case engine.ToolDone:
				if e.Call.CallID == "n" {
					once.Do(func() { close(g) }) // the call is over, and the other one is not
				}
			case engine.Compacted:
				select {
				case <-g:
				default:
					t.Error("the window changed while a call ran")
				}
			}
		}
		if ev.ID == r.TurnID {
			if _, ok := ev.Msg.(TurnComplete); ok {
				break
			}
		}
	}
	if w := shortly(m.Prompts()[3].Input); !slices.Contains(w, "slow: found slow") {
		t.Errorf("%q", w)
	}
}

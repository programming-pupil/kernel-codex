package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 96: the conversation made short without being told to.

// window has the session's model take so many tokens, and the conversation made
// short at line; 0: at 90% of the window.
func window(tokens, line int64) func(*Config) {
	return func(c *Config) {
		c.Lookup = func(name string) models.Info {
			return models.Info{Slug: name, ContextWindow: tokens, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: line}
		}
	}
}

// asksToSum says whether p asks for a summary.
func asksToSum(p model.Prompt) bool {
	last := p.Input[len(p.Input)-1]
	return last.Role == "developer" && len(last.Content) > 0 && strings.Contains(last.Content[0].Text, "compaction_prompt")
}

// sums is a reply with a summary, of a request of n tokens.
func sums(n int) modeltest.Reply {
	return withUsage(modeltest.Items(modeltest.Message("final_answer", handoff)), n)
}

// weighed is r, its usage what tokencount makes of p, the request it answers, and of
// r itself: a server that counts as kcodex does.
func weighed(p model.Prompt, r modeltest.Reply) modeltest.Reply {
	in := int(tokencount.Items(p.Input) + tokencount.Tools(p.Tools))
	out := 0
	for _, ev := range r.Events {
		if e, ok := ev.(codexapi.OutputItemDone); ok {
			out += int(tokencount.Item(e.Item))
		}
	}
	return r.Completing(func(c *codexapi.Completed) {
		c.Usage = &codexapi.Usage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
	})
}

// happened is what a turn reported, one word an event, with what of it was made short.
func happened(evs []Event) []string {
	var out []string
	for _, ev := range evs {
		switch m := ev.Msg.(type) {
		case TurnEvent:
			switch e := m.Event.(type) {
			case engine.Compacting:
				out = append(out, "compacting "+string(e.Phase))
			case engine.Compacted:
				out = append(out, "compacted "+string(e.Phase))
			case engine.RequestSent:
				out = append(out, fmt.Sprint("request ", e.N))
			case engine.Warning:
				out = append(out, "warning")
			case engine.InputRecorded:
				out = append(out, "input "+textOf(e.Item))
			}
		case TurnComplete:
			out = append(out, "complete")
		case TurnAborted:
			out = append(out, "aborted")
		}
	}
	return out
}

func textOf(it codexapi.Item) string {
	if len(it.Content) == 0 {
		return it.Type
	}
	return it.Content[0].Text
}

// hears starts a turn with text, or none if it is "", and returns what it reports, to
// its end.
func hears(t *testing.T, s *Session, text string) (evs []Event) {
	t.Helper()
	r, err := s.StartTurn(t.Context(), text)
	if err != nil || r.TurnID == "" {
		t.Fatalf("StartTurn = %+v, %v", r, err)
	}
	return toEnd(t, s, r.TurnID)
}

func toEnd(t *testing.T, s *Session, id string) (evs []Event) {
	t.Helper()
	for {
		ev := next(t, s)
		if ev.ID != id {
			continue
		}
		evs = append(evs, ev)
		switch ev.Msg.(type) {
		case TurnComplete, TurnAborted:
			return evs
		}
	}
}

// ended is how the turn that reported evs did.
func ended(evs []Event) TurnComplete {
	done, _ := evs[len(evs)-1].Msg.(TurnComplete)
	return done
}

// isAnd says whether items are before, to the last note, and then what the user said.
func isAnd(t *testing.T, items, before []codexapi.Item, said string) bool {
	t.Helper()
	n := len(before)
	return len(items) == n+1 && onFile(t, items[:n]) == onFile(t, before) && textOf(items[n]) == said
}

func of[E engine.Event](evs []Event) (out []E) {
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := te.Event.(E); ok {
				out = append(out, e)
			}
		}
	}
	return out
}

// TestBeforeTurn: what the user says takes the conversation over the line. What was
// there before is summed up, without a word of what they said; that comes after the
// summary, as they said it, and is what the model answers. A token less, and nothing
// happens.
func TestBeforeTurn(t *testing.T) {
	const asks = "接着把 b 也改了"
	const counted = 1500 // worked's
	more := tokencount.Item(codexapi.UserMessage(asks))
	for _, tt := range []struct {
		name string
		line int64
		over bool
	}{{"under", counted + more + 1, false}, {"on the line", counted + more, true}} {
		t.Run(tt.name, func(t *testing.T) {
			replies := []modeltest.Reply{withUsage(modeltest.Answer("好。"), 400)}
			if tt.over {
				replies = append([]modeltest.Reply{sums(1700)}, replies...)
			}
			s, m, path := worked(t, window(100_000, tt.line), replies...)
			before := s.history.ForPrompt()
			evs := hears(t, s, asks)
			if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好。" || done.Result.Requests != len(replies) {
				t.Fatalf("TurnComplete %+v", done)
			}
			ps := m.Prompts()
			if !tt.over {
				if got, want := happened(evs), []string{"request 1", "complete"}; !slices.Equal(got, want) {
					t.Errorf("events %q, want %q", got, want)
				}
				return
			}
			if got, want := happened(evs), []string{"compacting pre_turn", "request 1", "compacted pre_turn", "request 2", "complete"}; !slices.Equal(got, want) {
				t.Errorf("events %q, want %q", got, want)
			}
			c := of[engine.Compacting](evs)[0]
			if c.Line != tt.line || c.Counted != tt.line || c.Size.Total() != tt.line || c.Size.Window != 95_000 {
				t.Errorf("Compacting %+v", c)
			}
			if sum := ps[2]; !asksToSum(sum) || len(sum.Input) != len(before)+1 || !hasPrefix(t, sum.Input, before) {
				t.Errorf("the summary is asked for with %q", describeItems(sum.Input))
			}
			in := ps[3].Input
			if at := fragment.Last(in, fragment.ConversationSummary); at != len(in)-2 || textOf(in[len(in)-1]) != asks {
				t.Errorf("the turn asks with %q", describeItems(in))
			}
			if _, saved := fromFile(t, path); saved != now(t, s) || s.window != 1 {
				t.Errorf("the file has\n%s\nwindow %d", saved, s.window)
			}
			if s.last.first != 390 || s.last.tokens != 400 {
				t.Errorf("last %+v", s.last)
			}
		})
	}
}

// TestBeforeTurnFails: whatever comes of the summary, nothing is lost: neither what was
// there, nor what the user has just said; not in memory, and not in the file. The turn
// says so, and the next one goes on from there.
func TestBeforeTurnFails(t *testing.T) {
	quota := &codexapi.APIError{StatusCode: 429, Code: "insufficient_quota", Message: "no money"}
	for _, tt := range []struct {
		name     string
		reply    modeltest.Reply
		requests int
	}{
		{"nothing in it", modeltest.Items(), 3},
		{"only a call", modeltest.Calls(modeltest.Call("call_9", "lookup", `{}`)), 3},
		{"the quota is used up", modeltest.Fail(quota), 1},
		{"too long for the server", modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"}), 1},
		{"no network", modeltest.Fail(errors.New("connection refused")), 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, path := worked(t, window(100_000, 1500), append(slices.Repeat([]modeltest.Reply{tt.reply}, tt.requests), sums(1600), withUsage(modeltest.Answer("好。"), 400))...)
			before, last := s.history.ForPrompt(), s.last
			done := ended(hears(t, s, "第二件"))
			if done.Err == nil || !strings.Contains(done.Err.Error(), "is as it was") || done.Result.Requests != tt.requests {
				t.Fatalf("TurnComplete %+v", done)
			}
			if items := s.history.ForPrompt(); !isAnd(t, items, before, "第二件") || s.last != last || s.window != 0 {
				t.Errorf("the conversation is %q, last %+v, window %d", describeItems(items), s.last, s.window)
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Errorf("the file has\n%s", saved)
			}
			if tt.name == "the quota is used up" && !errors.Is(done.Err, error(quota)) {
				t.Errorf("%v is not the server's", done.Err)
			}
			if done := ended(hears(t, s, "再来")); done.Err != nil {
				t.Fatal(done.Err)
			}
			ps := m.Prompts()
			if in := ps[len(ps)-1].Input; !slices.ContainsFunc(in, func(it codexapi.Item) bool { return textOf(it) == "第二件" }) {
				t.Errorf("the next turn asks with %q", describeItems(in))
			}
		})
	}
}

// TestBeforeTurnStopped: Esc while the summary is written. What the user said is there,
// and the marker, for the turn they started is stopped.
func TestBeforeTurnStopped(t *testing.T) {
	g := modeltest.NewGate()
	s, _, path := worked(t, window(100_000, 1500), sums(1600).Hold(1, g))
	before := s.history.ForPrompt()
	r, err := s.StartTurn(t.Context(), "第二件")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if _, saved := fromFile(t, path); !strings.Contains(saved, "第二件") { // were the process to die now
		t.Errorf("the file has\n%s", saved)
	}
	submit(t, s, Interrupt{})
	evs := toEnd(t, s, r.TurnID)
	if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok {
		t.Fatalf("the turn ended with %+v", evs[len(evs)-1])
	}
	items := s.history.ForPrompt()
	if !isAnd(t, items[:len(items)-1], before, "第二件") || s.window != 0 {
		t.Errorf("the conversation is %q", describeItems(items))
	}
	if k, _ := fragment.KindOf(items[len(items)-1]); k != fragment.TurnAborted {
		t.Errorf("no marker: %+v", items[len(items)-1])
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestWithinTurn: a tool's output takes the conversation over the line. It is summed
// up, the output in it; the turn goes on from the summary, with nobody saying a word;
// and what the user said meanwhile is the last thing in the first request after it.
func TestWithinTurn(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t,
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 700),
		sums(2000).Hold(1, g),
		withUsage(modeltest.Calls(modeltest.Call("call_2", "lookup", `{"q":"b"}`)), 500),
		withUsage(modeltest.Answer("都改完了。"), 600),
	)
	cfg := config(m)
	cfg.Engine.RunTool = func(_ context.Context, c codexapi.Item) string {
		if c.CallID == "call_1" {
			return long
		}
		return "ok"
	}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	window(100_000, 1500)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	r, err := s.StartTurn(t.Context(), "把 a 和 b 都改了")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if _, err := s.Steer(t.Context(), "别动 legacy/", r.TurnID); err != nil {
		t.Fatal(err)
	}
	g.Open()
	evs := toEnd(t, s, r.TurnID)
	if got, want := happened(evs), []string{"request 1", "compacting mid_turn", "request 2", "compacted mid_turn", "input 别动 legacy/", "request 3", "request 4", "complete"}; !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
	if done := ended(evs); done.Err != nil || done.Result.LastMessage != "都改完了。" || done.Result.Requests != 4 {
		t.Errorf("TurnComplete %+v", done)
	}
	ps := m.Prompts()
	if in := ps[1].Input; !asksToSum(ps[1]) || !slices.ContainsFunc(in, func(it codexapi.Item) bool { return it.IsToolOutput() && it.CallID == "call_1" }) {
		t.Errorf("the summary is asked for with %q", describeItems(in))
	}
	in := ps[2].Input
	at := fragment.Last(in, fragment.ConversationSummary)
	if at < 0 || at != len(in)-2 || textOf(in[at+1]) != "别动 legacy/" || slices.ContainsFunc(in, codexapi.Item.IsToolOutput) {
		t.Errorf("the turn goes on with %q", describeItems(in))
	}
	var windows []string
	for _, md := range m.Metas() {
		_, n, _ := strings.Cut(md.WindowID, ":")
		windows = append(windows, n)
	}
	if want := []string{"0", "0", "1", "1"}; !slices.Equal(windows, want) {
		t.Errorf("windows %q, want %q", windows, want)
	}
	if _, saved := fromFile(t, cfg.Rollout.Path()); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// midTurn is a session in the middle of a turn: the model asked for a call, the user
// said something while it ran, and the call's output takes the conversation over the
// line. The replies are those to what comes then, to the request for a summary first.
// before is the conversation as the turn began.
func midTurn(t *testing.T, replies ...modeltest.Reply) (s *Session, path, id string, before []codexapi.Item) {
	t.Helper()
	running, said := make(chan struct{}), make(chan struct{})
	s, _, path = worked(t, func(c *Config) {
		window(100_000, 1600)(c)
		c.Engine.RunTool = func(_ context.Context, call codexapi.Item) string {
			if call.CallID == "call_2" {
				close(running)
				<-said
			}
			return long
		}
	}, append([]modeltest.Reply{withUsage(modeltest.Calls(modeltest.Call("call_2", "lookup", `{"q":"b"}`)), 1550)}, replies...)...)
	before = s.history.ForPrompt()
	r, err := s.StartTurn(t.Context(), "还有")
	if err != nil {
		t.Fatal(err)
	}
	<-running
	if _, err := s.Steer(t.Context(), "快点", r.TurnID); err != nil {
		t.Fatal(err)
	}
	close(said)
	return s, path, r.TurnID, before
}

// TestWithinTurnFails: the turn ends there. The work of so far is all in the
// conversation, and so is what the user said meanwhile.
func TestWithinTurnFails(t *testing.T) {
	for _, tt := range []struct {
		name  string
		reply modeltest.Reply
		times int
	}{
		{"nothing in it", modeltest.Items(), 3},
		{"only a call", modeltest.Calls(modeltest.Call("call_9", "lookup", `{}`)), 3},
		{"the quota is used up", modeltest.Fail(&codexapi.APIError{StatusCode: 429, Code: "insufficient_quota", Message: "no money"}), 1},
		{"no network", modeltest.Fail(errors.New("connection refused")), 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, path, id, before := midTurn(t, append(slices.Repeat([]modeltest.Reply{tt.reply}, tt.times), sums(1700), modeltest.Answer("好。"))...)
			done := ended(toEnd(t, s, id))
			if done.Err == nil || !strings.Contains(done.Err.Error(), "is as it was") || done.Result.Requests != 1+tt.times {
				t.Fatalf("TurnComplete %+v", done)
			}
			items := s.history.ForPrompt()
			if len(items) != len(before)+4 || !hasPrefix(t, items, before) || textOf(items[len(items)-1]) != "快点" || !items[len(items)-2].IsToolOutput() {
				t.Errorf("the conversation is %q", describeItems(items))
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Errorf("the file has\n%s", saved)
			}
			if done := ended(hears(t, s, "再来")); done.Err != nil {
				t.Error(done.Err)
			}
		})
	}
}

// TestWithinTurnStopped: Esc while the summary is written, in the middle of the work.
// That is all there, with the marker; what the user said meanwhile and nobody read is
// gone with the turn, as when any turn is stopped.
func TestWithinTurnStopped(t *testing.T) {
	g := modeltest.NewGate()
	s, path, id, before := midTurn(t, sums(1700).Hold(1, g))
	g.Wait(t)
	submit(t, s, Interrupt{})
	evs := toEnd(t, s, id)
	if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok {
		t.Fatalf("the turn ended with %+v", evs[len(evs)-1])
	}
	items := s.history.ForPrompt()
	if !hasPrefix(t, items, before) || !slices.ContainsFunc(items, func(it codexapi.Item) bool { return it.IsToolOutput() && it.CallID == "call_2" }) || s.window != 0 {
		t.Errorf("the conversation is %q", describeItems(items))
	}
	if slices.ContainsFunc(items, func(it codexapi.Item) bool { return textOf(it) == "快点" }) {
		t.Errorf("what nobody read is there: %q", describeItems(items))
	}
	if k, _ := fragment.KindOf(items[len(items)-1]); k != fragment.TurnAborted {
		t.Errorf("no marker: %+v", items[len(items)-1])
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestWithinTurnSuspended: the turn is put away while the summary is written, and goes
// on in another process. There it is as long as it was: it is made short, and goes on
// with the work.
func TestWithinTurnSuspended(t *testing.T) {
	g := modeltest.NewGate()
	s, path, id, _ := midTurn(t, sums(1700).Hold(1, g))
	g.Wait(t)
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != id {
		t.Fatalf("Suspend = %+v, %v", out, err)
	}
	m := modeltest.New(t, sums(1700), withUsage(modeltest.Answer("都改完了。"), 600))
	cfg := config(m)
	window(100_000, 1600)(&cfg)
	s, _ = resume(t, path, cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	if _, err := s.RecoverTurn(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	evs := toEnd(t, s, id)
	if got, want := happened(evs), []string{"compacting mid_turn", "request 1", "compacted mid_turn", "request 2", "complete"}; !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
	if done := ended(evs); done.Err != nil || done.Result.LastMessage != "都改完了。" {
		t.Errorf("TurnComplete %+v", done)
	}
	if in := m.Prompts()[0].Input; !slices.ContainsFunc(in, func(it codexapi.Item) bool { return it.IsToolOutput() && it.CallID == "call_2" }) {
		t.Errorf("the summary is asked for with %q", describeItems(in))
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestGoesOn: a conversation that is made short again and again, for the work goes on:
// each time it has room for two replies. That is no reason to stop.
func TestGoesOn(t *testing.T) {
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		switch {
		case asksToSum(p):
			return weighed(p, sums(0))
		case n < 40:
			return weighed(p, modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", `{"q":"a"}`)))
		}
		return weighed(p, modeltest.Answer("完了。"))
	})
	cfg := config(m)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return strings.Repeat(long, 2) }
	window(20_000, 6_000)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	evs := hears(t, s, "查一下")
	if done := ended(evs); done.Err != nil || done.Result.LastMessage != "完了。" || len(of[engine.Compacted](evs)) < 5 {
		t.Errorf("TurnComplete %+v, made short %d times", done, len(of[engine.Compacted](evs)))
	}
}

// TestRestoreFirst: a session read back from its file knows what the first request had
// since the conversation was last made short.
func TestRestoreFirst(t *testing.T) {
	s, _, path := worked(t, window(100_000, 1500), sums(1700), withUsage(modeltest.Answer("好。"), 400), withUsage(modeltest.Answer("好。"), 500))
	hears(t, s, "再来")
	hears(t, s, "还有")
	if r, _ := fromFile(t, path); r.last != s.last || r.last.first != 390 {
		t.Errorf("last %+v, want %+v", r.last, s.last)
	}
}

// TestReplacedWhileShort: the host replaces its tools while the summary is written. The
// summary was asked for with the old ones, for all before it is in the server's cache
// with those; the turn goes on with the new, whether they go beside the conversation or
// in it, where nothing is left of the old.
func TestReplacedWhileShort(t *testing.T) {
	for _, declared := range []bool{false, true} {
		t.Run(fmt.Sprint("in the conversation: ", declared), func(t *testing.T) {
			g := modeltest.NewGate()
			m := modeltest.New(t, withUsage(modeltest.Calls(tillCall("c1", "order")), 1500), sums(1600).Hold(1, g), withUsage(modeltest.Calls(tillCall("c2", "refund")), 400), modeltest.Answer("好了。"))
			cfg := declaring(m, hostTools(t, atTill("order:Shows")))
			cfg.IncrementalTools = declared
			cfg.Lookup = func(slug string) models.Info {
				return models.Info{Slug: slug, ContextWindow: 100_000, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: 1500, UseResponsesLite: declared}
			}
			s := Start(t.Context(), cfg)
			defer func() { _ = s.ShutdownAndWait(context.Background()) }()
			begin(t, s, "退 35 元")
			id, _ := hostCall(t, s)
			respond(t, s, hostSays(id, "c1", long))
			g.Wait(t)
			replace(t, s, hostTools(t, atTill("refund:Pays")))
			g.Open()
			if id2, call := hostCall(t, s); id2 != id || call.CallID != "c2" {
				t.Fatalf("%s: %+v", id2, call)
			}
			respond(t, s, hostSays(id, "c2", "退了"))
			if done := complete(t, s, id); done.Err != nil || done.Result.Requests != 4 {
				t.Fatalf("TurnComplete %+v", done)
			}
			ps := m.Prompts()
			if got, want := []string{told(ps[1].Tools), told(ps[2].Tools)}, []string{"till.order:Shows", "till.refund:Pays"}; !slices.Equal(got, want) {
				t.Errorf("the tools are %q, want %q", got, want)
			}
			if in := strings.Join(story(ps[2]), "\n"); strings.Contains(in, "give till.order") || strings.Contains(in, "give till.refund:Pays") != declared || !strings.Contains(in, "把 a 改名成 b") {
				t.Errorf("the turn goes on with\n%s", in)
			}
		})
	}
}

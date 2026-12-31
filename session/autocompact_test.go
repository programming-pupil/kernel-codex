package session

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/environment"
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
	return withUsage(modeltest.Items(modeltest.Message("final_answer", aSummary)), n)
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

// TestBeforeTurnTold: what the model has to be told again, where it works, comes after
// the summary and before what the user said. Theirs are the last words.
func TestBeforeTurnTold(t *testing.T) {
	s, m, path := worked(t, func(c *Config) {
		window(100_000, 1500)(c)
		c.Environment = &environment.Config{NoTime: true}
	}, sums(1700), withUsage(modeltest.Answer("好。"), 400))
	if done := ended(hears(t, s, "第二件")); done.Err != nil {
		t.Fatal(done.Err)
	}
	in := m.Prompts()[3].Input
	n := len(in)
	if at := fragment.Last(in, fragment.ConversationSummary); at != n-3 || fragment.Last(in, fragment.EnvironmentContext) != n-2 || textOf(in[n-1]) != "第二件" {
		t.Errorf("the turn asks with %q", describeItems(in))
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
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
		{"too long for the server", modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"}), 3}, // shorter each time (Lesson 97)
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
	for _, steered := range []bool{false, true} {
		t.Run(fmt.Sprintf("steered %t", steered), func(t *testing.T) { beforeTurnStopped(t, steered) })
	}
}

func beforeTurnStopped(t *testing.T, steered bool) {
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
	if steered { // nobody read it: gone with the turn
		if _, err := s.Steer(t.Context(), "快点", r.TurnID); err != nil {
			t.Fatal(err)
		}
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

// TestBeforeTurnSteered: the user says something more while the summary is written. The
// first request after it ends with that, and what they said before it is there too.
func TestBeforeTurnSteered(t *testing.T) {
	g := modeltest.NewGate()
	s, m, path := worked(t, window(100_000, 1500), sums(1600).Hold(1, g), withUsage(modeltest.Answer("好。"), 400))
	r, err := s.StartTurn(t.Context(), "第二件")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if _, err := s.Steer(t.Context(), "快点", r.TurnID); err != nil {
		t.Fatal(err)
	}
	g.Open()
	if done := ended(toEnd(t, s, r.TurnID)); done.Err != nil || done.Result.Requests != 2 {
		t.Fatalf("TurnComplete %+v", done)
	}
	in := m.Prompts()[3].Input
	if n := len(in); textOf(in[n-1]) != "快点" || textOf(in[n-2]) != "第二件" || fragment.Last(in, fragment.ConversationSummary) < 0 {
		t.Errorf("it is asked with %q", describeItems(in))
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

// TestWithinTurnTold: where it works goes with the conversation, and the model is told
// again: after the summary, and before what the user said meanwhile. The client hears of
// it, as of all that goes into the conversation.
func TestWithinTurnTold(t *testing.T) {
	g := modeltest.NewGate()
	s, m, path := worked(t, func(c *Config) {
		window(100_000, 1600)(c)
		c.Environment = &environment.Config{NoTime: true}
	}, withUsage(modeltest.Calls(modeltest.Call("call_2", "lookup", `{"q":"b"}`)), 1550), sums(1700).Hold(1, g), withUsage(modeltest.Answer("都改完了。"), 600))
	r, err := s.StartTurn(t.Context(), "还有")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if _, err := s.Steer(t.Context(), "快点", r.TurnID); err != nil {
		t.Fatal(err)
	}
	g.Open()
	evs := toEnd(t, s, r.TurnID)
	in := m.Prompts()[4].Input
	n := len(in)
	if fragment.Last(in, fragment.ConversationSummary) != n-3 || fragment.Last(in, fragment.EnvironmentContext) != n-2 || textOf(in[n-1]) != "快点" {
		t.Fatalf("the turn goes on with %q", describeItems(in))
	}
	if !slices.ContainsFunc(of[engine.InputRecorded](evs), func(e engine.InputRecorded) bool { return textOf(e.Item) == textOf(in[n-2]) }) {
		t.Errorf("nobody heard that the environment was told: %q", happened(evs))
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestWithinTurnDropped: made short twice in one turn, and each time the first of what
// the user said does not fit any more. The second time counts on from the first.
func TestWithinTurnDropped(t *testing.T) {
	m := modeltest.New(t,
		withUsage(modeltest.Answer("好。"), 500),
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 6_000),
		sums(6_100),
		withUsage(modeltest.Calls(modeltest.Call("call_2", "lookup", `{"q":"b"}`)), 6_000),
		sums(6_100),
		withUsage(modeltest.Answer("都改完了。"), 600),
	)
	cfg := config(m)
	ids := make(chan string, 1)
	var s *Session
	cfg.Engine.RunTool = func(ctx context.Context, c codexapi.Item) string {
		if c.CallID == "call_1" {
			if _, err := s.Steer(ctx, "三"+strings.Repeat("字", 2_600), <-ids); err != nil {
				t.Error(err)
			}
		}
		return long
	}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	window(8_000, 5_500)(&cfg)
	s = Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	hears(t, s, "一"+strings.Repeat("字", 2_600))
	r, err := s.StartTurn(t.Context(), "二"+strings.Repeat("字", 2_600))
	if err != nil {
		t.Fatal(err)
	}
	ids <- r.TurnID
	evs := toEnd(t, s, r.TurnID)
	if done := ended(evs); done.Err != nil || len(of[engine.Compacted](evs)) != 2 {
		t.Fatalf("events %q, TurnComplete %+v", happened(evs), done)
	}
	if saved, _ := fromFile(t, cfg.Rollout.Path()); saved.dropped != 2 || s.dropped != 2 {
		t.Errorf("%d of the user's messages are gone, %d in the file; want 2", s.dropped, saved.dropped)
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

// TestNotForEver: a server whose every answer has the conversation too long again. The
// turn ends all the same, soon, and says why.
func TestNotForEver(t *testing.T) {
	calls := func(n int) modeltest.Reply {
		return modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", `{"q":"a"}`))
	}
	huge := strings.Repeat("一行没有用的输出\n", 1000)
	for _, tt := range []struct {
		name   string
		output string
		reply  func(n int, p model.Prompt) modeltest.Reply
		most   int
		part   string
	}{
		{"it counts more than there is", "ok", func(n int, p model.Prompt) modeltest.Reply { // openai/codex#70790
			if asksToSum(p) {
				return sums(9_000)
			}
			return withUsage(calls(n), 9_000)
		}, 7, PartUnknown},
		{"every output is too long", huge, func(n int, p model.Prompt) modeltest.Reply {
			if asksToSum(p) {
				return weighed(p, sums(0))
			}
			return weighed(p, calls(n))
		}, 7, PartWork},
		{"and no summary ever comes", huge, func(n int, p model.Prompt) modeltest.Reply {
			if asksToSum(p) {
				return withUsage(modeltest.Items(), 9_000)
			}
			return withUsage(calls(n), 9_000)
		}, 4, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
				if n > 100 {
					return modeltest.Fail(errors.New("for ever"))
				}
				return tt.reply(n, p)
			})
			cfg := config(m)
			cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return tt.output }
			window(20_000, 5_000)(&cfg)
			s := Start(t.Context(), cfg)
			defer func() { _ = s.ShutdownAndWait(context.Background()) }()
			evs := hears(t, s, "查一下")
			done := ended(evs)
			if n := len(m.Prompts()); done.Err == nil || n > tt.most || done.Result.Requests != n {
				t.Errorf("%d requests, want %d at most: TurnComplete %+v\n%q", n, tt.most, done, happened(evs))
			}
			var full *NoRoomError
			if tt.part != "" && (!errors.As(done.Err, &full) || full.Times != 3 || full.Parts[0].What != tt.part) {
				t.Errorf("it stopped for %v, want %s first", done.Err, tt.part)
			}
		})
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

// TestGoesOnFromZero: too long again after one reply, twice, and then the work gets on:
// that starts the count again.
func TestGoesOnFromZero(t *testing.T) {
	after := []int{1, 1, 3, 1, 1, 2, 1, 1} // so many replies from one summary to the next
	left, n := 1, 0
	m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		if asksToSum(p) {
			if left = 0; len(after) > 0 {
				left, after = after[0], after[1:]
			}
			return sums(7_100)
		}
		if left--; left < 0 {
			return withUsage(modeltest.Answer("完了。"), 500)
		}
		used := 500
		if left == 0 {
			used = 7_000
		}
		n++
		return withUsage(modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", `{"q":"a"}`)), used)
	})
	cfg := config(m)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return long }
	window(20_000, 6_000)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	evs := hears(t, s, "查一下")
	if done := ended(evs); done.Err != nil || done.Result.LastMessage != "完了。" || len(of[engine.Compacted](evs)) != 9 {
		t.Errorf("TurnComplete %+v, made short %d times", done, len(of[engine.Compacted](evs)))
	}
}

// TestNoRoom: what cannot be made short does not fit. That is known before a request is
// sent for it, and none is; and what takes the room is said.
func TestNoRoom(t *testing.T) {
	big := codexapi.Tool{Type: "function", Name: "big", Description: strings.Repeat("one more thing it can do. ", 2_000), Parameters: []byte(`{"type":"object"}`)}
	paste := strings.Repeat("一行贴进来的日志\n", 2_000)
	for _, tt := range []struct {
		name   string
		change func(*Config)
		says   string
		alone  bool
		part   string
		advice string
	}{
		{"what the user pasted", nil, paste, true, PartUser, "Put what is long into a file"},
		{"the tools", func(c *Config) { c.Engine.Tools = append(c.Engine.Tools, big) }, "再来", true, PartTools, "Turn off tools"},
		{"what the model is told", func(c *Config) { c.DeveloperInstructions = paste }, "再来", true, PartTold, "Shorten AGENTS.md"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t)
			cfg := config(m)
			window(10_000, 0)(&cfg)
			if tt.change != nil {
				tt.change(&cfg)
			}
			s := Start(t.Context(), cfg)
			defer func() { _ = s.ShutdownAndWait(context.Background()) }()
			before := now(t, s)
			done := ended(hears(t, s, tt.says))
			var full *NoRoomError
			if !errors.As(done.Err, &full) || full.Alone != tt.alone || full.Parts[0].What != tt.part || !strings.Contains(full.Error(), tt.advice) || done.Result.Requests != 0 {
				t.Fatalf("TurnComplete %+v", done)
			}
			if now(t, s) != before {
				t.Errorf("the conversation is\n%s", now(t, s))
			}
		})
	}
}

// TestNoRoomLeft: what the user says while the turn runs does not fit any more, even with
// all before it summed up: the summary is not asked for. It is in the conversation, as
// is all the turn did.
func TestNoRoomLeft(t *testing.T) {
	g := modeltest.NewGate()
	s, m, path := worked(t, window(20_000, 0), withUsage(modeltest.Calls(modeltest.Call("call_2", "lookup", `{}`)), 1600).Hold(1, g))
	paste := strings.Repeat("一行贴进来的日志\n", 4_000)
	r, err := s.StartTurn(t.Context(), "再来")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if _, err := s.Steer(t.Context(), paste, r.TurnID); err != nil {
		t.Fatal(err)
	}
	g.Open()
	done := ended(toEnd(t, s, r.TurnID))
	var full *NoRoomError
	if !errors.As(done.Err, &full) || full.Alone || full.Times != 0 || full.Parts[0].What != PartUser || !strings.Contains(full.Error(), "does not help") || done.Result.Requests != 1 || len(m.Prompts()) != 3 {
		t.Fatalf("TurnComplete %+v", done)
	}
	items := s.history.ForPrompt()
	if textOf(items[len(items)-1]) != paste || !items[len(items)-2].IsToolOutput() {
		t.Errorf("the conversation is %.300q", describeItems(items))
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%.2000s", saved)
	}
}

// TestNoRoomForThis: what the user pastes to start a turn would fit by itself, but not
// with what they said before, which stays. No summary is asked for: it would be paid for
// and be of no use.
func TestNoRoomForThis(t *testing.T) {
	m := modeltest.New(t, withUsage(modeltest.Answer("好。"), 5_000))
	cfg := config(m)
	window(20_000, 0)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	hears(t, s, about(4_500))
	paste := about(15_000)
	done := ended(hears(t, s, paste))
	var full *NoRoomError
	if !errors.As(done.Err, &full) || full.Alone || full.Times != 0 || full.Parts[0].What != PartUser || done.Result.Requests != 0 {
		t.Fatalf("TurnComplete %+v", done)
	}
	items := s.history.ForPrompt()
	if textOf(items[len(items)-1]) != paste || s.window != 0 {
		t.Errorf("the conversation is %.300q", describeItems(items))
	}
}

// about is a message of about that many tokens.
func about(tokens int64) string {
	const line = "一行贴进来的日志\n"
	return strings.Repeat(line, int(tokens*1_000/tokencount.Item(codexapi.UserMessage(strings.Repeat(line, 1_000)))))
}

// TestFirstOverLine: the first thing the user says is over the line, and not over the
// window. There is nothing to make short: it is sent.
func TestFirstOverLine(t *testing.T) {
	m := modeltest.New(t, withUsage(modeltest.Answer("好。"), 18_500))
	cfg := config(m)
	window(20_000, 0)(&cfg)
	cfg.Environment = &environment.Config{NoTime: true}
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	evs := hears(t, s, about(18_300))
	if done := ended(evs); done.Err != nil || done.Result.Requests != 1 || len(of[engine.Compacting](evs)) != 0 {
		t.Errorf("TurnComplete %+v", done)
	}
}

// TestOnlyWords: what the user says is all there is, but for a word back. Their words stay
// as they are, and so no summary would make it shorter: none is asked for, though more
// came than the line takes since the first request.
func TestOnlyWords(t *testing.T) {
	m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply { return weighed(p, modeltest.Answer("好。")) })
	cfg := config(m)
	window(100_000, 2_000)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	for i := range 5 {
		if evs := hears(t, s, about(1_000)); ended(evs).Err != nil || len(of[engine.Compacting](evs)) != 0 {
			t.Errorf("turn %d: events %q, %v", i+1, happened(evs), ended(evs).Err)
		}
	}
}

// TestPastedAgain: a turn that fails keeps what the user said. They paste it again, and
// again, and there is nothing but their words in the conversation, more than the window
// holds. Of those a part goes, too: it is made short, and the turn goes on.
func TestPastedAgain(t *testing.T) {
	down := modeltest.Fail(&codexapi.APIError{StatusCode: 401, Message: "no"})
	m := modeltest.New(t, down, down, sums(12_500), withUsage(modeltest.Answer("好。"), 8_000))
	cfg := config(m)
	window(20_000, 0)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	paste := about(6_500)
	for range 2 {
		if done := ended(hears(t, s, paste)); done.Err == nil {
			t.Fatal("it did not fail")
		}
	}
	if done := ended(hears(t, s, paste)); done.Err != nil || done.Result.LastMessage != "好。" {
		t.Fatalf("TurnComplete %+v", done)
	}
	if in := m.Prompts()[3].Input; textOf(in[len(in)-1]) != paste || fragment.Last(in, fragment.ConversationSummary) != len(in)-2 {
		t.Errorf("it is asked with %.300q", describeItems(in))
	}
}

// TestNoSummaryShorter: the line is a little over what stays in any case, and a summary
// is longer than the little that was done. It is tried once a turn, and said: the
// turn goes on, and what comes after that is counted. If the window does not hold it
// as it is, the turn stops.
func TestNoSummaryShorter(t *testing.T) {
	wordy := modeltest.Items(modeltest.Message("final_answer", "## Task\n"+about(3_000)))
	t.Run("over the line", func(t *testing.T) {
		m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
			switch {
			case asksToSum(p):
				return weighed(p, wordy)
			case n < 9:
				return weighed(p, modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", `{"q":"a"}`)))
			}
			return weighed(p, modeltest.Answer("好。"))
		})
		cfg := config(m)
		cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return about(100) }
		window(100_000, 2_300)(&cfg)
		s := Start(t.Context(), cfg)
		defer func() { _ = s.ShutdownAndWait(context.Background()) }()
		evs := hears(t, s, about(2_000))
		if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好。" || len(of[engine.Compacting](evs)) != 1 {
			t.Errorf("events %q, TurnComplete %+v", happened(evs), done)
		}
		if w := of[engine.Warning](evs); len(w) != 1 || !strings.Contains(w[0].Message, "over the line") {
			t.Errorf("warnings %q", w)
		}
	})
	t.Run("over the window", func(t *testing.T) {
		m := modeltest.New(t,
			withUsage(modeltest.Items(modeltest.Message("commentary", about(19_000)), modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 19_100),
			withUsage(modeltest.Items(modeltest.Message("final_answer", "## Task\n"+about(19_500))), 19_600))
		cfg := config(m)
		window(20_000, 0)(&cfg)
		s := Start(t.Context(), cfg)
		defer func() { _ = s.ShutdownAndWait(context.Background()) }()
		var full *NoRoomError
		if done := ended(hears(t, s, "查一下")); !errors.As(done.Err, &full) || full.Times != 0 || full.Parts[0].What != PartWork || done.Result.Requests != 2 {
			t.Errorf("TurnComplete %+v", done)
		}
	})
}

// TestSummaryOverLine: the summary by itself is over the line. No other would be
// shorter, as far as anybody knows: the turns after it do not ask for one each.
func TestSummaryOverLine(t *testing.T) {
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		switch {
		case asksToSum(p):
			return weighed(p, modeltest.Items(modeltest.Message("final_answer", "## Task\n"+about(3_000))))
		case n == 1:
			return weighed(p, modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)))
		}
		return weighed(p, modeltest.Answer("好。"))
	})
	cfg := config(m)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return about(5_000) }
	window(100_000, 2_500)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	for i, want := range []int{1, 0, 0} {
		evs := hears(t, s, "再来")
		if done := ended(evs); done.Err != nil || len(of[engine.Compacting](evs)) != want {
			t.Errorf("turn %d: events %q, TurnComplete %+v", i+1, happened(evs), done)
		}
		if w := of[engine.Warning](evs); want == 0 && (len(w) != 1 || !strings.Contains(w[0].Message, "("+PartSummary+" ")) {
			t.Errorf("turn %d: warnings %q", i+1, w)
		}
	}
}

// TestLineTooLow: the line is under what stays in any case. The conversation is not made
// short before every request for that: what comes after is counted. The user is told
// once a turn.
func TestLineTooLow(t *testing.T) {
	big := codexapi.Tool{Type: "function", Name: "big", Description: strings.Repeat("one more thing it can do. ", 400), Parameters: []byte(`{"type":"object"}`)}
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if asksToSum(p) {
			return weighed(p, sums(0))
		}
		if n%5 != 0 {
			return weighed(p, modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", `{"q":"a"}`)))
		}
		return weighed(p, modeltest.Answer("好。"))
	})
	cfg := config(m)
	cfg.Engine.Tools = append(cfg.Engine.Tools, big)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return "ok" }
	window(100_000, 1_000)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	for range 3 {
		evs := hears(t, s, "查一下")
		if got := happened(evs); ended(evs).Err != nil || slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "comp") && s != "complete" }) {
			t.Fatalf("events %q, %v", got, ended(evs).Err)
		}
		if w := of[engine.Warning](evs); len(w) != 1 || !strings.Contains(w[0].Message, "at 1000 tokens") || !strings.Contains(w[0].Message, "("+PartTools+" ") {
			t.Errorf("warnings %q", w)
		}
	}
	if evs := hears(t, s, strings.Repeat("一行贴进来的日志\n", 200)); len(of[engine.Compacted](evs)) != 1 { // now 1,000 did come since
		t.Errorf("events %q", happened(evs))
	}
}

// TestAfterTurn: the answer is there, the user has said nothing more, and the
// conversation is over the line for that. As it comes, that is not looked at.
func TestAfterTurn(t *testing.T) {
	for _, tt := range []struct {
		name    string
		percent int
		used    int
		want    []string
	}{
		{"as it comes", 0, 80_000, []string{"request 1", "complete"}},
		{"under", 50, 47_499, []string{"request 1", "complete"}},
		{"over", 50, 47_500, []string{"request 1", "compacting post_turn", "request 2", "compacted post_turn", "complete"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			replies := []modeltest.Reply{withUsage(modeltest.Answer("好。"), tt.used)}
			if len(tt.want) > 2 {
				replies = append(replies, sums(tt.used))
			}
			s, _, path := worked(t, func(c *Config) { window(100_000, 0)(c); c.AutoCompact.AfterTurn = tt.percent }, replies...)
			evs := hears(t, s, "再来")
			if got := happened(evs); !slices.Equal(got, tt.want) {
				t.Errorf("events %q, want %q", got, tt.want)
			}
			if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好。" || done.Result.Requests != len(replies) {
				t.Errorf("TurnComplete %+v", done)
			}
			if _, saved := fromFile(t, path); saved != now(t, s) || int(s.window) != len(replies)-1 {
				t.Errorf("the file has\n%s\nwindow %d", saved, s.window)
			}
		})
	}
}

// tidied is a session in a turn whose answer, "好。", came with used tokens: over the line
// for a turn's end, at 47,500. The replies are those to what comes then, to the request
// for a summary first. The model never answers "还有就停", until it is stopped; hard gets
// a value when it is asked that.
func tidied(t *testing.T, used int, replies ...modeltest.Reply) (s *Session, m *modeltest.Model, path, id string, hard chan struct{}) {
	t.Helper()
	hard = make(chan struct{}, 9)
	s, m, path = worked(t, func(c *Config) {
		window(100_000, 0)(c)
		c.AutoCompact.AfterTurn = 50
		c.Engine.Model = thinksOf{c.Engine.Model, "还有就停", hard}
	}, append([]modeltest.Reply{withUsage(modeltest.Answer("好。"), used)}, replies...)...)
	r, err := s.StartTurn(t.Context(), "再来")
	if err != nil {
		t.Fatal(err)
	}
	return s, m, path, r.TurnID, hard
}

// TestAfterTurnStands: the answer was given, and stays given, whatever becomes of the
// conversation afterwards.
func TestAfterTurnStands(t *testing.T) {
	const used = 92_000 // over the line for any request, too
	start := func(t *testing.T, replies ...modeltest.Reply) (*Session, *modeltest.Model, string, string) {
		s, m, path, id, _ := tidied(t, used, replies...)
		return s, m, path, id
	}
	kept := func(t *testing.T, s *Session, path string) {
		t.Helper()
		items := s.history.ForPrompt()
		if textOf(items[len(items)-1]) != "好。" || s.window != 0 {
			t.Errorf("the conversation is %q, window %d", describeItems(items), s.window)
		}
		if _, saved := fromFile(t, path); saved != now(t, s) {
			t.Errorf("the file has\n%s", saved)
		}
	}
	for _, tt := range []struct {
		name     string
		reply    modeltest.Reply
		requests int
		says     string
	}{
		{"nothing in the summary", modeltest.Items(), 3, "nothing"},
		{"only a call", modeltest.Calls(modeltest.Call("call_9", "lookup", `{}`)), 3, "called"},
		{"the quota is used up", modeltest.Fail(&codexapi.APIError{StatusCode: 429, Code: "insufficient_quota", Message: "no money"}), 1, "no money"},
		{"no network", modeltest.Fail(errors.New("connection refused")), 3, "refused"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _, path, id := start(t, slices.Repeat([]modeltest.Reply{tt.reply}, tt.requests)...)
			evs := toEnd(t, s, id)
			if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好。" || done.Result.Requests != 1+tt.requests {
				t.Errorf("TurnComplete %+v", done)
			}
			if w := of[engine.Warning](evs); len(w) != 1 || !strings.Contains(w[0].Message, tt.says) || !strings.Contains(w[0].Message, "is as it was") {
				t.Errorf("warnings %q", w)
			}
			kept(t, s, path)
		})
	}
	t.Run("stopped", func(t *testing.T) {
		g := modeltest.NewGate()
		s, _, path, id := start(t, sums(used).Hold(1, g))
		g.Wait(t)
		submit(t, s, Interrupt{})
		evs := toEnd(t, s, id)
		if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好。" || done.Result.Requests != 2 || len(of[engine.Warning](evs)) != 0 {
			t.Errorf("events %q, TurnComplete %+v", happened(evs), done)
		}
		kept(t, s, path)
	})
	t.Run("suspended", func(t *testing.T) {
		g := modeltest.NewGate()
		s, _, path, id := start(t, sums(used).Hold(1, g))
		g.Wait(t)
		out, err := s.Suspend(t.Context())
		if err != nil || out.NotSuspended != NotActive {
			t.Errorf("Suspend = %+v, %v", out, err)
		}
		if done := ended(toEnd(t, s, id)); done.Err != nil || done.Result.LastMessage != "好。" {
			t.Errorf("TurnComplete %+v", done)
		}
		kept(t, s, path)
	})
	t.Run("the user says something, and stops it", func(t *testing.T) {
		// Now it is at work again: what they said has no answer, and "好。" is not one.
		for _, when := range []string{"at once", "as the summary comes", "as the model thinks of it"} {
			g := modeltest.NewGate()
			s, _, path, id, thinks := tidied(t, used, sums(used).Hold(1, g))
			g.Wait(t)
			if _, err := s.Steer(t.Context(), "还有就停", id); err != nil {
				t.Fatal(err)
			}
			if when != "at once" { // the turn takes up what they said, or is about to
				g.Open()
			}
			if when == "as the model thinks of it" {
				within(t, "the model is asked", func() struct{} { return <-thinks })
			}
			submit(t, s, Interrupt{})
			evs := toEnd(t, s, id)
			if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok {
				t.Fatalf("%s: the turn ended with %+v", when, evs[len(evs)-1])
			}
			if n := len(of[engine.Compacting](evs)); n != 1 {
				t.Errorf("%s: made short %d times: events %q", when, n, happened(evs))
			}
			items := s.history.ForPrompt()
			if k, _ := fragment.KindOf(items[len(items)-1]); k != fragment.TurnAborted {
				t.Errorf("%s: no marker: %q", when, describeItems(items))
			}
			// In the history if the client heard that it went there, and only then:
			// else it puts the words back where they were typed.
			told := slices.Contains(happened(evs), "input 还有就停")
			if has := slices.ContainsFunc(items, func(it codexapi.Item) bool { return textOf(it) == "还有就停" }); has != told || told && when == "at once" {
				t.Errorf("%s: what they said is in the history: %t; the client was told so: %t", when, has, told)
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Errorf("%s: the file has\n%s", when, saved)
			}
		}
	})
	t.Run("the user says something, and it is suspended", func(t *testing.T) {
		// It goes on for what they said, in another process: that is in the file.
		g := modeltest.NewGate()
		s, _, path, id, _ := tidied(t, 60_000, sums(60_000).Hold(1, g))
		g.Wait(t)
		if _, err := s.Steer(t.Context(), "还有", id); err != nil {
			t.Fatal(err)
		}
		if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != id {
			t.Fatalf("Suspend = %+v, %v", out, err)
		}
		m := modeltest.New(t, withUsage(modeltest.Answer("也好。"), 500))
		cfg := config(m)
		window(100_000, 0)(&cfg)
		s, _ = resume(t, path, cfg)
		defer func() { _ = s.ShutdownAndWait(context.Background()) }()
		if _, err := s.RecoverTurn(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		if done := ended(toEnd(t, s, id)); done.Err != nil || done.Result.LastMessage != "也好。" {
			t.Errorf("TurnComplete %+v", done)
		}
		in := m.Prompts()[0].Input
		if n := len(in); textOf(in[n-1]) != "还有" || textOf(in[n-2]) != "好。" {
			t.Errorf("it is asked with %q", describeItems(in))
		}
	})
	t.Run("the user says something", func(t *testing.T) {
		g := modeltest.NewGate()
		s, m, _, id := start(t, sums(used).Hold(1, g), withUsage(modeltest.Answer("也好。"), 500))
		g.Wait(t)
		if _, err := s.Steer(t.Context(), "还有", id); err != nil {
			t.Fatal(err)
		}
		g.Open()
		evs := toEnd(t, s, id)
		if done := ended(evs); done.Err != nil || done.Result.LastMessage != "也好。" || done.Result.Requests != 3 {
			t.Errorf("events %q, TurnComplete %+v", happened(evs), done)
		}
		in := m.Prompts()[4].Input
		if at := fragment.Last(in, fragment.ConversationSummary); at != len(in)-2 || textOf(in[len(in)-1]) != "还有" {
			t.Errorf("it is asked with %q", describeItems(in))
		}
	})
}

// TestSuspendedForWords: the turn goes on for what the user said while it made the
// conversation short, and is suspended. What they said is in the file as long as nobody
// answered it, wherever the turn is; and what they say after that is dropped, as in any
// turn.
func TestSuspendedForWords(t *testing.T) {
	last := func(t *testing.T, path string) string {
		saved, _ := fromFile(t, path)
		return textOf(saved.items[len(saved.items)-1])
	}
	t.Run("making room for them", func(t *testing.T) { // no summary after the turn, and so again before the request
		g, again := modeltest.NewGate(), modeltest.NewGate()
		s, _, path, id, _ := tidied(t, 92_000, modeltest.Items().Hold(1, g), modeltest.Items(), modeltest.Items(), sums(92_000).Hold(1, again))
		g.Wait(t)
		if _, err := s.Steer(t.Context(), "还有就停", id); err != nil {
			t.Fatal(err)
		}
		g.Open()
		again.Wait(t)
		if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != id {
			t.Fatalf("Suspend = %+v, %v", out, err)
		}
		if got := last(t, path); got != "还有就停" {
			t.Errorf("the file ends with %q", got)
		}
	})
	t.Run("something more", func(t *testing.T) {
		g := modeltest.NewGate()
		s, _, path, id, thinks := tidied(t, 92_000, sums(92_000).Hold(1, g))
		g.Wait(t)
		if _, err := s.Steer(t.Context(), "还有就停", id); err != nil {
			t.Fatal(err)
		}
		g.Open()
		within(t, "the model is asked", func() struct{} { return <-thinks })
		if _, err := s.Steer(t.Context(), "再一句", id); err != nil {
			t.Fatal(err)
		}
		if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != id {
			t.Fatalf("Suspend = %+v, %v", out, err)
		}
		if got := last(t, path); got != "还有就停" {
			t.Errorf("the file ends with %q", got)
		}
	})
}

// TestNothingToTidy: the user has said something by the time the turn is done, and waits;
// or what stays in any case is over the line for a turn's end. No summary is asked for.
func TestNothingToTidy(t *testing.T) {
	for _, waits := range []bool{true, false} {
		m := modeltest.New(t, withUsage(modeltest.Answer("好。"), 60_000))
		cfg := config(m)
		window(100_000, 0)(&cfg)
		s := Start(t.Context(), cfg)
		hears(t, s, about(1_000))
		tc := s.turnContext("9", &permit{})
		tc.pending = newPendingInput()
		tc.setUp(tc.cfg.model(), func(error) {})
		tc.cfg.AutoCompact.AfterTurn = 1 // 950 tokens: less than what they said
		tc.answered = func(*engine.Result) { t.Errorf("waits %t: a summary is asked for", waits) }
		if waits {
			tc.cfg.AutoCompact.AfterTurn = 50
			tc.pending.putAll(utterance{Item: codexapi.UserMessage("还有")})
		}
		if sent := tc.tidyUp(t.Context(), engine.Result{Requests: 1}); sent != 1 { // the script has no reply for another
			t.Errorf("waits %t: %d requests", waits, sent)
		}
		if err := s.ShutdownAndWait(context.Background()); err != nil {
			t.Error(err)
		}
	}
}

// thinksOf is a model that never answers those words, until it is stopped.
type thinksOf struct {
	model.Model
	words string
	asked chan<- struct{}
}

func (m thinksOf) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if textOf(p.Input[len(p.Input)-1]) != m.words {
		return m.Model.Stream(ctx, p)
	}
	m.asked <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

// deafSummary is a model that does not heed ctx when it is asked for a summary.
type deafSummary struct {
	model.Model
	arrived, release chan struct{}
}

func (d *deafSummary) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if !asksToSum(p) {
		return d.Model.Stream(ctx, p)
	}
	close(d.arrived)
	<-d.release
	return nil, errors.New("too late")
}

// TestAfterTurnLeftBehind: stopped or suspended after its answer, a turn that does not
// stop in time is left behind, and ends as one that does: with that answer, or, if the
// user has said something since, for that.
func TestAfterTurnLeftBehind(t *testing.T) {
	for _, tt := range []struct {
		name            string
		steer, suspends bool
		// how it ends, and what the conversation ends with
		want, last string
	}{
		{"stopped", false, false, "complete", "好。"},
		{"suspended", false, true, "complete", "好。"},
		{"the user says something, and stops it", true, false, "aborted", string(fragment.TurnAborted)},
		{"the user says something, and it is suspended", true, true, "suspended", "还有"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &deafSummary{arrived: make(chan struct{}), release: make(chan struct{})}
			s, _, path := worked(t, func(c *Config) {
				window(100_000, 0)(c)
				c.AutoCompact.AfterTurn = 50
				d.Model, c.Engine.Model = c.Engine.Model, d
			}, withUsage(modeltest.Answer("好。"), 60_000))
			t.Cleanup(func() { close(d.release) })
			r, err := s.StartTurn(t.Context(), "再来")
			if err != nil {
				t.Fatal(err)
			}
			within(t, "the summary is asked for", func() struct{} { return <-d.arrived })
			if tt.steer {
				if _, err := s.Steer(t.Context(), "还有", r.TurnID); err != nil {
					t.Fatal(err)
				}
			}
			if tt.suspends {
				if _, err := s.Suspend(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else {
				submit(t, s, Interrupt{})
			}
			got := ""
			for got == "" {
				switch m := next(t, s).Msg.(type) {
				case TurnComplete:
					if m.Result.LastMessage == "好。" && m.Err == nil {
						got = "complete"
					} else if len(m.Result.LastMessage)+m.Result.Requests == 0 || m.Err != nil {
						got = fmt.Sprintf("%+v", m)
					}
				case TurnAborted:
					got = "aborted"
				case TurnSuspended:
					got = "suspended"
				}
			}
			saved, _ := fromFile(t, path)
			items := saved.items
			last := textOf(items[len(items)-1])
			if k, _ := fragment.KindOf(items[len(items)-1]); k == fragment.TurnAborted {
				last = string(k)
			}
			if got != tt.want || last != tt.last {
				t.Errorf("it ends with %s, the file with %q; want %s, %q", got, last, tt.want, tt.last)
			}
		})
	}
}

// TestOverTurns: any server, any outputs, a line anywhere: a turn never has the
// conversation made short twice with no reply in between, nor four times with only one
// in between each; every request fits the window as kcodex sees it; and what the user
// said last is in every request that answers it.
func TestOverTurns(t *testing.T) {
	for seed := range uint64(24) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 96))
			asked := ""
			m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
				if asksToSum(p) {
					switch r.IntN(8) {
					case 0:
						return weighed(p, modeltest.Items())
					case 1:
						return weighed(p, modeltest.Items(modeltest.Message("final_answer", aSummary+strings.Repeat("很长\n", r.IntN(4000)))))
					}
					return weighed(p, sums(0))
				}
				if !slices.ContainsFunc(p.Input, func(it codexapi.Item) bool { return textOf(it) == asked }) {
					t.Errorf("request %d has not %.30q in it: %q", n, asked, describeItems(p.Input))
				}
				if r.IntN(4) == 0 {
					return weighed(p, modeltest.Answer("好。"))
				}
				return weighed(p, modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", fmt.Sprintf(`{"q":"%d"}`, n))))
			})
			cfg := config(m)
			cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return strings.Repeat("一行\n", r.IntN(3000)) }
			window(20_000, r.Int64N(20_000))(&cfg)
			cfg.AutoCompact = compact.When{Counts: []compact.Scope{compact.Everything, compact.Since}[r.IntN(2)], AfterTurn: r.IntN(2) * r.IntN(100)}
			cfg.Rollout = newRollout(t, t.TempDir(), nil)
			s := Start(t.Context(), cfg)
			defer func() { _ = s.ShutdownAndWait(context.Background()) }()
			for i := range 8 {
				asked = fmt.Sprintf("第 %d 件。%s", i, strings.Repeat("说明", r.IntN(1500)))
				evs := hears(t, s, asked)
				var full *NoRoomError
				if err := ended(evs).Err; err != nil && !errors.As(err, &full) && !strings.Contains(err.Error(), "is as it was") {
					t.Fatal(err)
				}
				replies, row, summing := 2, 0, false
				for _, ev := range evs {
					te, _ := ev.Msg.(TurnEvent)
					switch e := te.Event.(type) {
					case engine.Compacting:
						summing = true
					case engine.Compacted:
						summing = false
						if row++; replies > 1 {
							row = 1
						}
						if replies == 0 || row > refills {
							t.Fatalf("made short with %d replies in between, %d times: %q", replies, row, happened(evs))
						}
						replies = 0
					case engine.ReplyReceived:
						replies++
					case engine.RequestSent:
						if w := e.Context.Window; !summing && e.Context.Total() >= w {
							t.Errorf("a request of %d, and the window has %d", e.Context.Total(), w)
						}
					}
				}
				if _, saved := fromFile(t, cfg.Rollout.Path()); saved != now(t, s) {
					t.Fatalf("the file has\n%s\nwant\n%s", saved, now(t, s))
				}
			}
		})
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

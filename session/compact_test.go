package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 95: the conversation made short.

const aSummary = "## Task\n把 a 改名成 b\n## Next\n改 main.go"

// long is what a tool returns in these tests: enough for a summary to be shorter.
var long = strings.Repeat("2031-05-06T07:00:00 a.go:12: a\n", 60)

// worked is a session whose first turn called a tool, and answered: its replies
// are those two, then what comes after.
func worked(t *testing.T, change func(*Config), after ...modeltest.Reply) (*Session, *modeltest.Model, string) {
	t.Helper()
	m := modeltest.New(t, append([]modeltest.Reply{
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 120),
		withUsage(modeltest.Answer("找到了。"), 1500),
	}, after...)...)
	cfg := config(m)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return long }
	cfg.Engine.Retry = engine.Retry{Max: 2, Wait: func(int) time.Duration { return time.Millisecond }}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	if change != nil {
		change(&cfg)
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	runTurn(t, s, "查一下 a，别动 legacy/")
	return s, m, cfg.Rollout.Path()
}

// compactNow makes the conversation short, or tries to, and returns what it heard.
func compactNow(t *testing.T, s *Session, keep string) (events []Event, done TurnComplete) {
	t.Helper()
	start, err := s.StartCompact(t.Context(), keep)
	if err != nil || start.TurnID == "" {
		t.Fatalf("StartCompact = %+v, %v", start, err)
	}
	for {
		ev := next(t, s)
		if ev.ID != start.TurnID {
			continue
		}
		events = append(events, ev)
		if done, ok := ev.Msg.(TurnComplete); ok {
			return events, done
		}
	}
}

// now is the history, in JSON with the notes: read while no turn runs.
func now(t *testing.T, s *Session) string {
	t.Helper()
	return onFile(t, s.history.ForPrompt())
}

func onFile(t *testing.T, items []codexapi.Item) string {
	t.Helper()
	filed := make([]codexapi.Filed, len(items))
	for i, it := range items {
		filed[i] = codexapi.Filed(it)
	}
	b, err := json.Marshal(filed)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fromFile is the history a session would go on with that is resumed from the
// file at path as it is now.
func fromFile(t *testing.T, path string) (*Restored, string) {
	t.Helper()
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r := Restore(saved)
	return r, onFile(t, r.items)
}

// TestCompact: the request is the next one of the conversation, with what asks
// for the summary after it, and the tools it may not call; the next turn sends
// the short conversation; and the file, read back, has the same.
func TestCompact(t *testing.T) {
	s, m, path := worked(t, nil, withUsage(modeltest.Items(modeltest.Message("final_answer", aSummary)), 1700), withUsage(modeltest.Answer("好。"), 300))
	before := s.history.ForPrompt()
	events, done := compactNow(t, s, "端口号")
	if done.Err != nil || done.Result.Requests != 1 {
		t.Fatalf("TurnComplete %+v", done)
	}
	var kinds []string
	var c engine.Compacted
	for _, ev := range events {
		kinds = append(kinds, strings.TrimPrefix(describe(ev), ev.ID+" "))
		if e, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := e.Event.(engine.Compacted); ok {
				c = e
			}
		}
	}
	if want := []string{"session.TurnStarted", "engine.RequestSent", "engine.Compacted", "session.TurnComplete"}; !slices.Equal(kinds, want) {
		t.Errorf("events %q, want %q", kinds, want)
	}
	if c.Summary != aSummary || c.Said != 1 || c.Left != 0 || c.Before.Total() != 1500 || c.After.Total() >= 700 || c.After.Total() < 100 {
		t.Errorf("Compacted %+v", c)
	}

	p := m.Prompts()[2]
	if len(p.Input) != len(before)+1 || !hasPrefix(t, p.Input, before) {
		t.Errorf("the request has %d items, want the %d there were, and one more", len(p.Input), len(before))
	}
	last := p.Input[len(p.Input)-1]
	if last.Role != "developer" || !strings.Contains(last.Content[0].Text, "\n端口号\n") {
		t.Errorf("it is asked for by %+v", last)
	}
	if len(p.Tools) != 1 || p.ToolChoice == nil || p.ToolChoice.Mode != codexapi.ToolChoiceNone {
		t.Errorf("%d tools, tool_choice %+v", len(p.Tools), p.ToolChoice)
	}
	if md := m.Metas()[2]; md.Kind != model.KindCompaction || md.TurnID != "2" {
		t.Errorf("metadata %+v", md)
	}

	if _, done := runTurn(t, s, "接着来"); done.Err != nil {
		t.Fatal(done.Err)
	}
	next := m.Prompts()[3]
	got := describeItems(next.Input)
	want := []string{"message developer 回答只用一句话。", "message user 查一下 a，别动 legacy/", "message user <conversation_summary>", "message user 接着来"}
	if len(got) != len(want) || !slices.EqualFunc(got, want, strings.HasPrefix) || !strings.HasSuffix(got[2], aSummary+"\n</conversation_summary>") {
		t.Errorf("the next request:\n%s", strings.Join(got, "\n"))
	}
	if next.ToolChoice != nil {
		t.Errorf("tool_choice %+v in the next turn", next.ToolChoice)
	}
	r, saved := fromFile(t, path)
	if have := now(t, s); saved != have {
		t.Errorf("the file has\n%s\nthe session\n%s", saved, have)
	}
	if r.window != 1 || r.last != s.last || r.last.tokens != 300 {
		t.Errorf("restored window %d, last %+v; want 1, %+v", r.window, r.last, s.last)
	}
	if got, want := paidFor(t, s.id, path), []string{"turn 120", "turn 1500", "compact 1700", "turn 300"}; !slices.Equal(got, want) {
		t.Errorf("paid for %q, want %q", got, want)
	}
}

// paidFor is what each request in the file was for, and what the server counted.
func paidFor(t *testing.T, id, path string) []string {
	t.Helper()
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range spend.In(id, saved.Lines) {
		var n int64
		if e.Counts != nil {
			n = e.Counts.Total()
		}
		got = append(got, fmt.Sprintf("%s %d", e.For, n))
	}
	return got
}

// TestCompactNoSummary: each way there is to get no summary. The conversation is
// as it was, in memory and in the file, byte for byte; the turn says so; and the
// next one goes on from it.
func TestCompactNoSummary(t *testing.T) {
	stopped := func(code string) modeltest.Reply {
		r := modeltest.Items(modeltest.Message("final_answer", aSummary))
		r.Events = r.Events[:len(r.Events)-1]
		r.End = &codexapi.StreamError{Event: "response.incomplete", Code: code, Message: "stopped"}
		return r
	}
	half := stopped("")
	half.End = nil
	think := codexapi.Item{Type: "reasoning", ID: "rs_1"}
	for _, tt := range []struct {
		name     string
		reply    modeltest.Reply
		requests int
		missed   int // NoSummary events
		why      string
	}{
		{"empty", modeltest.Items(), 3, 3, "it wrote nothing"},
		{"blank", modeltest.Answer(" \n"), 3, 3, "it wrote nothing"},
		{"thoughts only", modeltest.Items(think), 3, 3, "it wrote nothing"},
		{"calls a tool", modeltest.Items(modeltest.Message("commentary", aSummary), modeltest.Call("call_9", "lookup", `{}`)), 3, 3, "it called lookup"},
		{"an old answer again", modeltest.Answer("找到了。"), 3, 3, "none of the headings"},
		{"cut off", half, 3, 0, model.ErrStreamClosed.Error()},
		{"filtered", stopped("content_filter"), 3, 0, "content_filter"},
		{"too long for the limit", stopped("max_output_tokens"), 1, 0, "max_output_tokens"},
		{"refused by the server", modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"}), 3, 0, "sent 3 times, shorter each time, and was still too long"}, // Lesson 97
		{"server down", modeltest.Fail(&codexapi.APIError{StatusCode: 503, Message: "down"}), 3, 0, "down"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, path := worked(t, nil, append(slices.Repeat([]modeltest.Reply{tt.reply}, tt.requests), modeltest.Answer("好。"))...)
			before := now(t, s)
			items := s.history.ForPrompt()
			last := s.last
			events, done := compactNow(t, s, "")
			if done.Err == nil || !strings.Contains(done.Err.Error(), "is as it was") || !strings.Contains(done.Err.Error(), tt.why) {
				t.Errorf("error %v, want one that says %q", done.Err, tt.why)
			}
			missed := 0
			for _, ev := range events {
				if e, ok := ev.Msg.(TurnEvent); ok {
					switch e := e.Event.(type) {
					case engine.NoSummary:
						if missed++; !strings.Contains(e.Why, tt.why) || e.N != missed || e.Again != (missed < 3) {
							t.Errorf("NoSummary %+v", e)
						}
					case engine.Compacted:
						t.Errorf("%+v", e)
					}
				}
			}
			if done.Result.Requests != tt.requests || missed != tt.missed {
				t.Errorf("%d requests, %d without a summary; want %d, %d", done.Result.Requests, missed, tt.requests, tt.missed)
			}
			paid := 2 + tt.requests
			if tt.name == "refused by the server" || tt.name == "server down" {
				paid = 2 // it did not take them
			}
			if got := paidFor(t, s.id, path); len(got) != paid || paid > 2 && !strings.HasPrefix(got[paid-1], "compact ") {
				t.Errorf("paid for %q, want %d", got, paid)
			}
			if after := now(t, s); after != before || s.last != last || s.window != 0 {
				t.Errorf("the conversation was\n%s\nand is\n%s\nlast %+v, window %d", before, after, s.last, s.window)
			}
			if r, saved := fromFile(t, path); saved != before || r.last != last {
				t.Errorf("the file has\n%s\nlast %+v", saved, r.last)
			}
			runTurn(t, s, "接着来")
			ps := m.Prompts()
			if p := ps[len(ps)-1]; len(p.Input) != len(items)+1 || !hasPrefix(t, p.Input, items) {
				t.Errorf("the next request has %d items, want the %d there were and one more", len(p.Input), len(items))
			}
		})
	}
}

// TestCompactAgain: asked again, and told what was wrong, the model writes it.
func TestCompactAgain(t *testing.T) {
	s, m, _ := worked(t, nil, modeltest.Calls(modeltest.Call("call_9", "lookup", `{}`)), modeltest.Items(modeltest.Message("final_answer", aSummary)))
	_, done := compactNow(t, s, "")
	if done.Err != nil || done.Result.Requests != 2 || s.window != 1 {
		t.Fatalf("TurnComplete %+v, window %d", done, s.window)
	}
	ps := m.Prompts()
	first, second := ps[2].Input, ps[3].Input
	n := len(first) - 1
	if len(second) != len(first) || !hasPrefix(t, second, first[:n]) || !strings.Contains(second[n].Content[0].Text, "wrote no summary: it called lookup") {
		t.Errorf("the second request ends with %q, after %d items; the first had %d", second[len(second)-1].Content[0].Text, len(second)-1, n)
	}
}

// TestCompactStopped: Esc, while the model writes and while the session waits to
// ask again. It is as if nothing had been asked: no marker either, for the user
// stopped nothing the model was doing. A command the user ran meanwhile did run,
// and stays.
func TestCompactStopped(t *testing.T) {
	g, beside := modeltest.NewGate(), modeltest.NewGate()
	for name, reply := range map[string]modeltest.Reply{
		"while it writes":  modeltest.Items(modeltest.Message("final_answer", aSummary)).Hold(1, g),
		"beside a command": modeltest.Items(modeltest.Message("final_answer", aSummary)).Hold(1, beside),
		"while it waits":   modeltest.Fail(&codexapi.APIError{StatusCode: 503, Message: "down"}),
	} {
		t.Run(name, func(t *testing.T) {
			s, _, path := worked(t, func(c *Config) {
				c.Engine.Retry.Wait = func(int) time.Duration { return time.Hour }
			}, reply)
			before := now(t, s)
			start, err := s.StartCompact(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "while it writes":
				g.Wait(t)
			case "beside a command":
				beside.Wait(t)
				if _, err := s.Submit(t.Context(), RunUserShellCommand{Command: "echo beside"}); err != nil {
					t.Fatal(err)
				}
				for ran := false; !ran; {
					_, ran = next(t, s).Msg.(ShellDone)
				}
			default:
				for {
					if e, ok := next(t, s).Msg.(TurnEvent); ok {
						if _, ok := e.Event.(engine.Retrying); ok {
							break
						}
					}
				}
			}
			if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
				t.Fatal(err)
			}
			for {
				ev := next(t, s)
				if a, ok := ev.Msg.(TurnAborted); ok && ev.ID == start.TurnID && a.Reason == Interrupted {
					break
				}
			}
			after := now(t, s)
			if _, saved := fromFile(t, path); saved != after {
				t.Errorf("the conversation is\n%s\nthe file has\n%s", after, saved)
			}
			if name == "beside a command" {
				items := s.history.ForPrompt()
				last := len(items) - 1
				if k, _ := fragment.KindOf(items[last]); k != fragment.UserShell {
					t.Fatalf("what the user ran is not in the conversation: %q", describeItems(items))
				}
				after = onFile(t, items[:last])
			}
			if after != before {
				t.Errorf("the conversation was\n%s\nand is\n%s", before, after)
			}
		})
	}
}

// TestCompactTakesNothingIn: it does not start beside a turn, and a turn's input
// does not go into it: the client keeps it, for the turn after.
func TestCompactTakesNothingIn(t *testing.T) {
	asked, summing := modeltest.NewGate(), modeltest.NewGate()
	s, _, _ := worked(t, nil, modeltest.Answer("好。").Hold(1, asked), modeltest.Items(modeltest.Message("final_answer", aSummary)).Hold(1, summing), modeltest.Answer("好。"))
	turn, err := s.StartTurn(t.Context(), "再查")
	if err != nil {
		t.Fatal(err)
	}
	asked.Wait(t)
	if got, err := s.StartCompact(t.Context(), ""); err != nil || got != (TurnStart{NotStarted: NotIdle, Running: turn.TurnID}) {
		t.Errorf("beside a turn: %+v, %v", got, err)
	}
	asked.Open()
	complete(t, s, turn.TurnID)
	start, err := s.StartCompact(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	summing.Wait(t)
	want := TurnStart{NotStarted: NotSteerable, Running: start.TurnID}
	if got, err := s.StartOrSteer(t.Context(), "对了"); err != nil || got != want {
		t.Errorf("StartOrSteer: %+v, %v; want %+v", got, err, want)
	}
	if got, err := s.Steer(t.Context(), "对了", start.TurnID); err != nil || got != want {
		t.Errorf("Steer: %+v, %v; want %+v", got, err, want)
	}
	if got, err := s.StartTurn(t.Context(), "对了"); err != nil || got.NotStarted != NotIdle {
		t.Errorf("StartTurn: %+v, %v", got, err)
	}
	// A command of the user's runs beside it, and the model hears of it after.
	if _, err := s.Submit(t.Context(), RunUserShellCommand{Command: "echo beside"}); err != nil {
		t.Fatal(err)
	}
	for ran := false; !ran; {
		_, ran = next(t, s).Msg.(ShellDone)
	}
	summing.Open()
	if done := complete(t, s, start.TurnID); done.Err != nil {
		t.Fatal(done.Err)
	}
	items := s.history.ForPrompt()
	if k, _ := fragment.KindOf(items[len(items)-1]); k != fragment.UserShell || fragment.Last(items, fragment.ConversationSummary) != len(items)-2 {
		t.Errorf("the conversation is %q", describeItems(items))
	}
	runTurn(t, s, "对了")
}

// TestCompactNothing: nothing to write down, and nothing asked; nor right after
// it was done.
func TestCompactNothing(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	if _, done := compactNow(t, s, ""); !errors.Is(done.Err, ErrNothingToCompact) || done.Result.Requests != 0 {
		t.Errorf("a new session: %+v", done)
	}
	s, _, _ = worked(t, nil, modeltest.Items(modeltest.Message("final_answer", aSummary)))
	compactNow(t, s, "")
	if _, done := compactNow(t, s, ""); !errors.Is(done.Err, ErrNothingToCompact) || done.Result.Requests != 0 || s.window != 1 {
		t.Errorf("right after: %+v, window %d", done, s.window)
	}
}

// TestCompactNotShorter: a summary longer than what it is of.
func TestCompactNotShorter(t *testing.T) {
	s, _, path := worked(t, nil, modeltest.Items(modeltest.Message("final_answer", aSummary+"\n"+strings.Repeat(long, 3))))
	before := now(t, s)
	_, done := compactNow(t, s, "")
	_, saved := fromFile(t, path)
	if !errors.Is(done.Err, ErrNotShorter) || now(t, s) != before || saved != before {
		t.Errorf("%+v", done)
	}
}

// TestCompactThrice: the short conversation made short again: the latest summary
// is the only one, the user's words are there once each, and the count goes on in
// a session resumed in between.
func TestCompactThrice(t *testing.T) {
	summary := func(i int) modeltest.Reply {
		return modeltest.Items(modeltest.Message("final_answer", fmt.Sprintf("## Task\n第 %d 份", i)))
	}
	s, _, path := worked(t, nil, summary(1))
	compactNow(t, s, "")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Answer(long), summary(2), modeltest.Answer(long), summary(3))
	s, _ = resume(t, path, config(m))
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	for i, words := range []string{"二", "三"} {
		runTurn(t, s, words)
		if _, done := compactNow(t, s, ""); done.Err != nil {
			t.Fatal(done.Err)
		}
		items := s.history.ForPrompt()
		got := describeItems(items)
		want := []string{"message developer 回答只用一句话。", "message user 查一下 a，别动 legacy/", "message user 二", "message user 三"}[:3+i]
		if n := len(got); n != len(want)+1 || !slices.Equal(got[:n-1], want) || !strings.Contains(got[n-1], fmt.Sprintf("第 %d 份", i+2)) {
			t.Errorf("after %d: %q", i+2, got)
		}
		if s.window != int64(i+2) {
			t.Errorf("window %d", s.window)
		}
	}
	// What the second summary was made of had the first one in it, once.
	if in := describeItems(m.Prompts()[1].Input); strings.Count(strings.Join(in, "\n"), "第 1 份") != 1 {
		t.Errorf("asked for the second with %q", in)
	}
}

// TestCompactDropped: on a model with little room, the user's older messages go.
// How many there were is said each time, those of the times before among them,
// also by a session that was resumed in between.
func TestCompactDropped(t *testing.T) {
	small := func(m *modeltest.Model) Config {
		cfg := config(m)
		cfg.Lookup = func(name string) models.Info { // room for 2,000 tokens
			return models.Info{Slug: name, ContextWindow: 8000, EffectiveContextWindowPercent: 100}
		}
		cfg.AutoCompact.Off = true // only when it is told to
		return cfg
	}
	words := strings.Repeat("改这里，别动那里。", 60)
	each := tokencount.Item(codexapi.UserMessage(words))
	if each < 300 || each > 900 {
		t.Fatalf("a message has %d tokens", each)
	}
	said := func(evs []Event) (said, left int) {
		for _, ev := range evs {
			if e, ok := ev.Msg.(TurnEvent); ok {
				if c, ok := e.Event.(engine.Compacted); ok {
					return c.Said, c.Left
				}
			}
		}
		t.Fatal("not made short")
		return 0, 0
	}
	round := func(s *Session, turns, all int) {
		t.Helper()
		for range turns {
			if _, done := runTurn(t, s, words); done.Err != nil {
				t.Fatal(done.Err)
			}
		}
		evs, done := compactNow(t, s, "")
		if done.Err != nil {
			t.Fatal(done.Err)
		}
		kept, left := said(evs)
		last := describeItems(s.history.ForPrompt()[s.history.Len()-1:])[0]
		if kept+left != all || left == 0 || !strings.Contains(last, fmt.Sprintf("There were more before those (%d)", left)) {
			t.Errorf("%d kept, %d left out, of %d: %.500s", kept, left, all, last)
		}
	}
	answers := func(n int) []modeltest.Reply {
		var rs []modeltest.Reply
		for range n {
			rs = append(rs, modeltest.Answer(long))
		}
		return append(rs, modeltest.Items(modeltest.Message("final_answer", aSummary)))
	}
	cfg := small(modeltest.New(t, append(answers(8), answers(1)...)...))
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	round(s, 8, 8)
	round(s, 1, 9)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, _ = resume(t, path, small(modeltest.New(t, answers(2)...)))
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	round(s, 2, 11)
}

// TestCompactForgets: what was true of the long conversation: the effort pinned
// for its start. What the script of a call that is gone says now comes without one
// (Lesson 99).
func TestCompactForgets(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("a", "lookup", `{}`)), modeltest.Answer(long), modeltest.Items(modeltest.Message("final_answer", aSummary)), modeltest.Answer("好。"), modeltest.Answer("好。"))
	cfg := catalogConfig(m)
	cfg.Engine.ModelName = "gpt-6.2-sol"
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	runTurn(t, s, "一")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("high")}); err != nil {
		t.Fatal(err)
	}
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	s.notices.put(notice("between turns")) // of the script "a" started
	runTurn(t, s, "二")
	runTurn(t, s, "三")
	if got, want := sent(m), []string{"gpt-6.2-sol/low//low/", "gpt-6.2-sol/low//low/", "gpt-6.2-sol/low//low/", "gpt-6.2-sol/high//low/", "gpt-6.2-sol/high//low/"}; !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q: the pinned effort for the summary, then the new one", got, want)
	}
	ps := m.Prompts()
	if got, want := kinds(ps[3].Input), "developer user user function_call_output user update:high"; got != want {
		t.Errorf("the turn after: %s, want %s", got, want)
	}
	if !hasPrefix(t, ps[4].Input, ps[3].Input) {
		t.Error("the turn after that does not start as it did")
	}
}

// TestCompactScriptSpeaks: a script started before says something while a later
// turn runs. Its call is gone, and the API would refuse what it says.
func TestCompactScriptSpeaks(t *testing.T) {
	g := modeltest.NewGate()
	s, m, _ := worked(t, nil, modeltest.Items(modeltest.Message("final_answer", aSummary)), modeltest.Calls(modeltest.Call("call_2", "lookup", `{}`)).Hold(1, g), modeltest.Answer("好。"))
	compactNow(t, s, "")
	start, err := s.StartTurn(t.Context(), "接着来")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	old := notice("half")
	old.CallID = "call_1"
	s.notices.put(old)
	g.Open()
	if done := complete(t, s, start.TurnID); done.Err != nil {
		t.Fatal(done.Err)
	}
	for _, it := range m.Prompts()[4].Input {
		if it.CallID == "call_1" {
			t.Errorf("the model gets %+v", it)
		}
	}
}

// TestCompactDies: the process dies as it writes the line, at each byte of it.
// Resumed, the session has the long conversation or the short one, whole.
func TestCompactDies(t *testing.T) {
	s, _, path := worked(t, nil, modeltest.Items(modeltest.Message("final_answer", aSummary)))
	was, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := now(t, s)
	compactNow(t, s, "")
	after := now(t, s)
	is, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Index(string(is), `"type":"compacted"`)
	end := line + strings.IndexByte(string(is[line:]), '\n')
	cut := path + ".cut"
	short := 0
	for n := len(was); n <= len(is); n++ {
		if n > line+40 && n < end-40 && n%97 != 0 { // the middle of the line is all alike
			continue
		}
		if err := os.WriteFile(cut, is[:n], 0o600); err != nil {
			t.Fatal(err)
		}
		r, got := fromFile(t, cut)
		want := before
		if n >= end { // whole without its newline too
			want = after
			short++
		}
		if got != want || (r.window == 1) != (n >= end) {
			t.Fatalf("the file has %d bytes of %d, the line ends at %d: resumed, the session has\n%s\nwant\n%s", n, len(is), end, got, want)
		}
	}
	if short == 0 || before == after {
		t.Errorf("the short conversation was read back %d times", short)
	}
}

// TestCompactRequestCounts: the third reply is the one: three requests, in order,
// each with what it is about as big as.
func TestCompactRequestCounts(t *testing.T) {
	s, m, _ := worked(t, nil, modeltest.Items(), modeltest.Items(), modeltest.Items(modeltest.Message("final_answer", aSummary)))
	events, done := compactNow(t, s, "")
	if done.Err != nil || done.Result.Requests != 3 || len(m.Prompts()) != 5 {
		t.Fatalf("%+v after %d requests", done, len(m.Prompts()))
	}
	var ns []int
	for _, ev := range events {
		if e, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := e.Event.(engine.RequestSent); ok {
				ns = append(ns, e.N)
				if e.Context.Total() != 1500 {
					t.Errorf("request %d is said to have %d tokens", e.N, e.Context.Total())
				}
			}
		}
	}
	if !slices.Equal(ns, []int{1, 2, 3}) {
		t.Errorf("requests numbered %v", ns)
	}
}

// TestCompactWaitsForWarmup: as a turn's first request does, for it goes on from
// what the warmup sent.
func TestCompactWaitsForWarmup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w *warming
		s, m, _ := worked(t, func(c *Config) {
			w = &warming{Model: c.Engine.Model.(*modeltest.Model), gate: modeltest.NewGate()}
			c.Engine.Model = w
		}, modeltest.Items(modeltest.Message("final_answer", aSummary)))
		submit(t, s, Prewarm{})
		w.gate.Wait(t)
		start, err := s.StartCompact(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // it has gone as far as it can
		if n := len(m.Prompts()); n != 2 {
			t.Errorf("%d requests before the warmup was done, want the 2 of the turn before", n)
		}
		w.gate.Open()
		if done := complete(t, s, start.TurnID); done.Err != nil {
			t.Error(done.Err)
		}
	})
}

// TestCompactPrewarm: the warmup after it is the first request of the next window.
func TestCompactPrewarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w *warming
		s, _, _ := worked(t, func(c *Config) {
			w = &warming{Model: c.Engine.Model.(*modeltest.Model)}
			c.Engine.Model = w
		}, modeltest.Items(modeltest.Message("final_answer", aSummary)))
		if _, done := compactNow(t, s, ""); done.Err != nil {
			t.Fatal(done.Err)
		}
		submit(t, s, Prewarm{})
		synctest.Wait()
		warm := w.warmed()
		if len(warm) != 1 {
			t.Fatalf("%d warmups", len(warm))
		}
		if got := warm[0].Meta.WindowID; got != s.ID()+":1" {
			t.Errorf("window %q", got)
		}
	})
}

// TestCompactInstructions: the rules it starts with are those in force, not
// those it started with. The next turn has nothing to say of them.
func TestCompactInstructions(t *testing.T) {
	s, m, _ := worked(t, func(c *Config) {
		c.InstructionsNow = func(*Config, models.Info) string { return "回答用两句话。" }
	}, modeltest.Items(modeltest.Message("final_answer", aSummary)), modeltest.Answer("好。"))
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	runTurn(t, s, "接着来")
	in := describeItems(m.Prompts()[3].Input)
	if in[0] != "message developer 回答用两句话。" || len(in) != 4 {
		t.Errorf("the next request: %q", in)
	}
}

// TestCompactOnAnother: made short by another model than the last turn's, the
// conversation is that one's, also for whoever resumes it: it need not be told
// that the model has changed (Lesson 84).
func TestCompactOnAnother(t *testing.T) {
	cfg := catalogConfig(modeltest.New(t, modeltest.Answer(long), modeltest.Items(modeltest.Message("final_answer", aSummary))))
	cfg.Engine.ModelName = "gpt-6.1-sol"
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	runTurn(t, s, "一")
	switchTo(t, s, "gpt-6.2-sol")
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	if r, _ := fromFile(t, path); s.last.by.model != "gpt-6.2-sol" || r.last != s.last {
		t.Errorf("last answered by %+v, and by the file %+v", s.last, r.last)
	}
}

// TestCompactToSwitch: the conversation does not fit the model chosen (Lesson 35), and that
// one cannot sum it up either. The one before can, and is asked, also if nothing is made
// short unasked; what is left is the chosen one's, and fits (Lesson 98).
func TestCompactToSwitch(t *testing.T) {
	m := modeltest.New(t, using(modeltest.Answer("一。"), 300_000), modeltest.Items(modeltest.Message("final_answer", aSummary)), modeltest.Answer("三。"))
	cfg := catalogConfig(m)
	cfg.AutoCompact.Off = true
	cfg.Engine.ModelName = "gpt-6.1-sol"
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	runTurn(t, s, "第一轮")
	switchTo(t, s, "gpt-6-luna")
	if _, done := compactNow(t, s, ""); done.Err != nil || done.Result.Requests != 1 {
		t.Fatalf("on gpt-6-luna: %+v", done)
	}
	if s.last.by.model != "gpt-6-luna" {
		t.Errorf("it is %s's", s.last.by.model)
	}
	if done := turn(t, s, "第二轮"); done.Err != nil {
		t.Errorf("short, on gpt-6-luna: %v", done.Err)
	}
	if ps := m.Prompts(); ps[1].Model != "gpt-6.1-sol" || ps[2].Model != "gpt-6-luna" {
		t.Errorf("asked %s for the summary, and %s then", ps[1].Model, ps[2].Model)
	}
}

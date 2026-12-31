package session

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 102: the conversation made short by the server.

func byServer(c *Config) { c.CompactBy = compact.ByServer }

// seals is the server's reply to a compaction_trigger, with the usage of a real one:
// what it makes is the output.
func seals(n int) modeltest.Reply {
	return withUsage(modeltest.Items(modeltest.Sealed("gpt-6-luna", 2_000)), n)
}

// whom is who was asked for what, one word a request: "turn", "server", "model".
func whom(ps []model.Prompt) (out []string) {
	for _, p := range ps {
		switch {
		case modeltest.Triggered(p.Input):
			out = append(out, "server")
		case asksToSum(p):
			out = append(out, "model")
		default:
			out = append(out, "turn")
		}
	}
	return out
}

// TestByServer: the request is the conversation's next one, and one item after it; what
// comes back stands where a summary would, as it came; and the item that asked is
// nowhere, not in the conversation and not in the file.
func TestByServer(t *testing.T) {
	made := modeltest.Sealed("gpt-6-luna", 2_000)
	reply := withUsage(modeltest.Items(made), 1700)
	s, m, path := worked(t, byServer, reply, withUsage(modeltest.Answer("好。"), 300))
	before := s.history.ForPrompt()
	evs, done := compactNow(t, s, "")
	if done.Err != nil || done.Result.Requests != 1 {
		t.Fatalf("TurnComplete %+v", done)
	}
	if n := len(of[engine.NotByServer](evs)); n != 0 {
		t.Errorf("it was told %d times that the server does not", n)
	}
	c := of[engine.Compacted](evs)
	if len(c) != 1 || c[0].Summary != "" || c[0].Sealed == nil || c[0].Sealed.Model != "gpt-6-luna" || c[0].Sealed.Chars != 2_000 || c[0].Said != 1 || c[0].Before.Total() != 1500 || c[0].After.Total() >= 700 {
		t.Fatalf("Compacted %+v", c)
	}

	p := m.Prompts()[2]
	last := p.Input[len(p.Input)-1]
	if len(p.Input) != len(before)+1 || !hasPrefix(t, p.Input, before) || last.Type != "compaction_trigger" {
		t.Errorf("the request is %q", describeItems(p.Input))
	}
	if turn := m.Prompts()[1]; p.ToolChoice != nil || len(p.Tools) != len(turn.Tools) || p.CacheKey != turn.CacheKey {
		t.Errorf("the request is not like a turn's: tool_choice %+v, %d tools", p.ToolChoice, len(p.Tools))
	}
	if md := m.Metas()[2]; md == nil || md.Kind != model.KindCompaction {
		t.Errorf("it goes out as %+v", md)
	}

	items := s.history.ForPrompt()
	if at := compact.Last(items); at != len(items)-1 || onFile(t, items[at:]) != onFile(t, []codexapi.Item{made}) {
		t.Errorf("the conversation is %q", describeItems(items))
	}
	if textOf(items[len(items)-2]) != "查一下 a，别动 legacy/" || fragment.Last(items, fragment.Instructions) != 0 {
		t.Errorf("beside what the server made there is %q", describeItems(items))
	}
	if slices.ContainsFunc(items, func(it codexapi.Item) bool { return it.Type == "compaction_trigger" }) {
		t.Error("what asked the server is in the conversation")
	}
	if _, saved := fromFile(t, path); saved != now(t, s) || strings.Contains(saved, "compaction_trigger") {
		t.Errorf("the file has\n%s", saved)
	}
	if got := paidFor(t, s.id, path); len(got) != 3 || !strings.HasPrefix(got[2], "compact ") {
		t.Errorf("paid for %q", got)
	}

	runTurn(t, s, "接着来")
	if p := m.Prompts()[3]; !hasPrefix(t, p.Input, items) || textOf(p.Input[len(p.Input)-1]) != "接着来" {
		t.Errorf("the next request is %q", describeItems(p.Input))
	}
}

// broken is a reply with nothing, one with two of them, and so on.
func broken(output ...codexapi.Item) modeltest.Reply {
	return withUsage(modeltest.Items(output...), 1700)
}

func status(n int, code string) modeltest.Reply {
	return modeltest.Fail(&codexapi.APIError{StatusCode: n, Code: code, Message: "no"})
}

// TestByServerInstead: the server was asked, and nothing came of it that would do. The
// model writes a summary, from the same conversation; the user is told; and with a server
// that would do the same again, it is the last time it was asked.
func TestByServerInstead(t *testing.T) {
	luna := func() codexapi.Item { return modeltest.Sealed("gpt-6-luna", 2_000) }
	cut := seals(1700)
	cut.Events = cut.Events[:len(cut.Events)-1] // it had come, and the reply had not ended
	for _, tt := range []struct {
		name  string
		reply modeltest.Reply
		sent  int  // requests before the model is asked
		never bool // it is not asked again
	}{
		{"an answer instead", broken(modeltest.Message("final_answer", "找到了。")), 1, true},
		{"a call instead", broken(modeltest.Call("call_9", "lookup", `{}`)), 1, true},
		{"nothing", broken(), 1, true},
		{"two of them", broken(luna(), luna()), 1, true},
		{"an empty one", broken(codexapi.Item{Type: "compaction", ID: "cmp_1"}), 1, true},
		{"it does not know the item", status(400, "invalid_value"), 1, true},
		{"there is no such thing", status(404, ""), 1, true},
		{"it breaks", status(503, ""), 3, false},
		{"the reply is cut off", cut, 3, false},
		{"it finds it too long", status(400, "context_length_exceeded"), 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			replies := slices.Repeat([]modeltest.Reply{tt.reply}, tt.sent)
			replies = append(replies, sums(1700))
			if tt.name != "it finds it too long" {
				again := seals(1700)
				if tt.never {
					again = sums(1700)
				}
				replies = append(replies, withUsage(modeltest.Answer("好。"), 2000), again)
			}
			s, m, path := worked(t, byServer, replies...)
			before := s.history.ForPrompt()
			evs, done := compactNow(t, s, "")
			if done.Err != nil || done.Result.Requests != tt.sent+1 {
				t.Fatalf("TurnComplete %+v", done)
			}
			not, c := of[engine.NotByServer](evs), of[engine.Compacted](evs)
			if len(not) != 1 || not[0].N != tt.sent || not[0].Err == nil || not[0].Never != tt.never {
				t.Errorf("NotByServer %+v, want it after request %d, never %v", not, tt.sent, tt.never)
			}
			if len(c) != 1 || c[0].Summary != aSummary || c[0].Sealed != nil {
				t.Errorf("Compacted %+v", c)
			}
			ask := m.Prompts()[2+tt.sent]
			if !asksToSum(ask) || slices.ContainsFunc(ask.Input, func(it codexapi.Item) bool { return it.Type == "compaction_trigger" }) {
				t.Errorf("the model is asked with %q", describeItems(ask.Input))
			}
			// The same conversation, or, if that was too long already, a shorter one at once.
			if whole := hasPrefix(t, ask.Input, before); whole == (tt.name == "it finds it too long") {
				t.Errorf("the model reads all that the server read: %v, %q", whole, describeItems(ask.Input))
			}
			if _, saved := fromFile(t, path); saved != now(t, s) || strings.Contains(saved, "compaction_trigger") {
				t.Errorf("the file has\n%s", saved)
			}

			if s.unsealed.has("gpt-6-luna") != tt.never {
				t.Errorf("whether it is asked again: %v", s.unsealed.has("gpt-6-luna"))
			}
			if tt.name == "it finds it too long" {
				return // the window is known to be small by now: nothing more fits
			}
			runTurn(t, s, "再查 b")
			evs, done = compactNow(t, s, "")
			if done.Err != nil || len(of[engine.NotByServer](evs)) != 0 {
				t.Errorf("the next time: %+v, told %d times", done, len(of[engine.NotByServer](evs)))
			}
			got := whom(m.Prompts())
			if want := map[bool]string{true: "model", false: "server"}[tt.never]; got[len(got)-1] != want {
				t.Errorf("the next time it asks the %s, want the %s: %q", got[len(got)-1], want, got)
			}
		})
	}
}

// TestByServerInTheEnd: what would stop a summary, too, stops it at once: no second
// request, and nothing of the conversation is touched. A safety check among them: nobody
// asks another way to get past one.
func TestByServerInTheEnd(t *testing.T) {
	long := withUsage(modeltest.Items(modeltest.Sealed("gpt-6-luna", 60_000)), 1700)
	filtered := seals(1700)
	filtered.Events = filtered.Events[:len(filtered.Events)-1]
	filtered.End = &codexapi.StreamError{Event: "response.incomplete", Code: "content_filter", Message: "stopped"}
	for _, tt := range []struct {
		name  string
		reply modeltest.Reply
		sent  int
	}{
		{"no money", status(429, "insufficient_quota"), 1},
		{"a limit is reached", status(429, "rate_limit_exceeded"), 1},
		{"the key is wrong", status(401, ""), 1},
		{"the key may not use the model", status(403, ""), 1},
		{"the model is gone", status(404, "model_not_found"), 1},
		{"it is full", status(503, "server_is_overloaded"), 1},
		{"a safety check", status(400, "cyber_policy"), 1},
		{"a filter", filtered, 3},
		{"nobody there", modeltest.Fail(&net.OpError{Op: "dial", Err: errors.New("no route to host")}), 3},
		{"no shorter", long, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, path := worked(t, byServer, slices.Repeat([]modeltest.Reply{tt.reply}, tt.sent)...)
			before := now(t, s)
			evs, done := compactNow(t, s, "")
			if done.Err == nil || done.Result.Requests != tt.sent || !strings.Contains(done.Err.Error(), "is as it was") {
				t.Errorf("TurnComplete %+v", done)
			}
			if got := whom(m.Prompts())[2:]; slices.Contains(got, "model") || len(of[engine.NotByServer](evs)) != 0 {
				t.Errorf("it asks %q", got)
			}
			if now(t, s) != before || second(fromFile(t, path)) != before || s.window != 0 {
				t.Errorf("the conversation was\n%s\nand is\n%s", before, now(t, s))
			}
		})
	}
}

// pressed is a model that finds something wrong with the request to make the conversation
// short just when the user presses Esc.
type pressed struct {
	*modeltest.Model
	esc func()
}

func (p pressed) Stream(ctx context.Context, pr model.Prompt) (model.Stream, error) {
	if modeltest.Triggered(pr.Input) {
		p.esc()
		<-ctx.Done()
		return nil, &codexapi.APIError{StatusCode: 400, Code: "invalid_value", Message: "no"}
	}
	return p.Model.Stream(ctx, pr)
}

// TestByServerStopped: the user stops it while the server is asked. Whatever the server
// says to that, nobody goes on to ask the model, or says so; and the server is not put
// down as one that cannot.
func TestByServerStopped(t *testing.T) {
	var s *Session
	s, m, path := worked(t, func(c *Config) {
		byServer(c)
		c.Engine.Model = pressed{Model: c.Engine.Model.(*modeltest.Model), esc: func() {
			if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
				t.Error(err)
			}
		}}
	})
	before := now(t, s)
	start, err := s.StartCompact(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	evs := toEnd(t, s, start.TurnID)
	if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok || len(of[engine.NotByServer](evs)) != 0 {
		t.Errorf("events %q", happened(evs))
	}
	if _, saved := fromFile(t, path); now(t, s) != before || saved != before || s.unsealed.has("gpt-6-luna") || len(m.Prompts()) != 2 {
		t.Errorf("the conversation was\n%s\nand is\n%s", before, now(t, s))
	}
}

// TestByServerNotAsked: there is what the server cannot be told, or what the turn's model
// could not read. The model is asked at once, and the user knows why.
func TestByServerNotAsked(t *testing.T) {
	t.Run("what is to be kept", func(t *testing.T) {
		s, m, _ := worked(t, byServer, sums(1700))
		evs, done := compactNow(t, s, "端口号")
		not := of[engine.NotByServer](evs)
		if done.Err != nil || len(not) != 1 || !errors.Is(not[0].Err, errKeepWords) || not[0].N != 0 || not[0].Never {
			t.Fatalf("%+v, NotByServer %+v", done, not)
		}
		if got := whom(m.Prompts()); !slices.Equal(got, []string{"turn", "turn", "model"}) {
			t.Errorf("asked %q", got)
		}
	})
	t.Run("it does not fit", func(t *testing.T) {
		pl := looked()
		pl.windows["big"] = 60_000
		s, _ := at(t, pl, reads, byServer)
		turn(t, s, "看看")
		pl.windows["big"] = 25_000 // it was more than it is
		evs, done := compactNow(t, s, "")
		not := of[engine.NotByServer](evs)
		if done.Err != nil || len(not) != 1 || !errors.Is(not[0].Err, errTooLong) || strings.Contains(strings.Join(pl.asked, "|"), "sealed") {
			t.Errorf("%v, NotByServer %+v, asked %q", done.Err, not, pl.asked)
		}
	})
	t.Run("not wanted", func(t *testing.T) {
		s, m, _ := worked(t, nil, sums(1700))
		if evs, done := compactNow(t, s, ""); done.Err != nil || len(of[engine.NotByServer](evs)) != 0 {
			t.Errorf("%+v", done)
		}
		if got := whom(m.Prompts()); got[2] != "model" {
			t.Errorf("asked %q", got)
		}
	})
}

// TestByServerForAnother: the model before sums up for one that takes less (Lesson 98).
// Of the same family, that one can read what the server makes; of another, or nobody
// knows, it is written in words.
func TestByServerForAnother(t *testing.T) {
	for _, tt := range []struct {
		name       string
		big, small string
		want       string
	}{
		{"one family", "h", "h", "sealed"},
		{"another", "h-big", "h-small", "summary"},
		{"nobody knows", "", "", "summary"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl := looked()
			s, _ := at(t, pl, reads, byServer, func(c *Config) {
				c.Lookup = func(name string) models.Info {
					m := pl.lookup(name)
					m.CompHash = map[string]string{"big": tt.big, "small": tt.small}[name]
					return m
				}
			})
			turn(t, s, "看看")
			switchTo(t, s, "small")
			evs := hears(t, s, "接着干")
			if want := []string{"big turn", "big turn", "big " + tt.want, "small turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
				t.Fatalf("asked %q, want %q; %v", pl.asked, want, ended(evs).Err)
			}
			if not := of[engine.NotByServer](evs); (len(not) == 1) != (tt.want == "summary") {
				t.Errorf("NotByServer %+v", not)
			}
			if c := of[engine.Compacted](evs); len(c) != 1 || (c[0].Sealed != nil) != (tt.want == "sealed") || c[0].Sealed != nil && (c[0].Sealed.Model != "big" || c[0].Sealed.CompHash != "h") {
				t.Errorf("Compacted %+v", c)
			}
		})
	}
}

// TestByServerItself: before a turn, within one and after one, the session asks the server
// as it does the model; what the user has just said comes after what it made.
func TestByServerItself(t *testing.T) {
	t.Run("before", func(t *testing.T) {
		s, m, path := worked(t, func(c *Config) { window(100_000, 1500)(c); byServer(c) }, seals(1700), withUsage(modeltest.Answer("好。"), 400))
		evs := hears(t, s, "第二件")
		if got, want := happened(evs), []string{"compacting pre_turn", "request 1", "compacted pre_turn", "request 2", "complete"}; !slices.Equal(got, want) {
			t.Errorf("events %q, want %q", got, want)
		}
		in := m.Prompts()[3].Input
		if at := compact.Last(in); at != len(in)-2 || !in[at].IsSealed() || textOf(in[len(in)-1]) != "第二件" {
			t.Errorf("the turn asks with %q", describeItems(in))
		}
		if second(fromFile(t, path)) != now(t, s) {
			t.Error("the file has something else")
		}
	})
	t.Run("within", func(t *testing.T) {
		s, m, path := worked(t, func(c *Config) { window(100_000, 3_000)(c); byServer(c) },
			withUsage(modeltest.Calls(modeltest.Call("call_2", "lookup", `{"q":"b"}`)), 3_200), seals(3_300), withUsage(modeltest.Answer("好。"), 400))
		evs := hears(t, s, "第二件")
		if got, want := happened(evs), []string{"request 1", "compacting mid_turn", "request 2", "compacted mid_turn", "request 3", "complete"}; !slices.Equal(got, want) {
			t.Errorf("events %q, want %q", got, want)
		}
		if in := m.Prompts()[4].Input; !in[len(in)-1].IsSealed() {
			t.Errorf("the turn goes on with %q", describeItems(in))
		}
		if second(fromFile(t, path)) != now(t, s) {
			t.Error("the file has something else")
		}
	})
	t.Run("over the line", func(t *testing.T) { // by itself: no other would be shorter (TestSummaryOverLine)
		m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
			switch {
			case modeltest.Triggered(p.Input):
				return weighed(p, modeltest.Items(modeltest.Sealed("gpt-6-luna", 48_000)))
			case n == 1:
				return weighed(p, modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)))
			}
			return weighed(p, modeltest.Answer("好。"))
		})
		cfg := config(m)
		cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return about(5_000) }
		window(100_000, 2_500)(&cfg)
		byServer(&cfg)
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
	})
}

package session

import (
	"context"
	"fmt"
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
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 97: the request for a summary that is too long itself.

// strict is a server that counts the tokens of every request, and takes no more than
// limit of them (0: as many as there are). It says how many it takes if told is set. What
// it takes it answers: with a summary if it is asked for one, else with reply's.
type strict struct {
	limit int64
	told  bool
	// counts is how many tokens it makes of 100 of kcodex's; 0: as many.
	counts int64
	reply  func(n int, p model.Prompt) modeltest.Reply
	// got is what came in, one word a request, with its size.
	got []string
	// sizes are those of the requests, sums the requests for a summary among them.
	sizes []int64
	sums  []model.Prompt
	// refused is the last request of a turn that was too long.
	refused model.Prompt
}

func (s *strict) answer(n int, p model.Prompt) modeltest.Reply {
	size := tokencount.Items(p.Input)
	if !p.Declared { // else they are in the input
		size += tokencount.Tools(p.Tools)
	}
	if s.counts > 0 {
		size = size * s.counts / 100
	}
	s.sizes = append(s.sizes, size)
	word := "turn"
	if asksToSum(p) {
		word, s.sums = "summary", append(s.sums, p)
	}
	if s.limit > 0 && size > s.limit {
		if s.got = append(s.got, word+" refused"); word == "turn" {
			s.refused = p
		}
		e := &codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "Your input exceeds the context window of this model. Please adjust your input and try again."}
		if s.told {
			e = &codexapi.APIError{StatusCode: 400, Type: "BadRequestError", Message: fmt.Sprintf("This model's maximum context length is %d tokens. However, your prompt contains %d input tokens, which exceeds this limit even without any output tokens.", s.limit, size)}
		}
		return modeltest.Fail(e)
	}
	s.got = append(s.got, word)
	r := sums(0)
	if word != "summary" {
		r = s.reply(n, p)
	}
	return weighed(p, r).Completing(func(c *codexapi.Completed) {
		c.Usage.InputTokens, c.Usage.TotalTokens = int(size), int(size)+c.Usage.OutputTokens
	})
}

// asksFor has the model call lookup n times at once, for every message of the user's, and
// answer once it has what that returned, or a summary of it.
func asksFor(n int) func(int, model.Prompt) modeltest.Reply {
	return func(req int, p model.Prompt) modeltest.Reply {
		for _, it := range slices.Backward(p.Input) {
			if k, _ := fragment.KindOf(it); it.IsToolOutput() || k == fragment.ConversationSummary {
				return modeltest.Answer("好了。")
			}
			if userinput.ByUser(it) {
				break
			}
		}
		var calls []codexapi.Item
		for i := range n {
			calls = append(calls, modeltest.Call(fmt.Sprintf("call_%d_%d", req, i), "lookup", `{"q":"a"}`))
		}
		return modeltest.Calls(calls...)
	}
}

// lines is an output of about so many tokens, with its own words at both ends.
func lines(tokens int) string {
	return "从这里开始\n" + strings.Repeat("2031-05-06T07:00:00 a.go:12: a\n", tokens/17) + "到这里结束"
}

// against is a session with a model that srv answers for, and whose tool returns about so
// many tokens each time.
func against(t *testing.T, srv *strict, returns int, change ...func(*Config)) (*Session, string) {
	t.Helper()
	cfg := config(modeltest.NewFunc(t, srv.answer))
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return lines(returns) }
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	for _, c := range change {
		c(&cfg)
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	return s, cfg.Rollout.Path()
}

// TestSummaryFits: a round of four outputs takes the conversation from far under the line
// to twice the window. The request for the summary fits the first time: what the four
// returned is there, start and end; what the turn goes on with was made of all of it; and
// it is said what the summary was made without.
func TestSummaryFits(t *testing.T) {
	srv := &strict{limit: 20_000, reply: asksFor(4)}
	s, path := against(t, srv, 10_000, window(20_000, 0))
	evs := hears(t, s, "查四个，cones.csv 别动")
	if done := ended(evs); done.Err != nil {
		t.Fatal(done.Err)
	}
	if want := []string{"turn", "summary", "turn"}; !slices.Equal(srv.got, want) {
		t.Fatalf("the server got %q, want %q", srv.got, want)
	}
	if n := srv.sizes[1]; n > 20_000-replyRoom(20_000) || n < 15_000 {
		t.Errorf("the request for the summary has %d tokens", n)
	}
	in := srv.sums[0].Input
	if err := modeltest.PairingError(in); err != nil {
		t.Error(err)
	}
	outs := 0
	for _, it := range in {
		if it.IsToolOutput() {
			if outs++; !strings.HasPrefix(it.Output, "从这里开始") || !strings.HasSuffix(it.Output, "到这里结束") || !strings.Contains(it.Output, "tokens left out of this request…") {
				t.Errorf("an output is %.80q", it.Output)
			}
		}
	}
	if last := textOf(in[len(in)-1]); outs != 4 || !strings.Contains(last, "left out is the middle of 4 tool outputs.") {
		t.Errorf("%d outputs, asked with %q", outs, last)
	}
	cuts := of[engine.SummaryCut](evs)
	if len(cuts) != 1 || cuts[0].Left.Outputs != 4 || cuts[0].Refused != nil || cuts[0].Size != srv.sizes[1] && cuts[0].Size > cuts[0].Room {
		t.Errorf("SummaryCut %+v, want one", cuts)
	}
	if _, saved := fromFile(t, path); saved != now(t, s) || strings.Contains(saved, "left out of this request") {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestSummaryTools: the tools take room, once, whether they go beside the conversation or in
// it (Lesson 85). What is left for it is used: to leave out more than has to be would lose
// what the model could have read, and touch what the server knows from the request before.
func TestSummaryTools(t *testing.T) {
	for _, declared := range []bool{false, true} {
		t.Run(fmt.Sprint("in the conversation: ", declared), func(t *testing.T) {
			srv := &strict{limit: 20_000, reply: asksFor(1)}
			s, _ := against(t, srv, 8_000, func(c *Config) {
				for i := range 40 {
					c.Engine.Tools = append(c.Engine.Tools, codexapi.Tool{Type: "function", Name: fmt.Sprint("tool_", i), Description: strings.Repeat("what it is for, ", 15), Parameters: []byte(`{"type":"object","properties":{}}`)})
				}
				c.IncrementalTools = declared
				c.Lookup = func(name string) models.Info {
					return models.Info{Slug: name, ContextWindow: 20_000, EffectiveContextWindowPercent: 95, UseResponsesLite: declared}
				}
			})
			hears(t, s, "查一个")
			before := srv.sizes[1] // the request that had the first output, all of it
			if evs := hears(t, s, "再查一个"); ended(evs).Err != nil {
				t.Fatal(ended(evs).Err)
			}
			at := slices.Index(srv.got, "summary")
			if at < 0 || slices.Contains(srv.got, "summary refused") {
				t.Fatalf("the server got %q", srv.got)
			}
			if n := srv.sizes[at]; n > 17_500 || n < 17_000 {
				t.Errorf("the request for the summary has %d tokens of 17,500", n)
			}
			if first := srv.sums[0].Input; before < 11_000 || !slices.ContainsFunc(first, func(it codexapi.Item) bool { return it.Output == lines(8_000) }) {
				t.Errorf("the first output, which the server knows, is not as it was: %q", describeItems(first))
			}
		})
	}
}

// TestSummaryScale: this server makes more tokens of the same text than kcodex does. That
// was seen in what it said of the requests before, so the first one is short enough for it.
func TestSummaryScale(t *testing.T) {
	srv := &strict{counts: 130, reply: asksFor(1)}
	s, _ := against(t, srv, 9_000, window(20_000, 0), func(c *Config) { c.AutoCompact.Off = true })
	hears(t, s, "查一个")
	hears(t, s, "再查一个")
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	if n := srv.sizes[len(srv.sizes)-1]; n > 17_700 || n < 16_500 { // kcodex counts the scale in percent
		t.Errorf("the request for the summary has %d tokens, as the server counts, of 17,500", n)
	}
}

// TestSummaryWhole: as long as all of it fits, nothing is left out, and nothing is said.
func TestSummaryWhole(t *testing.T) {
	srv := &strict{limit: 20_000, reply: asksFor(1)}
	s, _ := against(t, srv, 10_000, window(20_000, 0))
	hears(t, s, "查一个")
	evs, done := compactNow(t, s, "")
	if done.Err != nil || len(of[engine.SummaryCut](evs)) != 0 || strings.Contains(textOf(srv.sums[0].Input[len(srv.sums[0].Input)-1]), "left out") {
		t.Errorf("%v, %+v", done.Err, of[engine.SummaryCut](evs))
	}
}

// TestSummaryWords: what the user pasted is most of the conversation, so the request for
// the summary has less of it. What stays of it in the conversation is made from the whole,
// not from that.
func TestSummaryWords(t *testing.T) {
	srv := &strict{limit: 20_000, reply: func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好了。") }}
	s, _ := against(t, srv, 0, window(20_000, 0), func(c *Config) { c.AutoCompact.Off = true })
	hears(t, s, "cones.csv 别动")
	hears(t, s, "看看这份日志：\n"+lines(17_800))
	before := s.history.ForPrompt()
	evs, done := compactNow(t, s, "")
	if cuts := of[engine.SummaryCut](evs); done.Err != nil || len(cuts) != 1 || cuts[0].Left.Messages != 1 {
		t.Fatalf("%v, %+v", done.Err, cuts)
	}
	byUser := func(items []codexapi.Item) string {
		return onFile(t, slices.DeleteFunc(slices.Clone(items), func(it codexapi.Item) bool { return !userinput.ByUser(it) }))
	}
	want := compact.Replace(before, "", "", compact.Room(19_000), 0).Items
	if got := byUser(s.history.ForPrompt()); got != byUser(want) {
		t.Errorf("of the user's words there is left\n%s\nwant\n%s", got, byUser(want))
	}
}

// TestSummaryNoRoom: what has to be in the request is too much by itself. Nothing is sent,
// and nothing is lost.
func TestSummaryNoRoom(t *testing.T) {
	srv := &strict{reply: asksFor(1)}
	s, _ := against(t, srv, 3_000, window(3_000, 0), func(c *Config) {
		c.AutoCompact.Off = true
		c.Instructions = strings.Repeat("每一步都先说为什么。", 400)
	})
	hears(t, s, "查一个")
	before, n := now(t, s), len(srv.got)
	_, done := compactNow(t, s, "")
	if done.Err == nil || !strings.Contains(done.Err.Error(), ErrNoRoomToAsk.Error()) || len(srv.got) != n || now(t, s) != before {
		t.Errorf("%v, after %q", done.Err, srv.got[n:])
	}
}

// TestSummaryRefused: nobody told kcodex how much this server takes. It is asked again
// with less, three times at most, and never as often as there are items.
func TestSummaryRefused(t *testing.T) {
	for _, tt := range []struct {
		name  string
		limit int64
		told  bool
		sums  int
		fails bool
	}{
		{"a little less", 10_000, false, 2, false},
		{"half of it", 6_200, false, 3, false},
		{"a quarter", 3_300, false, 4, false},
		{"it says how much", 3_300, true, 2, false},
		{"nothing is short enough", 1, false, 4, true},
		{"nor as it says", 1, true, 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := &strict{reply: asksFor(2)}
			s, path := against(t, srv, 1_700)
			for range 3 {
				hears(t, s, "查两个")
			}
			srv.limit, srv.told = tt.limit, tt.told
			before, asked := now(t, s), len(srv.got)
			evs, done := compactNow(t, s, "")
			got := srv.got[asked:]
			if len(got) != tt.sums || done.Result.Requests != tt.sums || (done.Err != nil) != tt.fails {
				t.Fatalf("%d requests of %v, then %v", len(got), srv.sizes[asked:], done.Err)
			}
			for i, n := range srv.sizes[asked+1:] {
				if n >= srv.sizes[asked+i] {
					t.Errorf("request %d is not shorter: %v", i+2, srv.sizes[asked:])
				}
			}
			if n := srv.sizes[len(srv.sizes)-1]; tt.told && !tt.fails && n > tt.limit-replyRoom(tt.limit) {
				t.Errorf("the last has %d tokens of %d, and leaves no room for the reply", n, tt.limit)
			}
			for _, p := range srv.sums {
				if err := modeltest.PairingError(p.Input); err != nil {
					t.Error(err)
				}
			}
			for _, cut := range of[engine.SummaryCut](evs) {
				if cut.Refused == nil {
					t.Errorf("it is not said that the server refused it: %+v", cut)
				}
			}
			if tt.fails {
				if now(t, s) != before {
					t.Error("the conversation is another")
				}
			} else if fragment.Last(s.history.ForPrompt(), fragment.ConversationSummary) < 0 {
				t.Error("there is no summary")
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Error("the file has something else")
			}
		})
	}
}

// TestSummaryRefusedThenNone: a request that was refused got no reply, so it is none of
// those that got one without a summary: of these there may still be as many.
func TestSummaryRefusedThenNone(t *testing.T) {
	bad := summaryTries - 1
	srv := &strict{reply: asksFor(2)}
	s, _ := against(t, srv, 1_700, func(c *Config) {
		c.Engine.Model = modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
			r := srv.answer(n, p)
			if got := srv.got[len(srv.got)-1]; got == "summary" && bad > 0 {
				bad--
				return weighed(p, modeltest.Answer(""))
			}
			return r
		})
	})
	for range 3 {
		hears(t, s, "查两个")
	}
	srv.limit = 6_200
	evs, done := compactNow(t, s, "")
	if done.Err != nil || len(of[engine.SummaryCut](evs)) != 2 || len(of[engine.NoSummary](evs)) != summaryTries-1 {
		t.Errorf("%v, after %q", done.Err, srv.got)
	}
}

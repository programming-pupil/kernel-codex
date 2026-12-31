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
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 98: the model changes, and the conversation is too long for the new one.

// place is a server with models of its own: how large the window of each is, by name. It
// refuses what does not fit, and a model that is gone, and writes down what it was asked.
type place struct {
	windows map[string]int64
	gone    map[string]error
	asked   []string // "big turn", "small summary 404"
	prompts []model.Prompt
	counts  int64                                       // what it says that a request had, if not 0
	says    bool                                        // how much a model takes, when it was sent more
	reply   func(n int, p model.Prompt) modeltest.Reply // to a turn; nil: "好。"
	summary func(n int, p model.Prompt) modeltest.Reply // nil: one of a page
	sealed  func(n int, p model.Prompt) modeltest.Reply // to a compaction_trigger; nil: one. Lesson 102
	shut    func(p model.Prompt) error                  // what it says of what it cannot open; nil: it opens all. Lesson 103
}

// notThere is what OpenAI says of a model it does not have.
func notThere(name string) error {
	return &codexapi.APIError{StatusCode: 404, Type: "invalid_request_error", Code: "model_not_found",
		Message: fmt.Sprintf("The model `%s` does not exist or you do not have access to it.", name)}
}

func (pl *place) answer(n int, p model.Prompt) modeltest.Reply {
	size := tokencount.Items(p.Input)
	if !p.Declared {
		size += tokencount.Tools(p.Tools)
	}
	what, reply := "turn", pl.reply
	if asksToSum(p) {
		what, reply = "summary", pl.summary
	} else if modeltest.Triggered(p.Input) {
		what, reply = "sealed", pl.sealed
	}
	pl.prompts = append(pl.prompts, p)
	note := func(how string) { pl.asked = append(pl.asked, strings.TrimSpace(p.Model+" "+what+" "+how)) }
	if err := pl.gone[p.Model]; err != nil {
		note("no")
		return modeltest.Fail(err)
	}
	if pl.shut != nil {
		if err := pl.shut(p); err != nil {
			note("shut")
			return modeltest.Fail(err)
		}
	}
	if w := pl.windows[p.Model]; size > w {
		note("too long")
		if pl.says {
			return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: fmt.Sprintf("This model's maximum context length is %d tokens. However, your messages resulted in %d tokens.", w, size)})
		}
		return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: fmt.Sprintf("Your input exceeds the context window of this model (%d of %d).", size, w)})
	}
	note("")
	if pl.counts != 0 {
		size = pl.counts
	}
	switch {
	case reply != nil:
		r := reply(n, p)
		if r.Err != nil && len(r.Events) == 0 {
			return r // it says no: nothing is billed
		}
		return withUsage(r, int(size))
	case what == "summary":
		return withUsage(modeltest.Items(modeltest.Message("final_answer", aSummary)), int(size))
	case what == "sealed":
		return withUsage(modeltest.Items(modeltest.Sealed(p.Model, 2_000)), int(size))
	}
	return withUsage(modeltest.Answer("好。"), int(size))
}

// lookup is the catalog of the place.
func (pl *place) lookup(name string) models.Info {
	return models.Info{Slug: name, ContextWindow: pl.windows[name], EffectiveContextWindowPercent: 95, CompHash: "h-" + name}
}

// at starts a session there, on the model called big, with a file; its path comes with it.
func at(t *testing.T, pl *place, change ...func(*Config)) (*Session, string) {
	t.Helper()
	cfg := config(modeltest.NewFunc(t, pl.answer))
	cfg.Engine.ModelName = "big"
	cfg.Lookup = pl.lookup
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	for _, c := range change {
		c(&cfg)
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	return s, path
}

// town has three: big takes 100,000 tokens, small 20,000, and huge 200,000.
func town() *place {
	return &place{windows: map[string]int64{"big": 100_000, "small": 20_000, "huge": 200_000}, gone: map[string]error{}}
}

// TestWhoAnswered: the model before is the one that answered last, with what it was asked
// with; one that was asked, and did not, is not, in the session or in its file.
func TestWhoAnswered(t *testing.T) {
	pl := town()
	pl.gone["huge"] = notThere("huge")
	pl.reply = func(int, model.Prompt) modeltest.Reply { return modeltest.Answer(long) }
	s, path := at(t, pl)
	check := func(when string, want answerer) {
		t.Helper()
		r, _ := fromFile(t, path)
		if s.last.by != want || r.last.by != want {
			t.Errorf("%s: %+v, and in the file %+v; want %+v", when, s.last.by, r.last.by, want)
		}
	}
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("high")}); err != nil {
		t.Fatal(err)
	}
	turn(t, s, "一")
	big := answerer{model: "big", effort: "high", compHash: "h-big"}
	check("answered", big)
	switchTo(t, s, "huge")
	if done := turn(t, s, "二"); done.Err == nil {
		t.Fatal("huge answered")
	}
	check("another was asked, and is not there", big)
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("small"), Effort: Value("low")}); err != nil {
		t.Fatal(err)
	}
	turn(t, s, "三")
	check("and one that is", answerer{model: "small", effort: "low", compHash: "h-small"})
	switchTo(t, s, "big")
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	check("made short, for a third", answerer{model: "big", effort: "low", compHash: "h-big"})
}

// TestWhoAnsweredWithoutCounting: a server that says nothing of usage; and a file from
// before Lesson 98, which says nothing of the family.
func TestWhoAnsweredWithoutCounting(t *testing.T) {
	cfg := config(modeltest.New(t, modeltest.Answer("好。").Completing(func(c *codexapi.Completed) { c.Usage = nil })))
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	turn(t, s, "一")
	want := answerer{model: "gpt-6-luna"}
	if r, _ := fromFile(t, path); s.last.by != want || r.last.by != want {
		t.Errorf("%+v, and in the file %+v; want %+v", s.last.by, r.last.by, want)
	}
}

// TestHandover: who sums up the conversation, and why.
func TestHandover(t *testing.T) {
	m := func(name string, window int64, hash string) models.Info {
		return models.Info{Slug: name, ContextWindow: window, EffectiveContextWindowPercent: 95, CompHash: hash}
	}
	big, small, same := m("big", 100_000, "a"), m("small", 20_000, "a"), m("same", 20_000, "a")
	other := m("other", 100_000, "b")
	for _, tt := range []struct {
		name string
		h    handing
		want engine.Handover
	}{
		{"nobody has answered", handing{now: small, due: true}, ""},
		{"it fits", handing{was: big, now: small}, ""},
		{"it does not, and it fitted before", handing{was: big, now: small, due: true}, engine.SmallerWindow},
		{"to a larger one, which is full too", handing{was: small, now: big, due: true}, ""},
		{"to one as large", handing{was: small, now: same, due: true}, ""},
		{"the same model", handing{was: big, now: big, due: true}, ""},
		{"as large, the server said no, and the one before has room", handing{was: small, now: same, due: true, refused: true, size: 15_000}, engine.TookLess},
		{"nor has that", handing{was: small, now: same, due: true, refused: true, size: 19_500}, ""},
		{"another family, and it is all text", handing{was: big, now: other}, ""},
		{"a part of it that it cannot open", handing{was: big, now: other, unopened: true}, engine.Sealed}, // Lesson 103: TestOpens has when that is
		{"nor can the same model, of another family by now", handing{was: big, now: m("big", 100_000, "c"), unopened: true}, engine.Sealed},
		{"and it does not fit either", handing{was: big, now: small, due: true, unopened: true}, engine.Sealed},
		{"nobody that can be asked has answered, and it cannot open it", handing{now: other, unopened: true}, engine.Sealed},
		{"no window is known", handing{was: m("x", 0, ""), now: m("y", 0, ""), due: true, refused: true, size: 10}, ""},
	} {
		if got := tt.h.why(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
	if sealedIn([]codexapi.Item{codexapi.UserMessage("一"), {Type: "reasoning"}}) || !sealedIn([]codexapi.Item{codexapi.UserMessage("一"), {Type: "compaction"}}) {
		t.Error("sealed")
	}
}

// TestAsTheOneBefore: the request for the summary is the next one that the model before
// would have been sent, whatever else has changed with the model: its effort and summary,
// its tools as it writes them, the pictures it sees, its access program. After it, all is
// the new one's.
func TestAsTheOneBefore(t *testing.T) {
	// updates: the effort of the one before may change in the conversation (Lesson 24), or
	// goes at the top of each request.
	for _, updates := range []bool{true, false} {
		t.Run(fmt.Sprintf("updates %v", updates), func(t *testing.T) { asTheOneBefore(t, updates) })
	}
}

func asTheOneBefore(t *testing.T, updates bool) {
	pl := town()
	pl.reply = func(n int, _ model.Prompt) modeltest.Reply {
		if n == 1 {
			return modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`))
		}
		return modeltest.Answer(long)
	}
	custom := codexapi.CustomTool("apply_patch", "", nil)
	daybreak := func(standard, more string) *models.AccessPrograms {
		return &models.AccessPrograms{Cyber: []string{standard, more}}
	}
	s, path := at(t, pl, func(c *Config) {
		c.Lookup = func(name string) models.Info {
			m := pl.lookup(name)
			m.SupportedReasoningLevels = []models.ReasoningLevel{{Effort: "low"}, {Effort: "medium"}, {Effort: "high"}}
			m.SupportsReasoningSummaryParameter, m.DefaultReasoningLevel = true, "medium"
			switch name {
			case "big":
				m.InputModalities, m.ApplyPatchToolType, m.SupportsReasoningEffortUpdates = []string{"text", "image"}, models.ApplyPatchFreeform, updates
				m.AvailableAccessPrograms = daybreak(codexapi.ProgramStandard, codexapi.ProgramDaybreakBlue)
			case "small":
				m.InputModalities, m.UseResponsesLite, m.ShellType = []string{"text"}, true, models.ShellDisabled
				m.AvailableAccessPrograms = daybreak(codexapi.ProgramStandard, codexapi.ProgramDaybreakRed)
			}
			return m
		}
		c.Engine.Tools = append(c.Engine.Tools, codexapi.Tool{Type: "function", Name: "apply_patch", Parameters: []byte(`{"type":"object","properties":{}}`),
			Freeform: &custom})
		c.IncrementalTools = true
		c.Access = AccessPrograms{Auto: true, Daybreak: true, Provider: ProgramsEnabled}
	})
	set := func(u SettingsUpdate) {
		t.Helper()
		if _, err := s.UpdateSettings(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	set(SettingsUpdate{Effort: Value("low"), Summary: Value("detailed")})
	r, err := s.StartTurnInput(t.Context(), userinput.Input{userinput.Text("看这张图"), userinput.Image(flat(t, 64, 64))}, SettingsUpdate{})
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, r.TurnID)
	set(SettingsUpdate{Effort: Value("high")})
	turn(t, s, "再看看")
	set(SettingsUpdate{Model: Value("small"), Effort: Value("medium"), Summary: Value("concise")})
	pl.windows["small"] = 700 // less than is there
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	was, sum := pl.prompts[2], pl.prompts[3]
	n := len(was.Input)
	if got, want := describeItems(sum.Input[:n]), describeItems(was.Input); !slices.Equal(got, want) {
		t.Errorf("the request for the summary starts\n%q\nand the one before was\n%q", got, want)
	}
	if !strings.Contains(fmt.Sprintf("%+v", sum.Input[:n]), "input_image") {
		t.Error("the picture is not in it")
	}
	was.Input, sum.Input, was.Meta, sum.Meta, was.TurnState, sum.TurnState, sum.ToolChoice = nil, nil, nil, nil, nil, nil, was.ToolChoice
	if a, b := asJSON(t, was), asJSON(t, sum); a != b {
		t.Errorf("beside the conversation it says\n%s\nand the one before said\n%s", b, a)
	}
	pl.windows["small"] = 20_000
	turn(t, s, "接着干")
	next := pl.prompts[4]
	if next.Model != "small" || next.Reasoning.Effort != "medium" || next.Reasoning.Summary != "concise" || next.AccessProgram != codexapi.ProgramDaybreakRed || !next.ResponsesLite {
		t.Errorf("the turn after it asks %+v", next)
	}
	want := answerer{model: "small", effort: "medium", summary: "concise", program: codexapi.ProgramDaybreakRed, compHash: "h-small"}
	if r, _ := fromFile(t, path); s.last.by != want || r.last.by != want {
		t.Errorf("last answered by %+v, and by the file %+v", s.last.by, r.last.by)
	}
}

// TestAsItWasAllowed: the one before was asked under no access program, and the saved choice
// has changed since. The request for the summary asks for none.
func TestAsItWasAllowed(t *testing.T) {
	pl := looked()
	s, _ := at(t, pl, reads, func(c *Config) {
		c.Lookup = func(name string) models.Info {
			m := pl.lookup(name)
			m.AvailableAccessPrograms = &models.AccessPrograms{Cyber: []string{codexapi.ProgramStandard, codexapi.ProgramDaybreakBlue}}
			return m
		}
	})
	turn(t, s, "看看")
	cfg := *s.cfg.Load()
	cfg.Access = AccessPrograms{Auto: true, Daybreak: true, Provider: ProgramsEnabled}
	s.cfg.Store(&cfg)
	switchTo(t, s, "small")
	turn(t, s, "接着干")
	var got []string
	for _, p := range pl.prompts[1:] {
		got = append(got, p.Model+" "+p.AccessProgram)
	}
	if want := []string{"big ", "big ", "small " + codexapi.ProgramDaybreakBlue}; !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
}

// TestHandoverByWhatIsKnown: the catalog says that the one before takes more, and the server
// said otherwise (Lesson 97).
func TestHandoverByWhatIsKnown(t *testing.T) {
	pl := looked()
	s, _ := at(t, pl, reads)
	turn(t, s, "看看")
	s.cfg.Load().windows.refused("big", 15_000, model.TooLong{})
	switchTo(t, s, "small")
	if done := turn(t, s, "接着干"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if want := []string{"big turn", "big turn", "small summary", "small turn"}; !slices.Equal(pl.asked, want) {
		t.Errorf("asked %q, want %q", pl.asked, want)
	}
}

// looked is a place where big has read three long outputs, 36,000 tokens or so.
func looked() *place {
	pl := town()
	pl.reply = func(n int, p model.Prompt) modeltest.Reply {
		if n > 1 {
			return modeltest.Answer("好。")
		}
		var calls []codexapi.Item
		for i := range 3 {
			calls = append(calls, modeltest.Call(fmt.Sprintf("call_%d", i), "lookup", `{"q":"a"}`))
		}
		return modeltest.Calls(calls...)
	}
	return pl
}

// reads has the tool return a long output, and tells each model what it is.
func reads(c *Config) {
	c.Engine.RunTool = func(context.Context, codexapi.Item) string { return strings.Repeat(long, 10) }
	c.InstructionsNow = func(_ *Config, m models.Info) string { return "你是 " + m.Slug + "。" }
}

// TestSwitchToSmaller: the one before is asked for the summary, without what the user has
// just said, and without a word of what the new one has to be told; the new one starts from
// the summary, with its own instructions, once, and the user's words last. The file has
// what the session has.
func TestSwitchToSmaller(t *testing.T) {
	pl := looked()
	s, path := at(t, pl, reads)
	turn(t, s, "看看")
	switchTo(t, s, "small")
	evs := hears(t, s, "接着干")
	if want := []string{"big turn", "big turn", "big summary", "small turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
		t.Fatalf("asked %q, %v; want %q", pl.asked, ended(evs).Err, want)
	}
	if got, want := happened(evs), []string{"compacting pre_turn", "request 1", "compacted pre_turn", "request 2", "complete"}; !slices.Equal(got, want) {
		t.Errorf("reported %q, want %q", got, want)
	}
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if c, ok := te.Event.(engine.Compacting); ok && (c.By != "big" || c.Why != engine.SmallerWindow || c.Line != 19_000) {
				t.Errorf("Compacting %+v", c)
			}
		}
	}
	sum, first := describeItems(pl.prompts[2].Input), describeItems(pl.prompts[3].Input)
	for _, it := range sum {
		if strings.Contains(it, "接着干") || strings.Contains(it, "small") {
			t.Errorf("the request for the summary has %q", it)
		}
	}
	if n := len(first); first[0] != "message developer 你是 small。" || first[1] != "message user 看看" || first[n-1] != "message user 接着干" || strings.Contains(strings.Join(first, "\n"), "你是 big") {
		t.Errorf("the new one reads %q", first)
	}
	if r, saved := fromFile(t, path); saved != now(t, s) || r.last != s.last || s.last.by.model != "small" {
		t.Errorf("the file has %+v\n%s\nthe session %+v\n%s", r.last, saved, s.last, now(t, s))
	}
}

// TestSwitchStopped: the user stops the turn while the one before sums up. What they said
// is there, and nothing that was for the new one; back on the one before, its next request
// goes on from its last.
func TestSwitchStopped(t *testing.T) {
	pl := looked()
	begun := modeltest.NewGate()
	pl.summary = func(int, model.Prompt) modeltest.Reply { return modeltest.Answer(aSummary).Hold(0, begun) }
	s, path := at(t, pl, reads)
	turn(t, s, "看看")
	before := pl.prompts[1].Input
	switchTo(t, s, "small")
	r, err := s.StartTurn(t.Context(), "接着干")
	if err != nil {
		t.Fatal(err)
	}
	begun.Wait(t)
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	toEnd(t, s, r.TurnID)
	if s.last.by.model != "big" {
		t.Errorf("last answered by %s", s.last.by.model)
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s\nthe session\n%s", saved, now(t, s))
	}
	switchTo(t, s, "big")
	turn(t, s, "算了，还是你来")
	next := describeItems(pl.prompts[len(pl.prompts)-1].Input)
	if want := describeItems(before); !slices.Equal(next[:len(want)], want) {
		t.Errorf("back on the one before, it reads\n%q\nand read\n%q", next, want)
	}
	if rest := strings.Join(next[len(before):], "\n"); strings.Contains(rest, "你是") || !strings.Contains(rest, "接着干") {
		t.Errorf("and more: %s", rest)
	}
}

// TestSwitchWithoutRoom: what stays in any case, the user's words, does not fit the new one:
// no summary would help, so none is asked for, and the conversation stays whole.
func TestSwitchWithoutRoom(t *testing.T) {
	pl := looked()
	pl.windows["small"] = 1_500
	s, _ := at(t, pl, reads, func(c *Config) { c.DeveloperInstructions = strings.Repeat("注释用中文写。", 160) })
	turn(t, s, strings.Repeat("看看。", 200))
	had := now(t, s)
	switchTo(t, s, "small")
	done := turn(t, s, strings.Repeat("接着干。", 20))
	var full *NoRoomError
	if !errors.As(done.Err, &full) || full.Alone || len(pl.asked) != 2 {
		t.Errorf("asked %q, %v", pl.asked, done.Err)
	}
	if had = strings.TrimSuffix(had, "]"); !strings.HasPrefix(now(t, s), had) || !strings.Contains(now(t, s)[len(had):], "接着干。") {
		t.Error("the conversation is not what it was")
	}
}

// TestSwitchNotShorter: the summary is no shorter than what was there, and the new one can
// just hold that. It goes on with it, and is told what it has to know.
func TestSwitchNotShorter(t *testing.T) {
	pl := town()
	pl.windows["small"], pl.counts = 8_000, 7_300
	pl.summary = func(int, model.Prompt) modeltest.Reply {
		return modeltest.Items(modeltest.Message("final_answer", aSummary+strings.Repeat("还有一件。", 4_000)))
	}
	s, _ := at(t, pl, reads)
	turn(t, s, "看看")
	switchTo(t, s, "small")
	evs := hears(t, s, "接着干")
	if ended(evs).Err != nil || !slices.Contains(happened(evs), "warning") {
		t.Fatalf("%q, %v", happened(evs), ended(evs).Err)
	}
	got := strings.Join(describeItems(pl.prompts[len(pl.prompts)-1].Input), "\n")
	if !strings.Contains(got, "你是 small") || !strings.Contains(got, "接着干") {
		t.Errorf("the new one reads %s", got)
	}
}

// TestSwitchToOneThatTakesLess: the new one is thought to take as much, and its server says
// no to the first request. The one before has read all of it: it is asked, and not the new
// one, which could read only a part.
func TestSwitchToOneThatTakesLess(t *testing.T) {
	pl := looked()
	s, _ := at(t, pl, reads, func(c *Config) {
		c.Lookup = func(name string) models.Info {
			m := pl.lookup(name)
			m.ContextWindow = 100_000 // for all it knows
			return m
		}
	})
	turn(t, s, "看看")
	switchTo(t, s, "small")
	evs := hears(t, s, "接着干")
	if want := []string{"big turn", "big turn", "small turn too long", "big summary", "small turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
		t.Fatalf("asked %q, %v; want %q", pl.asked, ended(evs).Err, want)
	}
	first := describeItems(pl.prompts[4].Input)
	if n := len(first); first[0] != "message developer 你是 small。" || first[n-1] != "message user 接着干" {
		t.Errorf("the new one reads %q", first)
	}
	// It took the short one, so now it is known how much it takes, and the user is told once.
	took := s.Model().ResolvedContextWindow()
	if got := warnings(evs); took >= 100_000 || len(got) != 1 || !strings.Contains(got[0], fmt.Sprintf("put model_context_window = %d into", took)) {
		t.Errorf("small is taken for %d; the user was told %q", took, got)
	}
	if got := warnings(hears(t, s, "再来")); len(got) != 0 {
		t.Errorf("told again: %q", got)
	}
}

// TestWordsForOneThatTakesLess: what the user said earlier is long. Beside the summary stays
// no more of it than the new model can do with, by what its server has just let on and not
// by the catalog; if that is still too much, the new model makes it short itself. The turn
// is not stopped, nor the one after.
func TestWordsForOneThatTakesLess(t *testing.T) {
	for _, tt := range []struct {
		name  string
		takes int64 // small
		says  bool  // the server says so
		words int   // of each of the five
		want  []string
	}{
		{"it says how much", 20_000, true, 2_500, []string{"small turn too long", "big summary", "small turn"}},
		{"it does not", 20_000, false, 2_500, []string{"small turn too long", "big summary", "small turn"}},
		{"it does not, and it is a lot", 15_000, false, 7_000, []string{"small turn too long", "big summary", "small turn too long", "small summary", "small turn"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl := looked()
			pl.says = tt.says
			s, _ := at(t, pl, func(c *Config) {
				c.Lookup = func(name string) models.Info {
					m := pl.lookup(name)
					m.ContextWindow = 300_000 // for all it knows
					return m
				}
			})
			pl.windows["big"], pl.windows["small"] = 300_000, tt.takes
			for i := range 5 {
				if err := ended(hears(t, s, fmt.Sprintf("第 %d 件。", i)+strings.Repeat("说明白 ", tt.words))).Err; err != nil {
					t.Fatal(err)
				}
			}
			switchTo(t, s, "small")
			n := len(pl.asked)
			if err := ended(hears(t, s, "接着干")).Err; err != nil || !slices.Equal(pl.asked[n:], tt.want) {
				t.Errorf("asked %q, %v; want %q", pl.asked[n:], err, tt.want)
			}
			if took := s.Model().ResolvedContextWindow(); tt.says && took != tt.takes || took >= 300_000 {
				t.Errorf("small is taken for %d", took)
			}
			if err := ended(hears(t, s, "再来")).Err; err != nil {
				t.Errorf("the turn after: %v", err)
			}
		})
	}
}

// handed is the HandedOn of evs, and how many there were.
func handed(evs []Event) (h engine.HandedOn, n int) {
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := te.Event.(engine.HandedOn); ok {
				h, n = e, n+1
			}
		}
	}
	return h, n
}

// TestTheOneBeforeCannot: whatever keeps the one before from summing up that another model
// may not have, the turn's does it, once, from as much as it can read; the user is told
// why; and the turn goes on. Next time, the one before is not asked first, till it answers
// again.
func TestTheOneBeforeCannot(t *testing.T) {
	status := func(n int, code string) error {
		return &codexapi.APIError{StatusCode: n, Code: code, Message: "no"}
	}
	for _, tt := range []struct {
		name string
		err  error // of the server
		no   error // of the administrator
		asks int   // how often big is asked for the summary
	}{
		{"it is not there any more", notThere("big"), nil, 1},
		{"the key may not use it", status(403, ""), nil, 1},
		{"a gateway without it", status(400, "unsupported_model"), nil, 1},
		{"it is too busy", status(429, "rate_limit_exceeded"), nil, 1},
		{"it takes less than it did", status(400, "context_length_exceeded"), nil, 1},
		{"it writes no summary", nil, nil, 3},
		{"it is not allowed any more", nil, errors.New("big is not allowed here"), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl := looked()
			pl.windows["small"] = 25_000
			s, path := at(t, pl, reads)
			turn(t, s, "看看")
			switchTo(t, s, "small")
			pl.gone["big"] = tt.err
			if tt.err == nil {
				pl.summary = func(_ int, p model.Prompt) modeltest.Reply {
					if p.Model == "big" {
						return modeltest.Calls(modeltest.Call("call_x", "lookup", `{"q":"b"}`))
					}
					return modeltest.Items(modeltest.Message("final_answer", aSummary))
				}
			}
			if tt.no != nil {
				cfg := *s.cfg.Load()
				cfg.Check = func(st Settings) error {
					if st.Model == "big" {
						return tt.no
					}
					return nil
				}
				s.cfg.Store(&cfg)
			}
			evs := hears(t, s, "接着干")
			asked := pl.asked[2:]
			if n := len(asked); ended(evs).Err != nil || n < tt.asks+2 || asked[n-1] != "small turn" || asked[n-2] != "small summary" {
				t.Fatalf("asked %q, %v", asked, ended(evs).Err)
			}
			if n := countPrefix(asked, "big"); tt.name == "it takes less than it did" {
				if n < 1 { // it asks with less first (Lesson 97)
					t.Errorf("asked %q", asked)
				}
			} else if n != tt.asks {
				t.Errorf("asked big %d times, want %d: %q", n, tt.asks, asked)
			}
			h, n := handed(evs)
			if n != 1 || h.From != "big" || h.To != "small" || h.Err == nil || tt.no != nil && !errors.Is(h.Err, tt.no) {
				t.Errorf("handed on %d times: %+v", n, h)
			}
			if s.last.by.model != "small" || now(t, s) != second(fromFile(t, path)) {
				t.Errorf("it is %s's now", s.last.by.model)
			}
			// Nobody tries it again; till it answers, for one reason or another.
			if s.absent.has("big") != true {
				t.Error("it would be asked first again")
			}
			pl.gone["big"], pl.summary = nil, nil
			if tt.no != nil {
				return
			}
			switchTo(t, s, "big")
			turn(t, s, "你又在了")
			if s.absent.has("big") {
				t.Error("it answered, and still counts as gone")
			}
		})
	}
}

func second[A, B any](_ A, b B) B { return b }

func countPrefix(in []string, prefix string) (n int) {
	for _, s := range in {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// TestNobodyElse: what another model does not change ends the turn, with one request, and
// no word of the conversation to the other.
func TestNobodyElse(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"a safety check", &codexapi.StreamError{Event: "response.failed", Code: "cyber_policy", Message: "flagged"}},
		{"no money", &codexapi.APIError{StatusCode: 429, Code: "insufficient_quota", Message: "no"}},
		{"the key", &codexapi.APIError{StatusCode: 401, Message: "no"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pl := looked()
			s, path := at(t, pl, reads)
			turn(t, s, "看看")
			had := strings.TrimSuffix(now(t, s), "]")
			switchTo(t, s, "small")
			pl.gone["big"] = tt.err
			evs := hears(t, s, "接着干")
			if want := []string{"big turn", "big turn", "big summary no"}; !slices.Equal(pl.asked, want) || !errors.Is(ended(evs).Err, tt.err) {
				t.Errorf("asked %q, %v", pl.asked, ended(evs).Err)
			}
			if _, n := handed(evs); n != 0 || s.absent.has("big") {
				t.Error("it was handed on")
			}
			if got := now(t, s); !strings.HasPrefix(got, had) || !strings.Contains(got, "接着干") || got != second(fromFile(t, path)) {
				t.Error("the conversation is not as it was, with what the user said")
			}
		})
	}
}

// TestNeitherCan: the turn ends, with what each of them said. Nothing is lost, and it was
// tried once: the next turn asks the new one alone.
func TestNeitherCan(t *testing.T) {
	pl := looked()
	s, path := at(t, pl, reads)
	turn(t, s, "看看")
	had := strings.TrimSuffix(now(t, s), "]")
	switchTo(t, s, "small")
	busy := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "small is busy"}
	pl.gone["big"], pl.gone["small"] = notThere("big"), busy
	evs := hears(t, s, "接着干")
	if want := []string{"big summary no", "small summary no"}; !slices.Equal(pl.asked[2:], want) {
		t.Errorf("asked %q", pl.asked)
	}
	err := ended(evs).Err
	if !errors.Is(err, pl.gone["big"]) || !errors.Is(err, busy) || !strings.Contains(err.Error(), "is as it was") {
		t.Errorf("it ends with %v", err)
	}
	if got := now(t, s); !strings.HasPrefix(got, had) || !strings.Contains(got, "接着干") || got != second(fromFile(t, path)) || s.last.by.model != "big" {
		t.Error("the conversation is not as it was, with what the user said")
	}
	hears(t, s, "再试试")
	if want := []string{"small summary no"}; !slices.Equal(pl.asked[4:], want) {
		t.Errorf("then asked %q", pl.asked[4:])
	}
	delete(pl.gone, "small")
	if evs := hears(t, s, "再试试"); ended(evs).Err != nil {
		t.Error(ended(evs).Err)
	}
}

// TestStoppedInTheMiddle: the user stops the one before. That is no error of its, and the
// other is not asked: they stopped the turn.
func TestStoppedInTheMiddle(t *testing.T) {
	pl := looked()
	begun := modeltest.NewGate()
	pl.summary = func(int, model.Prompt) modeltest.Reply { return modeltest.Answer(aSummary).Hold(0, begun) }
	s, _ := at(t, pl, reads)
	turn(t, s, "看看")
	switchTo(t, s, "small")
	r, err := s.StartTurn(t.Context(), "接着干")
	if err != nil {
		t.Fatal(err)
	}
	begun.Wait(t)
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	evs := toEnd(t, s, r.TurnID)
	if _, n := handed(evs); n != 0 || s.absent.has("big") || len(pl.asked) != 3 {
		t.Errorf("handed on %d times; asked %q", n, pl.asked)
	}
}

// failsAsStopped is a model that has an error to say about the request for the summary, and
// says it as the user stops the turn: it comes, and the turn is over.
type failsAsStopped struct {
	model.Model
	stop func()
	err  error
}

func (m *failsAsStopped) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if p.Model != "big" || !asksToSum(p) {
		return m.Model.Stream(ctx, p)
	}
	m.stop()
	<-ctx.Done()
	return nil, m.err
}

// TestStoppedAsItFails: what it says is about the one before, and still nobody else is asked,
// nor told that anybody was.
func TestStoppedAsItFails(t *testing.T) {
	pl := looked()
	both := &failsAsStopped{err: notThere("big")}
	s, _ := at(t, pl, reads, func(c *Config) { both.Model, c.Engine.Model = c.Engine.Model, both })
	both.stop = func() {
		if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
			t.Error(err)
		}
	}
	turn(t, s, "看看")
	switchTo(t, s, "small")
	r, err := s.StartTurn(t.Context(), "接着干")
	if err != nil {
		t.Fatal(err)
	}
	evs := toEnd(t, s, r.TurnID)
	if _, n := handed(evs); n != 0 || s.absent.has("big") || len(pl.asked) != 2 {
		t.Errorf("handed on %d times; asked %q", n, pl.asked)
	}
}

// TestAsPinned: the effort went up on the one before, and its requests say so in the
// conversation, and what they began with at the top (Lesson 24); another was tried since,
// and pinned its own. The request for the summary says at the top what the ones before did:
// else nothing of it is in the cache.
func TestAsPinned(t *testing.T) {
	pl := looked()
	pl.gone["huge"] = notThere("huge")
	s, _ := at(t, pl, reads, func(c *Config) {
		c.Lookup = func(name string) models.Info {
			m := pl.lookup(name)
			m.SupportedReasoningLevels, m.DefaultReasoningLevel = []models.ReasoningLevel{{Effort: "low"}, {Effort: "high"}}, "low"
			m.SupportsReasoningEffortUpdates = true
			return m
		}
	})
	turn(t, s, "看看")
	set := func(u SettingsUpdate) {
		t.Helper()
		if _, err := s.UpdateSettings(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	set(SettingsUpdate{Effort: Value("high")})
	turn(t, s, "再看看")
	set(SettingsUpdate{Model: Value("huge")})
	if done := turn(t, s, "你来"); done.Err == nil {
		t.Fatal("huge answered")
	}
	set(SettingsUpdate{Model: Value("small")})
	if done := turn(t, s, "你来"); done.Err != nil {
		t.Fatal(done.Err)
	}
	was, sum := pl.prompts[2], pl.prompts[4]
	if was.Model != "big" || sum.Model != "big" || was.Reasoning.Effort != "low" || sum.Reasoning.Effort != "low" {
		t.Errorf("asked %s at %+v, and for the summary %s at %+v", was.Model, was.Reasoning, sum.Model, sum.Reasoning)
	}
}

// TestNoWarmupForNothing: the conversation is too long for the model chosen. A warmup would
// send all of it, to be made short next.
func TestNoWarmupForNothing(t *testing.T) {
	for _, off := range []bool{false, true} {
		pl := looked()
		var warm *warming
		s, _ := at(t, pl, reads, func(c *Config) {
			warm = &warming{Model: c.Engine.Model.(*modeltest.Model)}
			c.Engine.Model, c.AutoCompact.Off = warm, off
		})
		turn(t, s, "看看")
		for _, name := range []string{"small", "huge"} {
			switchTo(t, s, name)
			submit(t, s, Prewarm{})
		}
		turn(t, s, "接着干") // takes it over, and waits for it
		var got []string
		for _, p := range warm.warmed() {
			got = append(got, p.Model)
		}
		if !slices.Equal(got, []string{"huge"}) {
			t.Errorf("off %v: warmed up %q, want huge alone", off, got)
		}
	}
}

// TestTooLargeSaysWhatHelps: with auto_compaction off, the turn sends nothing, and says what
// there is to do; not to switch back to a model that does not answer any more.
func TestTooLargeSaysWhatHelps(t *testing.T) {
	pl := looked()
	s, _ := at(t, pl, reads, func(c *Config) { c.AutoCompact.Off = true })
	turn(t, s, "看看")
	switchTo(t, s, "small")
	err := turn(t, s, "接着干").Err
	if e := new(TooLargeError); !errors.As(err, &e) || e.Gone || !strings.Contains(err.Error(), "big, which has read all of it, sums it up), or switch back to big") {
		t.Errorf("%v", err)
	}
	pl.gone["big"], pl.gone["small"] = notThere("big"), notThere("small")
	if _, done := compactNow(t, s, ""); done.Err == nil {
		t.Fatal("it was made short")
	}
	err = turn(t, s, "接着干").Err
	if e := new(TooLargeError); !errors.As(err, &e) || !e.Gone || strings.Contains(err.Error(), "switch back") {
		t.Errorf("%v", err)
	}
	delete(pl.gone, "small")
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	if err := turn(t, s, "接着干").Err; err != nil {
		t.Error(err)
	}
}

// TestWhatToSwitchBackTo: a session resumed on another model is told so; and to go back, if
// there is where to.
func TestWhatToSwitchBackTo(t *testing.T) {
	pl := town()
	for _, tt := range []struct {
		name string
		look func(string) models.Info
		no   error
		back bool
	}{
		{"it is in the catalog", pl.lookup, nil, true},
		{"no catalog knows it", models.Fallback, nil, false},
		{"it is not allowed", pl.lookup, errors.New("no"), false},
	} {
		s, path := at(t, pl)
		turn(t, s, "一")
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		cfg := config(modeltest.NewFunc(t, pl.answer))
		cfg.Engine.ModelName, cfg.Lookup = "huge", tt.look
		cfg.Check = func(st Settings) error {
			if st.Model == "big" {
				return tt.no
			}
			return nil
		}
		s2, _ := resume(t, path, cfg)
		t.Cleanup(func() { _ = s2.ShutdownAndWait(context.Background()) })
		var got string
		for _, ev := range hears(t, s2, "二") {
			if te, ok := ev.Msg.(TurnEvent); ok {
				if w, ok := te.Event.(engine.Warning); ok {
					got += w.Message
				}
			}
		}
		if !strings.Contains(got, "recorded with model `big`") || strings.Contains(got, "Consider") != tt.back {
			t.Errorf("%s: warns %q", tt.name, got)
		}
	}
}

// TestSaidAndBilled: a turn, and a user who asks for it, are told who sums the conversation
// up; one who asks is told nothing if it is the model they chose. The request is that
// model's in the account; and how large the conversation is, is measured by the new one's
// window.
func TestSaidAndBilled(t *testing.T) {
	for _, asked := range []bool{false, true} {
		pl := looked()
		s, _ := at(t, pl, reads)
		turn(t, s, "看看")
		switchTo(t, s, "small")
		var evs []Event
		if asked {
			evs, _ = compactNow(t, s, "")
		} else {
			evs = hears(t, s, "接着干")
		}
		var said []engine.Compacting
		for _, ev := range evs {
			te, _ := ev.Msg.(TurnEvent)
			switch e := te.Event.(type) {
			case engine.Compacting:
				said = append(said, e)
			case engine.Compacted:
				if e.Before.Window != 19_000 || e.After.Window != 19_000 {
					t.Errorf("measured by %d, then %d", e.Before.Window, e.After.Window)
				}
			}
		}
		billed := map[string]int{}
		for k, n := range s.Spent().Kinds {
			billed[k.Model] += n.Requests
		}
		if len(said) != 1 || said[0].By != "big" || said[0].Why != engine.SmallerWindow || said[0].Size.Total() < 30_000 || (said[0].Phase == engine.Asked) != asked {
			t.Errorf("asked %v: said %+v", asked, said)
		}
		if billed["big"] != 3 || billed["small"] != len(pl.asked)-3 {
			t.Errorf("billed %v of %q", billed, pl.asked)
		}
		if asked {
			turn(t, s, "接着干")
			evs, _ = compactNow(t, s, "")
			if slices.ContainsFunc(happened(evs), func(h string) bool { return strings.HasPrefix(h, "compacting") }) {
				t.Errorf("small sums up its own: %q", happened(evs))
			}
		}
	}
}

// TestSealed: the server has sealed a part of the conversation for the family of the one
// before. The conversation is short, and fits; no summary of it is shorter. It gives way to
// one all the same, or the new one would be sent what it cannot open; and the new one writes
// that itself, of what was said (Lesson 103; before that, the one before did). One of the same
// family can open it, and is sent it. A name may be of another family by now: what counts is
// what it was when it answered.
func TestSealed(t *testing.T) {
	for _, tt := range []struct {
		to   string
		want []string
	}{
		{"huge", []string{"big turn", "huge summary", "huge turn"}},
		{"small", []string{"big turn", "small turn"}},
		{"big", []string{"big turn", "big summary", "big turn"}},
	} {
		pl, answered := town(), false
		pl.reply = func(n int, _ model.Prompt) modeltest.Reply {
			if n > 1 {
				return modeltest.Answer("好。")
			}
			return modeltest.Items(codexapi.Item{Type: "compaction", ID: "cmp_1", EncryptedContent: "gAAA"}, modeltest.Message("final_answer", "好。"))
		}
		s, _ := at(t, pl, reads, func(c *Config) {
			c.Lookup = func(name string) models.Info {
				m := pl.lookup(name)
				if name == "small" {
					m.CompHash = "h-big"
				}
				if name == "big" && answered {
					m.CompHash = "h-new"
				}
				return m
			}
		})
		turn(t, s, "看看")
		answered = true
		switchTo(t, s, tt.to)
		evs := hears(t, s, "接着干")
		if ended(evs).Err != nil || !slices.Equal(pl.asked, tt.want) {
			t.Errorf("to %s: asked %q, %v", tt.to, pl.asked, ended(evs).Err)
		}
		last := pl.prompts[len(pl.prompts)-1].Input
		if got := slices.ContainsFunc(last, func(it codexapi.Item) bool { return it.Type == "compaction" }); got != (tt.to == "small") {
			t.Errorf("%s is sent what is sealed: %v", tt.to, got)
		}
	}
}

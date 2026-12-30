package session

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 98: the model changes, and the conversation is too long for the new one.

// place is a server with models of its own: how large the window of each is, by name. It
// refuses what does not fit, and a model that is gone, and writes down what it was asked.
type place struct {
	windows map[string]int64
	gone    map[string]error
	asked   []string // "big turn", "small summary 404"
	prompts []model.Prompt
	reply   func(n int, p model.Prompt) modeltest.Reply // to a turn; nil: "好。"
	summary func(n int, p model.Prompt) modeltest.Reply // nil: one of a page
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
	}
	pl.prompts = append(pl.prompts, p)
	note := func(how string) { pl.asked = append(pl.asked, strings.TrimSpace(p.Model+" "+what+" "+how)) }
	if err := pl.gone[p.Model]; err != nil {
		note("no")
		return modeltest.Fail(err)
	}
	if w := pl.windows[p.Model]; size > w {
		note("too long")
		return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: fmt.Sprintf("Your input exceeds the context window of this model (%d of %d).", size, w)})
	}
	note("")
	switch {
	case reply != nil:
		return withUsage(reply(n, p), int(size))
	case what == "summary":
		return withUsage(modeltest.Items(modeltest.Message("final_answer", handoff)), int(size))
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

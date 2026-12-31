package session

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// knowsNo is what a server says that does not know items of type typ, in OpenAI's words, if p has
// one.
func knowsNo(p model.Prompt, typ string) error {
	for _, it := range p.Input {
		if it.Type == typ {
			return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_value", Param: "input[3]",
				Message: "Invalid value: '" + typ + "'. Supported values are: 'function_call', 'function_call_output', and 'message'."}
		}
	}
	return nil
}

func from(provider string) func(*Config) {
	return func(c *Config) { c.Provider = provider }
}

// TestWhoseModel: the provider is part of who answered last, in the session and in its file. A
// model of the same name with another is another: it has none of the conversation in its cache,
// and it is the one to ask, not the one before.
func TestWhoseModel(t *testing.T) {
	pl := town()
	pl.reply = func(int, model.Prompt) modeltest.Reply { return modeltest.Answer(strings.Repeat(long, 5)) }
	s, path := at(t, pl, reads, from("corp"))
	turn(t, s, "一")
	want := answerer{model: "big", compHash: "h-big", provider: "corp"}
	if r, _ := fromFile(t, path); s.last.by != want || r.last.by != want {
		t.Errorf("%+v, and in the file %+v; want %+v", s.last.by, r.last.by, want)
	}
	c := s.cfg.Load()
	now, just := &requestTools{}, promptcache.Kept{Read: time.Now()}
	if c.cold(want, just, nil, now) || !c.cold(answerer{model: "big", compHash: "h-big"}, just, nil, now) {
		t.Error("what another provider's server read is not in this one's cache")
	}
	for _, text := range []string{"二", "三", "四", "五"} {
		turn(t, s, text)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Too long for the model it goes on with: the one before could sum it up, and is with corp.
	for provider, first := range map[string]string{"corp": "big summary", "openai": "small summary"} {
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		copied := t.TempDir() + "/rollout-copy.jsonl"
		if err := os.WriteFile(copied, saved, 0o600); err != nil {
			t.Fatal(err)
		}
		pl.asked = nil
		s := again(t, pl, copied, on("small"), from(provider), func(c *Config) { c.CompactBy = "" })
		if done := turn(t, s, "二"); done.Err != nil || pl.asked[0] != first {
			t.Errorf("%s: asked %q, want %q first; %v", provider, pl.asked, first, done.Err)
		}
		_ = s.ShutdownAndWait(context.Background())
	}
}

// TestWhoseModelOfOld: a turn in a file from before this lesson does not say whose the model was:
// it was that of the provider the session began with.
func TestWhoseModelOfOld(t *testing.T) {
	for provider, want := range map[string]string{"": "corp", "gw": "gw", "openai": ""} {
		saved := savedOf(t, rollout.Item{Type: rollout.TurnContextLine, Payload: map[string]string{"turn_id": "t", "model": "big", "model_provider": provider}},
			rollout.Item{Type: rollout.ResponseItemLine, Payload: modeltest.Message("final_answer", "好。")})
		saved.Meta.ModelProvider = "corp"
		r := Restore(saved)
		if r.last.by.model != "big" || r.last.by.provider != want {
			t.Errorf("a turn with %q: %+v, want %q", provider, r.last.by, want)
		}
	}
}

// TestMovedIsToldOnce: before the first request, and not again; nor if it was tried in vain and
// the user went back.
func TestMovedIsToldOnce(t *testing.T) {
	pl := town()
	s, path := at(t, pl, reads)
	turn(t, s, "一")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	corp := again(t, pl, path, from("corp"), func(c *Config) { c.CompactBy = "" })
	pl.gone["big"] = notThere("big")
	evs := hears(t, corp, "二")
	if got := of[engine.Moved](evs); len(got) != 1 || got[0].From != "openai" || got[0].To != "corp" || ended(evs).Err == nil {
		t.Errorf("%+v, %v", got, ended(evs).Err)
	}
	if err := corp.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	delete(pl.gone, "big")
	s = again(t, pl, path, func(c *Config) { c.CompactBy = "" })
	if got := of[engine.Moved](hears(t, s, "三")); got != nil {
		t.Errorf("nobody else answered: %+v", got)
	}
}

// TestMovedBeforeSummary: the first that the other provider is asked for may be a summary: the
// user hears of the move before that, and with it of what is not sent at all, here a search for
// tools, which the session has no more.
func TestMovedBeforeSummary(t *testing.T) {
	s, path := at(t, town(), reads, func(c *Config) {
		c.Engine.Model = modeltest.New(t, searchCall("s1", "refund"), modeltest.Answer("好。"), modeltest.Answer(strings.Repeat(long, 10)))
	})
	turn(t, s, "一")
	turn(t, s, "说长一点")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	s = again(t, town(), path, from("corp"), func(c *Config) { c.CompactBy = "" })
	evs, done := compactNow(t, s, "")
	if got := of[engine.Moved](evs); done.Err != nil || len(got) != 1 || got[0].To != "corp" || got[0].Lookups != 1 {
		t.Errorf("%+v, %v", got, done.Err)
	}
	if got := of[engine.Moved](hears(t, s, "二")); got != nil {
		t.Errorf("and again: %+v", got)
	}
}

// TestMadeInAReplyElsewhere: what is made in the middle of a reply is made by who replied, and
// not by the provider the session began with. The file says so too.
func TestMadeInAReplyElsewhere(t *testing.T) {
	pl := town()
	s, path := at(t, pl, reads)
	turn(t, s, "一")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	s = again(t, pl, path, from("corp"))
	pl.reply = func(int, model.Prompt) modeltest.Reply {
		return modeltest.Items(codexapi.Item{Type: "compaction", ID: "cmp_1", EncryptedContent: "x"}, modeltest.Message("final_answer", "好。"))
	}
	turn(t, s, "二")
	if r, _ := fromFile(t, path); r.sealedBy == nil || r.sealedBy.Provider != "corp" || s.madeBy().Provider != "corp" {
		t.Errorf("made by %+v, by the file by %+v", s.madeBy(), r.sealedBy)
	}
}

// TestLearnedOnTheSide: the first that a server gets may be a warmup, or a request for a summary.
// What it says of that holds for the turn, which is not refused any more.
func TestLearnedOnTheSide(t *testing.T) {
	custom := modeltest.CustomCall("c1", "exec", "x")
	begin := func(t *testing.T) string {
		s, path := at(t, town(), reads, func(c *Config) {
			c.Engine.Model = modeltest.New(t, modeltest.Calls(custom), modeltest.Answer("好。"))
		})
		turn(t, s, "一")
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		return path
	}
	picky := func(_ int, p model.Prompt) modeltest.Reply {
		if err := knowsNo(p, "custom_tool_call"); err != nil {
			return modeltest.Fail(err)
		}
		if asksToSum(p) {
			return modeltest.Items(modeltest.Message("final_answer", aSummary))
		}
		return modeltest.Answer("好。")
	}
	learned := func(evs []Event) (n int) {
		for _, ev := range of[engine.NotRead](evs) {
			if ev.Kind != dialect.CustomTools || ev.N != 1 {
				t.Errorf("%+v", ev)
			}
			n++
		}
		return n
	}
	upTo := func(s *Session, id string) (evs []Event) {
		for {
			ev := next(t, s)
			evs = append(evs, ev)
			if _, over := ev.Msg.(TurnComplete); over && ev.ID == id {
				return evs
			}
		}
	}

	t.Run("a warmup", func(t *testing.T) {
		m := &refusing{Model: modeltest.NewFunc(t, picky)}
		s := again(t, town(), begin(t), func(c *Config) { c.Engine.Model, c.CompactBy = m, "" })
		if _, err := s.Submit(t.Context(), Prewarm{}); err != nil {
			t.Fatal(err)
		}
		r, err := s.StartTurn(t.Context(), "二")
		if err != nil {
			t.Fatal(err)
		}
		if n := learned(upTo(s, r.TurnID)); n != 1 || len(m.warmups) != 2 || len(m.Prompts()) != 1 {
			t.Errorf("heard of %d times, %d warmups and %d requests; want 1, 2 and 1", n, len(m.warmups), len(m.Prompts()))
		}
	})
	t.Run("a summary", func(t *testing.T) {
		m := modeltest.NewFunc(t, picky)
		s := again(t, town(), begin(t), func(c *Config) { c.Engine.Model, c.CompactBy = m, "" })
		r, err := s.StartCompact(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		evs := upTo(s, r.TurnID)
		if n := learned(evs); n != 1 || ended(evs).Err != nil || len(m.Prompts()) != 2 {
			t.Errorf("heard of %d times, %d requests, %v; want 1, 2", n, len(m.Prompts()), ended(evs).Err)
		}
	})
}

// refusing is a model whose warmups are held to the same as its requests.
type refusing struct {
	*modeltest.Model
	warmups []model.Prompt
}

func (r *refusing) Prewarm(_ context.Context, p model.Prompt) (*model.Warmed, error) {
	r.warmups = append(r.warmups, p)
	return &model.Warmed{}, knowsNo(p, "custom_tool_call")
}

// TestMadeShortElsewhere: what a server made of the conversation goes to another that is said to
// make conversations short itself, and that does not know the item. It is made again of what was
// said, as if it could not be opened (Lesson 103), and not lost.
func TestMadeShortElsewhere(t *testing.T) {
	pl := town()
	s, path := sealedOn(t, pl)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	pl.shut = func(p model.Prompt) error { return knowsNo(p, "compaction") }
	s = again(t, pl, path, from("corp"), func(c *Config) {
		c.CompactBy = ""
		c.Lookup = func(name string) models.Info { m := pl.lookup(name); m.CompHash = ""; return m }
	})
	evs := hears(t, s, "三")
	if want := []string{"big turn shut", "big summary", "big turn"}; ended(evs).Err != nil || !slices.Equal(pl.asked, want) {
		t.Errorf("asked %q, want %q; %v", pl.asked, want, ended(evs).Err)
	}
	if got := saidIn(pl.prompts[1]); !slices.Equal(got, []string{"别动 legacy/", "二"}) {
		t.Errorf("it sums up %q", got)
	}
}

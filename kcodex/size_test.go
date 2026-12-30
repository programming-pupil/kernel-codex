package kcodex_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 88: how big a request is, before it goes.

// unseen is what a server has in every request that nobody can see.
const unseen = 100

// meter is a model that answers with what is next in script, and counts each
// request as a server would: what is in it, by tokencount's own rules, so that
// a wrong sum shows and a bad guess does not, and unseen. A reply that has a
// usage already keeps it.
type meter struct {
	*modeltest.Model
	script []modeltest.Reply
	sums   func() modeltest.Reply // the reply to a request for a summary; nil: the next in script
}

func newMeter(t *testing.T) *meter {
	m := &meter{}
	m.Model = modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		var r modeltest.Reply
		switch {
		case m.sums != nil && p.Meta.Kind == model.KindCompaction:
			r = m.sums()
		case len(m.script) == 0:
			return modeltest.Fail(errors.New("no reply"))
		default:
			r = m.script[0]
			m.script = m.script[1:]
		}
		wrote := 0
		for _, ev := range r.Events {
			switch ev := ev.(type) {
			case codexapi.OutputItemDone:
				wrote += int(tokencount.Item(ev.Item))
			case codexapi.Completed:
				if ev.Usage == nil {
					return r.Completing(func(c *codexapi.Completed) {
						c.Usage = &codexapi.Usage{InputTokens: int(held(p)), OutputTokens: wrote, TotalTokens: int(held(p)) + wrote}
					})
				}
			}
		}
		return r
	})
	return m
}

// held is how many tokens p has.
func held(p model.Prompt) int64 {
	beside := p.Tools
	if p.Declared {
		beside = slices.DeleteFunc(slices.Clone(beside), func(t codexapi.Tool) bool { return !t.Hosted() })
	}
	return tokencount.Items(p.Input) + tokencount.Tools(beside) + unseen
}

func uncounted(r modeltest.Reply) modeltest.Reply {
	return r.Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{} })
}

// TestWalkSize: a session is gone on with, closed and resumed by a program with
// other tools and instructions, forked, taken back a turn, put on another model; its replies call a tool that puts out a
// lot, or a little, and some come without a usage; it is made short, some sessions by
// themselves (Lesson 96). How big each request is said
// to be is what it is, to the token, however it came to be: from the first count
// on. Until the first reply after a change of the model, or of the program, it
// may be said to be bigger, never smaller.
func TestWalkSize(t *testing.T) {
	counts, guesses, searching, shorts, bySelf := 0, 0, 0, 0, 0
	for seed := range uint64(30) {
		r := rand.New(rand.NewPCG(seed, 88))
		m := newMeter(t)
		look := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "look", Description: "Looks into the till.",
			Parameters: []byte(`{"type":"object","properties":{"lines":{"type":"integer"}},"required":["lines"]}`)},
			func(_ context.Context, a struct{ Lines int }) (string, error) {
				return strings.Repeat("2031-05-05 17:02:00 id=50231 store=S02 fen=4747\n", a.Lines), nil
			})
		// Two programs take turns with the session: the other one has more tools,
		// one of them the server's, and tells the model to be somebody else.
		refund := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "refund", Description: strings.Repeat("Says what became of a refund. ", 20),
			Parameters: []byte(`{"type":"object","properties":{}}`)}, func(context.Context, struct{}) (string, error) { return "no", nil })
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是跑堂。", Tools: []kcodex.Tool{look},
			SessionsDir: filepath.Join(t.TempDir(), "sessions"), Cwd: t.TempDir()}
		if seed >= 20 {
			cfg.ModelOverrides.AutoCompactTokenLimit = 12_000
			m.sums = func() modeltest.Reply { return modeltest.Answer("## Task\n" + strings.Repeat("好。", 1+r.IntN(200))) }
		}
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Instructions, cfg.Tools = "你是店长。", []kcodex.Tool{look, refund}
		cfg.WebSearch.Mode = "live"
		b, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		var log []string
		turns := 0
		moved := false // the model changed, and no reply has counted a request since
		for step := range 12 {
			did := r.IntN(9)
			old := s
			var short kcodex.Compacted
			switch {
			case did == 0 && turns > 0:
				_ = s.Close()
				a, b = b, a
				s, err = a.ResumeID(t.Context(), s.ID())
				moved = true // the Agent's model, not the one it was on
			case did == 1 && turns > 0:
				s, err = a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Copy: r.IntN(2) == 0})
				_ = old.Close()
				moved = true
			case did == 2 && turns > 1:
				s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
				_ = old.Close()
				turns--
				moved = true // the last count may be another model's now
			case did == 3:
				name := []string{"gpt-6-luna", "gpt-6.2-sol", "gpt-5.5"}[r.IntN(3)]
				_, err = s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(name)})
				moved = true
			case did == 8 && turns > 0: // Lesson 95
				m.script = []modeltest.Reply{modeltest.Answer("## Task\n" + strings.Repeat("好。", 1+r.IntN(200)))}
				before := len(m.Prompts())
				var sent kcodex.ContextSize
				short, err = s.Compact(t.Context(), "", func(ev kcodex.Event) {
					if ev, ok := ev.(kcodex.RequestSent); ok {
						sent = ev.Context
					}
				})
				turns++
				if ps := m.Prompts(); len(ps) == before+1 && !moved {
					is := held(ps[before]) - tokencount.Item(ps[before].Input[len(ps[before].Input)-1])
					if sent.Counted == 0 {
						is -= unseen
					}
					if sent.Total() != is {
						t.Fatalf("seed %d, step %d: the request for a summary is said to be %+v, and is %d, but for what asks for it", seed, step, sent, is)
					}
				}
				if errors.Is(err, kcodex.ErrNotShorter) || errors.Is(err, kcodex.ErrNothingToCompact) {
					err = nil
				} else if err == nil {
					moved = false // all of it is estimated now, on this model
					shorts++
				}
			}
			m.script = nil
			says := ""
			for i := range r.IntN(3) {
				reply := modeltest.Calls(modeltest.Call(fmt.Sprintf("call_%d_%d", step, i), "look", fmt.Sprintf(`{"lines":%d}`, []int{1, 300}[r.IntN(2)])))
				says += " call"
				if r.IntN(4) == 0 {
					reply, says = uncounted(reply), says+", no usage"
				}
				m.script = append(m.script, reply)
			}
			reply := modeltest.Items(modeltest.Reasoning("gpt-6-luna"), modeltest.Message("final_answer", strings.Repeat("好。", 1+r.IntN(50))))
			if r.IntN(4) == 0 {
				reply, says = uncounted(reply), says+" answer, no usage"
			}
			m.script = append(m.script, reply)
			log = append(log, fmt.Sprintf("%d: did %d, then%s", step, did, says))
			fail := func(format string, args ...any) {
				t.Helper()
				t.Fatalf("seed %d: %s\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"))
			}
			if err != nil {
				fail("%v", err)
			}
			before := len(m.Prompts())
			words := fmt.Sprintf("第 %d 句", step)
			var sizes []kcodex.ContextSize
			fresh := map[int]bool{} // which requests are the first after it was made short
			_, err = s.Run(t.Context(), words, func(ev kcodex.Event) {
				switch ev := ev.(type) {
				case kcodex.RequestSent:
					sizes = append(sizes, ev.Context)
				case kcodex.Compacted:
					bySelf++
					fresh[len(sizes)] = true
				}
			})
			if err != nil {
				fail("%v", err)
			}
			turns++
			ps, metas := m.Prompts()[before:], m.Metas()[before:]
			if len(ps) != len(sizes) {
				fail("%d requests, %d sizes", len(ps), len(sizes))
			}
			if short.Summary != "" {
				if n := short.After.Total() + tokencount.Item(codexapi.UserMessage(words)); n != sizes[0].Total() {
					fail("made short, it was said to be %+v, and is %+v with %q", short.After, sizes[0], words)
				}
			}
			for i, n := range sizes {
				is := held(ps[i])
				if metas[i].Kind == model.KindCompaction { // but for what asks for it
					is -= tokencount.Item(ps[i].Input[len(ps[i].Input)-1])
				}
				if fresh[i] {
					moved = false // all of it is estimated now, on this model
				}
				if slices.ContainsFunc(ps[i].Tools, codexapi.Tool.Hosted) {
					searching++
				}
				if n.Counted == 0 {
					is -= unseen
					guesses++
				} else {
					counts++
				}
				if n.Total() < is || n.Total() > is && !moved || n.Total() > is+6_000 {
					fail("request %d of this turn, on %s, is said to be %+v, and is %d", i+1, ps[i].Model, n, is)
				}
				if i+1 < len(sizes) && sizes[i+1].Counted != n.Counted {
					moved = false
				}
			}
			last := sizes[len(sizes)-1]
			now, err := s.ContextSize(t.Context())
			if err != nil || now.Total() < held(ps[len(ps)-1])-unseen {
				fail("now it is said to be %+v (%v), after a request of %+v", now, err, last)
			}
			if now.Counted != last.Counted {
				moved = false
			}
		}
		_ = s.Close()
	}
	t.Logf("%d requests went by a count, %d by a guess at all of it; %d had web_search; made short %d times, and %d by itself", counts, guesses, searching, shorts, bySelf)
	if guesses < 10 || counts < 3*guesses || searching < 50 || shorts < 5 || bySelf < 10 {
		t.Error("too few to say")
	}
}

// TestSizeSuspended: a turn suspended while a reply is on its way, and gone on
// with by another program: what the reply had written by then is in the history,
// and in no count.
func TestSizeSuspended(t *testing.T) {
	m, g := newMeter(t), modeltest.NewGate()
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是跑堂。",
		SessionsDir: filepath.Join(t.TempDir(), "sessions"), Cwd: t.TempDir()}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer func() { _ = s.Close() }()
	m.script = []modeltest.Reply{modeltest.Answer("一。")}
	if _, err := s.Run(t.Context(), "第一句", nil); err != nil {
		t.Fatal(err)
	}
	was, err := s.ContextSize(t.Context())
	if err != nil || was.Counted == 0 || was.Estimated != 0 {
		t.Fatalf("after a reply: %+v, %v", was, err)
	}
	m.script = []modeltest.Reply{modeltest.Items(modeltest.Message("commentary", "先看看。"), modeltest.Message("final_answer", "好。")).Hold(2, g)}
	ended := make(chan error, 1)
	go func() {
		_, err := s.Run(t.Context(), "第二句", nil)
		ended <- err
	}()
	g.Wait(t)
	turn, err := s.Suspend(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := <-ended; !errors.Is(err, kcodex.ErrSuspended) {
		t.Fatalf("Run: %v", err)
	}
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	next, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Close() }()
	m.script = []modeltest.Reply{modeltest.Answer("二。")}
	var got kcodex.ContextSize
	if _, err := next.Recover(t.Context(), turn, func(ev kcodex.Event) {
		if sent, ok := ev.(kcodex.RequestSent); ok {
			got = sent.Context
		}
	}); err != nil {
		t.Fatal(err)
	}
	ps := m.Prompts()
	if got.Counted != was.Counted || got.Total() != held(ps[len(ps)-1]) {
		t.Errorf("the request that goes on with it is said to be %+v, and is %d; before the turn it was %+v", got, held(ps[len(ps)-1]), was)
	}
}

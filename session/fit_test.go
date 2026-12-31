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
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: an output is cut to what there is room for.

func TestFitting(t *testing.T) {
	keeps := excerpt.InTokens(10_000)
	for name, tt := range map[string]struct {
		keeps  models.TruncationPolicy
		r      compact.Remaining
		coming bool
		calls  int
		want   []int64
	}{
		"there is room":                 {keeps, compact.Remaining{Tokens: 200_000, Known: true}, false, 3, []int64{10_000, 10_000, 10_000}},
		"half of what is left":          {keeps, compact.Remaining{Tokens: 9_000, Known: true}, false, 1, []int64{4_500}},
		"side by side, one after other": {keeps, compact.Remaining{Tokens: 27_000, Known: true}, false, 5, []int64{10_000, 8_500, 4_250, 2_125, 1_062}},
		"none left":                     {keeps, compact.Remaining{Known: true}, false, 2, []int64{1_000, 1_000}},
		"room is coming":                {keeps, compact.Remaining{Tokens: 9_000, Known: true}, true, 2, []int64{10_000, 10_000}},
		"nobody knows":                  {keeps, compact.Remaining{}, false, 1, []int64{10_000}},
		"a model that keeps little":     {excerpt.InTokens(600), compact.Remaining{Tokens: 900, Known: true}, false, 1, []int64{600}},
		"one that counts bytes":         {models.TruncationPolicy{Mode: models.Bytes, Limit: 10_000}, compact.Remaining{Tokens: 3_000, Known: true}, false, 2, []int64{1_500, 1_000}},
		"and has room":                  {models.TruncationPolicy{Mode: models.Bytes, Limit: 10_000}, compact.Remaining{Tokens: 30_000, Known: true}, false, 1, []int64{2_500}},
	} {
		f := &fitting{keeps: tt.keeps}
		f.begin(tt.r, tt.coming)
		var got []int64
		for i := range tt.calls {
			id := fmt.Sprint(i)
			f.started(id)
			got = append(got, inTokens(f.of(id)))
			short := got[i] < inTokens(tt.keeps)
			if cut := f.cutsOf([]engine.OutputCut{{CallID: id}})[0]; cut.ToFit != short {
				t.Errorf("%s: of %d it says that it was cut to fit: %v", name, i, cut.ToFit)
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: %d, want %d", name, got, tt.want)
		}
		if f.of("another") != tt.keeps {
			t.Errorf("%s: a call that did not start got %+v", name, f.of("another"))
		}
	}
}

// big is an output of about 4,000 tokens.
var big = strings.Repeat("7 盒龙井放在二号柜，账上写的是九盒。\n", 270)

// tight is a session whose line is at 9,000 tokens, and that has used of them when so many calls
// come side by side, each for big. outputs are how long those are for the model, in the turn's
// last request.
func tight(t *testing.T, used, side int, change func(*Config)) (evs []Event, outputs []int) {
	t.Helper()
	var calls []codexapi.Item
	for i := range side {
		calls = append(calls, modeltest.Call(fmt.Sprint("call_", i), "lookup", `{}`))
	}
	n := 0
	cfg := config(modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		if asksToSum(p) {
			return sums(7_000)
		}
		switch n++; n {
		case 1:
			return withUsage(modeltest.Calls(modeltest.Call("call_s", "lookup", `{}`)), used)
		case 2:
			return withUsage(modeltest.Calls(calls...), used+100)
		}
		return answers("看完了。", 3_000)
	}))
	cfg.FitOutputs = true
	cfg.Engine.ParallelToolCalls = new(bool)
	cfg.Engine.RunTool = func(_ context.Context, c codexapi.Item) string {
		if c.CallID == "call_s" {
			return "ok"
		}
		return big
	}
	window(10_000, 0)(&cfg)
	if change != nil {
		change(&cfg)
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	evs = hears(t, s, "把那几份都看一遍")
	sent := of[engine.RequestSent](evs)
	for _, it := range sent[len(sent)-1].Input {
		if it.IsToolOutput() && it.CallID != "call_s" {
			outputs = append(outputs, excerpt.Tokens(it.Output))
		}
	}
	return evs, outputs
}

// TestFitOutputs: what a tool returns is over the line by itself. Cut to what fits, the model
// reads a part of it. Not cut, the turn's model reads nothing of it: the conversation is made
// short first.
func TestFitOutputs(t *testing.T) {
	t.Run("on", func(t *testing.T) {
		evs, got := tight(t, 6_000, 1, nil)
		if len(of[engine.Compacting](evs)) != 0 || len(got) != 1 || got[0] < 1_300 || got[0] > 1_700 {
			t.Errorf("%q, the outputs are of %d tokens", happened(evs), got)
		}
		cuts := of[engine.OutputCut](evs)
		if len(cuts) != 1 || !cuts[0].ToFit || cuts[0].CallID != "call_0" || cuts[0].Of < 3_500 {
			t.Errorf("cut: %+v", cuts)
		}
	})
	t.Run("off", func(t *testing.T) {
		evs, got := tight(t, 6_000, 1, func(c *Config) { c.FitOutputs = false })
		if len(of[engine.Compacting](evs)) != 1 || len(got) != 0 {
			t.Errorf("%q, the outputs are of %d tokens", happened(evs), got)
		}
	})
	t.Run("three at once", func(t *testing.T) {
		evs, got := tight(t, 3_500, 3, nil)
		if len(of[engine.Compacting](evs)) != 0 || len(got) != 3 || got[0] < 2_500 || got[1] < 1_200 || got[1] > 1_500 || got[2] > 1_100 {
			t.Errorf("%q, the outputs are of %d tokens", happened(evs), got)
		}
	})
}

// TestFitNotWhenRoomIsComing: a summary is being written on the side. By the time the line is
// there it takes its place, and what came in since stays word for word: so the model gets as
// much of an output as ever. Nobody waits for that summary before the output is there.
func TestFitNotWhenRoomIsComing(t *testing.T) {
	g := modeltest.NewGate()
	d := &desk{
		turns: []modeltest.Reply{step(1, 10_000), step(2, 18_000), step(3, 18_100), answers("都看完了。", 9_000)},
		sums:  []modeltest.Reply{sums(18_100).Hold(0, g)},
	}
	s := atDesk(t, d, map[string]func(*Session){"call_4": nil}, func(c *Config) {
		window(100_000, 20_000)(c)
		c.FitOutputs = true
		c.Engine.RunTool = func(_ context.Context, call codexapi.Item) string {
			if call.CallID == "call_3" {
				g.Open()
				return big
			}
			return "ok"
		}
	})
	evs := hears(t, s, "把那几份都看一遍")
	if cuts := of[engine.OutputCut](evs); len(cuts) != 0 {
		t.Errorf("cut: %+v", cuts)
	}
	in := d.asked[len(d.asked)-1].Input
	if it := in[len(in)-1]; !strings.Contains(it.Output, big) {
		t.Errorf("after %q, the model has %d of %d tokens", aheads(evs), excerpt.Tokens(it.Output), excerpt.Tokens(big))
	}
}

package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// keeping is cfg for a model that keeps limit of a tool's output.
func keeping(cfg Config, limit excerpt.Limit) Config {
	cfg.Lookup = func(name string) models.Info {
		m := models.Fallback(name)
		m.TruncationPolicy = limit
		return m
	}
	return cfg
}

// TestThroughGate: which items are cut, and which are not.
func TestThroughGate(t *testing.T) {
	long := "first\n" + strings.Repeat("a line of it\n", 1000) + "last"
	limit := excerpt.InTokens(200)
	cut, _ := excerpt.Warned(long, limit)
	call, custom := modeltest.Call("c1", "f", "{}"), modeltest.CustomCall("c1", "exec", "")
	asked := modeltest.Call("c1", "f", long)
	picture := codexapi.ImagePart("data:x")
	notice := codexapi.ScriptNotice(custom, 3, long)
	found := codexapi.ToolResult(codexapi.Item{Type: "tool_search_call", CallID: "c1"},
		codexapi.Result{Tools: []codexapi.Tool{codexapi.FunctionTool("f", long, []byte(`{}`))}})
	for _, tt := range []struct {
		name string
		it   codexapi.Item
		want codexapi.Item
	}{
		{"a function's result", codexapi.ToolOutput(call, long), codexapi.ToolOutput(call, cut)},
		{"a custom tool's", codexapi.ToolOutput(custom, long), codexapi.ToolOutput(custom, cut)},
		{"short", codexapi.ToolOutput(call, "ok"), codexapi.ToolOutput(call, "ok")},
		{"cut by the tool, with a head of its own", codexapi.ToolOutput(call, "Wall time: 1.0 seconds\nOutput:\n"+cut), codexapi.ToolOutput(call, "Wall time: 1.0 seconds\nOutput:\n"+cut)},
		{"in parts", codexapi.ToolResult(call, codexapi.Result{Parts: []codexapi.ContentPart{picture, codexapi.TextPart(long), picture}}),
			codexapi.ToolResult(call, codexapi.Result{Parts: []codexapi.ContentPart{picture, codexapi.TextPart(cut), picture}})},
		{"bytes that are no text", codexapi.ToolOutput(call, "a\xffb"), codexapi.ToolOutput(call, "a\uFFFDb")},
		{"the same in parts", codexapi.ToolResult(call, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("a\xffb")}}),
			codexapi.ToolResult(call, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("a\uFFFDb")}})},
		{"what a script says", notice, codexapi.ToolOutput(custom, excerpt.Middle(notice.Output, limit))},
		{"tools that were found", found, found},
		{"what the user says", codexapi.UserMessage(long), codexapi.UserMessage(long)},
		{"what the program brings", codexapi.ContextOutput("open_file", long), codexapi.ContextOutput("open_file", long)},
		{"a call", asked, asked},
	} {
		was, _ := json.Marshal(tt.it)
		through, _ := throughGate([]codexapi.Item{tt.it}, limit)
		got, _ := json.Marshal(through[0])
		want, _ := json.Marshal(tt.want)
		if string(got) != string(want) {
			t.Errorf("%s: %.300s, want %.300s", tt.name, got, want)
		}
		if is, _ := json.Marshal(tt.it); string(is) != string(was) {
			t.Errorf("%s: the caller's item was changed", tt.name)
		}
		again, cuts := throughGate(through, limit)
		if again, _ := json.Marshal(again[0]); string(again) != string(got) || cuts != nil {
			t.Errorf("%s: a second time through, it is %.300s, %v", tt.name, again, cuts)
		}
	}
	its, _ := throughGate([]codexapi.Item{notice, codexapi.ToolOutput(call, strings.Repeat(long, 10))}, limit)
	if cell, _, ok := its[0].Notice(); !ok || cell != 3 {
		t.Error("which script said it is gone")
	}
	its, _ = throughGate(its[1:], excerpt.Limit{})
	if n := excerpt.Tokens(its[0].Output); n > excerpt.Default+100 {
		t.Errorf("with no limit set, %d tokens go in", n)
	}
}

// TestThreeCopies: what a tool returned is there three times. The client gets
// all of it; the model what is left; the session's file what the model got, and
// so does whoever goes on from the file, on whatever model.
func TestThreeCopies(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(lookCall), modeltest.Answer("三单。"))
	cfg := keeping(config(m), excerpt.InTokens(500))
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return aLog }
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	r, err := s.StartTurn(t.Context(), "S17 少了几单？")
	if err != nil {
		t.Fatal(err)
	}
	shown, told := "", []engine.OutputCut(nil)
	for done := false; !done; {
		switch ev := next(t, s); msg := ev.Msg.(type) {
		case TurnEvent:
			switch ev := msg.Event.(type) {
			case engine.ToolDone:
				shown = ev.Output
			case engine.OutputCut:
				told = append(told, ev)
			}
		case TurnComplete:
			done = ev.ID == r.TurnID
		}
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if shown != aLog {
		t.Errorf("the client got %d bytes, want all %d", len(shown), len(aLog))
	}
	in := m.Prompts()[1].Input
	want, cut := excerpt.Warned(aLog, excerpt.InTokens(500))
	if got := in[len(in)-1].Output; got != want {
		t.Errorf("the model got %.300q, want %.300q", got, want)
	}
	if len(told) != 1 || told[0] != (engine.OutputCut{CallID: "call_1", Cut: cut}) || cut.Lines != 800 || cut.Read > 500 || cut.Of < 20_000 {
		t.Errorf("the client is told %+v, want %+v", told, cut)
	}
	for _, limit := range []int64{50, 50_000} {
		m2 := modeltest.New(t, modeltest.Answer("还是三单。"))
		s2, _ := resume(t, cfg.Rollout.Path(), keeping(config(m2), excerpt.InTokens(limit)))
		runTurn(t, s2, "再说一遍")
		if got := m2.Prompts()[0].Input[len(in)-1].Output; got != in[len(in)-1].Output {
			t.Errorf("gone on with a model that keeps %d tokens, it is %.300q", limit, got)
		}
	}
}

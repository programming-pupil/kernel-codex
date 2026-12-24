package engine_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// picture is a result with a picture in it.
var picture = codexapi.Result{Parts: []codexapi.ContentPart{
	codexapi.ImagePart("data:image/png;base64,AAAA"), codexapi.TextPart("from box A")}}

// TestToolDoneParts: with RunOutput, a picture goes into the history and
// the next request as the tool gave it, beside a result of text; ToolDone
// has it in Parts, and in Output only that there was one. Lesson 59.
func TestToolDoneParts(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("call_1", "A"), open("call_2", "B")), modeltest.Answer("看到了。"))
	cfg, _ := newTurn(m)
	cfg.RunOutput = func(_ context.Context, call codexapi.Item) (codexapi.Result, bool) {
		if call.CallID == "call_1" {
			return picture, true
		}
		return codexapi.Result{Text: "空的。"}, true
	}
	var done []engine.ToolDone
	cfg.Notify = func(ev engine.Event) {
		if d, ok := ev.(engine.ToolDone); ok {
			done = append(done, d)
		}
	}
	if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "A 和 B 里各有什么？"); err != nil {
		t.Fatal(err)
	}
	in := m.Prompts()[1].Input
	got := in[len(in)-2:]
	want := []codexapi.Item{
		codexapi.ToolResult(open("call_1", "A"), picture),
		codexapi.FunctionCallOutput("call_2", "空的。"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the next request ends\n%+v\nwant\n%+v", got, want)
	}
	if len(done) != 2 || done[0].Output != "[image]\nfrom box A" || !reflect.DeepEqual(done[0].Parts, picture.Parts) ||
		done[0].Success == nil || !*done[0].Success || done[1].Output != "空的。" || done[1].Parts != nil {
		t.Errorf("ToolDone %+v", done)
	}
}

// TestAbortKeepsParts: the turn is stopped once one call has given its
// picture and while the other runs: the picture stays, the other gets the
// generic words. Lesson 59.
func TestAbortKeepsParts(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("call_1", "B"), open("call_2", "A")))
	ctx, cancel := context.WithCancel(t.Context())
	cfg, _ := newTurn(m)
	cfg.Parallel = func(string) bool { return true }
	hold := make(chan struct{})
	defer close(hold)
	cfg.RunOutput = func(_ context.Context, call codexapi.Item) (codexapi.Result, bool) {
		if call.CallID == "call_1" {
			<-hold // call_2's result has to wait for it
		}
		return picture, true
	}
	cfg.Notify = func(ev engine.Event) {
		if d, ok := ev.(engine.ToolDone); ok && d.Call.CallID == "call_2" {
			cancel()
		}
	}
	h := newHistory()
	if _, err := engine.RunTurn(ctx, cfg, h, "看看"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	items := h.ForPrompt()
	first, second := items[len(items)-2], items[len(items)-1]
	if first.Output == "" || first.OutputParts != nil {
		t.Errorf("call_1: %+v", first)
	}
	if !reflect.DeepEqual(second.Result(), picture) {
		t.Errorf("call_2: %+v", second)
	}
}
